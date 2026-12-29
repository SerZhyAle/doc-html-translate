<#
.SYNOPSIS
  Unattended idle-time early warning for slow release checks (D2HTML-0279).

.DESCRIPTION
  Runs the release-tier slow checks declared in configs/check-placement.jsonl (scripts/test-extension.ps1,
  scripts/test.ps1) plus scripts/lint.ps1 while the PC is idle, at most once per day, so failures surface
  before release day without slowing ordinary edits (owner-approved exception to the between-releases rule,
  D2HTML-0279, 2026-12-16).

  Never writes or overwrites temp/logs/gate-evidence.json (that belongs strictly to scripts/check.ps1).
  Writes its own state to temp/logs/idle-check-latest.json (read by scripts/release.ps1 for the header's
  "early warning" line) and appends one compact record to temp/logs/idle-check-history.jsonl.

  When any check returns FAIL (exit 1) on a stable tree (treeBefore == treeAfter), files one Draft ticket
  per failing check via scripts/harness.ps1 spec_catalog/capture-draft unless an open early-red-<check>-*
  ticket already exists in PLAN/spec-catalog.jsonl.

  Exit codes follow CHECK-VERDICT (scripts/lib/verdict.ps1):
    0  PASS, or NOT APPLICABLE (already ran today, unchanged tree, user active, or repo busy)
    1  FAIL (at least one check failed)
    2  COULD NOT VERIFY (missing placement/checks, or working tree changed during the run)
    3  PASS WITH ADVISORIES

.PARAMETER Checks
  Optional override list of check scripts to run (primarily for tests). Default: every gate check with
  tier "release" in configs/check-placement.jsonl, plus scripts/lint.ps1 when present.

.PARAMETER OncePerDay
  Skip with NOT APPLICABLE (exit 0) if a completed run on a stable tree already finished today (local date),
  or if the working tree hash matches the last passing idle run.

.PARAMETER Force
  Run even if -OncePerDay would skip.

.PARAMETER MinIdleMinutes
  When > 0, require Windows user idle time (GetLastInputInfo) to be at least this many minutes; otherwise
  skip with NOT APPLICABLE (exit 0).

.PARAMETER SkipIfBusy
  Skip with NOT APPLICABLE (exit 0) if an active ticket lease exists in this repository or another idle
  check process holds temp/logs/idle-slow-check.lock.

.PARAMETER NoTicket
  Do not file Draft tickets when a check fails.

.PARAMETER TicketDrafter
  Test hook: script path called instead of scripts/harness.ps1 spec_catalog/capture-draft when filing a
  failure ticket. Receives -Slug, -TextFile, -Priority, -Complexity, -AllowClosedDuplicate.

.PARAMETER Quiet
  Suppress child stream echoing on stdout; logs, JSON state, and final CHECK-VERDICT line are still written.
#>
param(
    [string[]]$Checks,
    [switch]$OncePerDay,
    [switch]$Force,
    [int]$MinIdleMinutes = 0,
    [switch]$SkipIfBusy,
    [switch]$NoTicket,
    [string]$TicketDrafter = '',
    [switch]$Quiet
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot/lib/verdict.ps1"
$script:IdleGateInputsHelper = Join-Path $PSScriptRoot "lib/gate-inputs.ps1"
if (Test-Path -LiteralPath $script:IdleGateInputsHelper) { . $script:IdleGateInputsHelper } # native-guard: loads the helpers, before the library is there
$script:IdleFileDoHelper = Join-Path $PSScriptRoot "lib/filedo-cli.ps1"
if (Test-Path -LiteralPath $script:IdleFileDoHelper) { . $script:IdleFileDoHelper } # native-guard: loads the library itself

# A scratch copy of this script may run without scripts/lib/filedo-cli.ps1, hence the fallback.
function Test-IdlePath([string]$Path, [string]$Type = 'Any') {
    if (Get-Command Test-FileDoPath -ErrorAction SilentlyContinue) { return Test-FileDoPath -Path $Path -PathType $Type }
    return Test-Path -LiteralPath $Path -PathType $Type # native-guard: fallback when the library is absent
}

if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) {
    New-FileDoDirectory -Path "temp/logs"
} else {
    New-Item -ItemType Directory -Force -Path "temp/logs" | Out-Null
}

function Write-Info([string]$Msg, [string]$Color = 'Gray') {
    if (-not $Quiet) { Write-Host $Msg -ForegroundColor $Color }
}

function Get-UserIdleMinutes {
    try {
        if (-not ('SzaIdleProbe.NativeInput' -as [type])) {
            Add-Type -Namespace SzaIdleProbe -Name NativeInput -MemberDefinition @'
[System.Runtime.InteropServices.StructLayout(System.Runtime.InteropServices.LayoutKind.Sequential)]
public struct LASTINPUTINFO {
    public uint cbSize;
    public uint dwTime;
}
[System.Runtime.InteropServices.DllImport("user32.dll")]
public static extern bool GetLastInputInfo(ref LASTINPUTINFO plii);
'@ -ErrorAction Stop
        }
        $lii = New-Object SzaIdleProbe.NativeInput+LASTINPUTINFO
        $lii.cbSize = [uint32][System.Runtime.InteropServices.Marshal]::SizeOf($lii)
        if (-not [SzaIdleProbe.NativeInput]::GetLastInputInfo([ref]$lii)) { return -1.0 }
        $tickNow = [uint32]([Environment]::TickCount64 -band 0xFFFFFFFF)
        $elapsedMs = [uint32](($tickNow - $lii.dwTime) -band 0xFFFFFFFF)
        return [math]::Round($elapsedMs / 60000.0, 2)
    } catch {
        return -1.0
    }
}

function Test-RepoHasActiveLease {
    $harness = Join-Path $PSScriptRoot 'harness.ps1'
    if (Test-IdlePath $harness Leaf) {
        $prevEap = $ErrorActionPreference
        $ErrorActionPreference = 'SilentlyContinue'
        try {
            $out = @(& $pwsh -NoProfile -File $harness locks/ticket-lease List 2>$null | ForEach-Object { "$_".Trim() } | Where-Object { $_ -and $_ -notmatch '^#' })
            if ($LASTEXITCODE -eq 0) { return ($out.Count -gt 0) }
        } finally {
            $ErrorActionPreference = $prevEap
        }
    }
    if (Test-IdlePath 'temp/SPEC-TICKET.LEASES' Container) {
        $files = if (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) {
            @(Get-FileDoFiles -Path 'temp/SPEC-TICKET.LEASES' -Name '*.json' -Depth 1)
        } else {
            @(Get-ChildItem -LiteralPath 'temp/SPEC-TICKET.LEASES' -Filter '*.json' -File -ErrorAction SilentlyContinue)
        }
        return ($files.Count -gt 0)
    }
    return $false
}

function Find-OpenEarlyRedTicket([string]$ChildName) {
    $catalogPath = 'PLAN/spec-catalog.jsonl'
    if (-not (Test-IdlePath $catalogPath Leaf)) { return $null }
    $prefix = "early-red-$ChildName-"
    $closed = @('Implemented', 'Verified', 'Archived')
    $catalogLines = if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) { try { (Read-FileDoText -Path $catalogPath) -split '\r?\n' } catch { @() } } else { Get-Content -LiteralPath $catalogPath -Encoding utf8 -ErrorAction SilentlyContinue }
    foreach ($line in $catalogLines) {
        if (-not $line.Trim()) { continue }
        try {
            $row = $line | ConvertFrom-Json
            if ($row.status -in $closed) { continue }
            $slug = if ($row.PSObject.Properties['slug'] -and $row.slug) { [string]$row.slug } else { '' }
            $name = if ($row.PSObject.Properties['name'] -and $row.name) { [string]$row.name } else { '' }
            $file = if ($row.PSObject.Properties['file'] -and $row.file) { [string]$row.file } else { '' }
            if ($slug.StartsWith($prefix, [System.StringComparison]::OrdinalIgnoreCase) -or
                $name.StartsWith($prefix, [System.StringComparison]::OrdinalIgnoreCase) -or
                $file -match [regex]::Escape("_$prefix")) {
                return [string]$row.id
            }
        } catch {
            continue
        }
    }
    return $null
}

$pwsh = if (Get-Command Get-FileDoProcessPath -ErrorAction SilentlyContinue) { Get-FileDoProcessPath -ProcessId $PID } else { (Get-Process -Id $PID).Path }
$latestPath = 'temp/logs/idle-check-latest.json'
$historyPath = 'temp/logs/idle-check-history.jsonl'
$lockPath = 'temp/logs/idle-slow-check.lock'

# ── idle / busy / once-per-day pre-guards ────────────────────
if ($MinIdleMinutes -gt 0) {
    $idleMin = Get-UserIdleMinutes
    if ($idleMin -ge 0 -and $idleMin -lt $MinIdleMinutes) {
        Write-Host "idle-slow-check: NOT APPLICABLE (user active: idle $idleMin min < $MinIdleMinutes min)" -ForegroundColor Yellow
        exit 0
    }
}

if ($SkipIfBusy) {
    if (Test-IdlePath $lockPath Leaf) {
        try {
            $lockRaw = if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) { Read-FileDoText -Path $lockPath } else { Get-Content -LiteralPath $lockPath -Raw -ErrorAction SilentlyContinue }
            $lockPid = [int]($lockRaw.Trim())
            if ($lockPid -gt 0) {
                $lockAlive = if (Get-Command Get-FileDoProcessPath -ErrorAction SilentlyContinue) {
                    [bool](Get-FileDoProcessPath -ProcessId $lockPid)
                } else {
                    [bool](Get-Process -Id $lockPid -ErrorAction SilentlyContinue)
                }
                if ($lockAlive) {
                    Write-Host "idle-slow-check: NOT APPLICABLE (another idle check is running, PID $lockPid)" -ForegroundColor Yellow
                    exit 0
                }
            }
        } catch { }
    }
    if (Test-RepoHasActiveLease) {
        Write-Host "idle-slow-check: NOT APPLICABLE (repository has an active ticket lease)" -ForegroundColor Yellow
        exit 0
    }
}

$todayStr = (Get-Date).ToString('yyyy-MM-dd')
$treeBefore = if (Get-Command Get-WorkingTreeHash -ErrorAction SilentlyContinue) { Get-WorkingTreeHash } else { $null }

if ($OncePerDay -and -not $Force -and (Test-IdlePath $latestPath Leaf)) {
    try {
        $prev = $(if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) { Read-FileDoText -Path $latestPath } else { Get-Content -LiteralPath $latestPath -Raw -Encoding utf8 }) | ConvertFrom-Json
        if ($prev -and $prev.tree -and $prev.date -eq $todayStr) {
            Write-Host "idle-slow-check: NOT APPLICABLE (already ran today: $($prev.verdict))" -ForegroundColor Yellow
            exit 0
        }
        if ($prev -and $prev.tree -and $treeBefore -and ($prev.tree -eq $treeBefore) -and ($prev.code -in 0, 3)) {
            Write-Host "idle-slow-check: NOT APPLICABLE (tree unchanged since last passing idle check on $($prev.date))" -ForegroundColor Yellow
            exit 0
        }
    } catch { }
}

# ── resolve check list ───────────────────────────────────────
$Checks = @($Checks | ForEach-Object { $_ -split ',' } | Where-Object { $_ })
if (-not $Checks) {
    $discovered = [System.Collections.Generic.List[string]]::new()
    if (Test-IdlePath 'configs/check-placement.jsonl' Leaf) {
        $hasLint = $false
        $placementLines = if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) { (Read-FileDoText -Path 'configs/check-placement.jsonl') -split '\r?\n' } else { Get-Content -LiteralPath 'configs/check-placement.jsonl' -Encoding utf8 }
        foreach ($l in $placementLines) {
            if (-not $l.Trim()) { continue }
            $r = $l | ConvertFrom-Json
            if ($r.class -eq 'gate' -and $r.runner -eq 'scripts/check.ps1') {
                if ($r.check -eq 'scripts/lint.ps1') { $hasLint = $true }
                if ($r.tier -eq 'release') { $discovered.Add([string]$r.check) }
            }
        }
        if ($hasLint) { $discovered.Insert(0, 'scripts/lint.ps1') }
    }
    $Checks = @($discovered)
}
if (-not $Checks) {
    Write-Host "idle-slow-check: no release-tier checks found in configs/check-placement.jsonl."
    Exit-Verdict 'idle-slow-check' 2 'no checks configured'
}

Write-Subject 'idle-slow-check' "$($Checks.Count) check(s) ($($Checks -join ', ')), $(Get-TreeLabel)"

# ── acquire PID lock and run checks ──────────────────────────
if (Get-Command Write-FileDoText -ErrorAction SilentlyContinue) {
    Write-FileDoText -Path $lockPath -Content ("$PID" + [Environment]::NewLine) -Replace
} else {
    Set-Content -LiteralPath $lockPath -Value ([string]$PID) -Encoding ascii
}
$swTotal = [System.Diagnostics.Stopwatch]::StartNew()
$results = @()

try {
    foreach ($child in $Checks) {
        $normChild = ($child -replace '\\', '/') -replace '^\./', ''
        $name = [System.IO.Path]::GetFileNameWithoutExtension($child)
        $logFile = "temp/logs/idle-check-$name.log"
        Write-Info ""
        Write-Info "== $name ==" 'Cyan'
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        if (Get-Command Invoke-FileDoRun -ErrorAction SilentlyContinue) {
            $res = Invoke-FileDoRun -Program $pwsh -Arguments @('-NoProfile', '-File', $child) -LogPath $logFile -Echo:(-not $Quiet)
            $code = $res.ExitCode
            $logPath = if ($res.LogPath) { $res.LogPath } else { $logFile }
            $logText = if (Test-IdlePath $logPath) { Read-FileDoText -Path $logPath } else { '' }
            $lines = if ($logText.Length -eq 0) { @() } else { @($logText -split "`r?`n") }
        } else {
            # native-guard: fallback when lib/filedo-cli.ps1 is absent
            $lines = @(& $pwsh -NoProfile -File $child *>&1 | Tee-Object -FilePath $logFile | ForEach-Object {
                if (-not $Quiet) { Write-Host $_ }
                "$_"
            })
            $code = $LASTEXITCODE
        }
        $sec = [math]::Round($sw.Elapsed.TotalSeconds, 1)
        Write-Info "$name took $($sec.ToString([cultureinfo]::InvariantCulture)) s" 'DarkGray'

        $verdict = @($lines | Where-Object { $_ -match "^${name}: (PASS|FAIL|COULD NOT VERIFY|NOT APPLICABLE)" }) | Select-Object -Last 1
        if (-not $verdict) { $verdict = "${name}: (no verdict line; exit $code)" }
        if ($code -eq 4) { $code = 2 } elseif ($code -notin 0, 1, 2, 3) { $code = 1 }

        $results += [pscustomobject]@{
            Name    = $name
            Script  = $normChild
            Code    = $code
            Verdict = $verdict
            Seconds = $sec
            LogFile = $logFile
        }
    }
} finally {
    if (Get-Command Remove-FileDoItem -ErrorAction SilentlyContinue) {
        Remove-FileDoItem -Path $lockPath -Permanent -IgnoreErrors
    } else {
        Remove-Item -LiteralPath $lockPath -ErrorAction SilentlyContinue
    }
}

$failed = @($results | Where-Object Code -EQ 1)
$unverified = @($results | Where-Object Code -EQ 2)
$advisory = @($results | Where-Object Code -EQ 3)
if ($failed) { $code = 1; $named = $failed }
elseif ($unverified) { $code = 2; $named = $unverified }
elseif ($advisory) { $code = 3; $named = $advisory }
else { $code = 0; $named = @() }
$detail = if ($named) { "$($named.Count): " + (($named | ForEach-Object Name) -join ', ') } else { '' }

$treeAfter = if (Get-Command Get-WorkingTreeHash -ErrorAction SilentlyContinue) { Get-WorkingTreeHash } else { $null }
$treeMoved = $treeBefore -ne $treeAfter
if ($treeMoved) {
    Write-Info "  the working tree changed while idle-slow-check ran (tree $treeBefore before, $treeAfter after); no ticket filed" 'Magenta'
    if ($code -ne 1) { $code = 2; $detail = 'the working tree changed during the run' }
}

# ── file Draft ticket(s) on red (stable tree only) ───────────
$tickets = @()
if (-not $treeMoved -and -not $NoTicket -and $failed.Count -gt 0) {
    $dateStamp = (Get-Date).ToString('yyyyMMdd')
    foreach ($f in $failed) {
        $existingId = Find-OpenEarlyRedTicket $f.Name
        if ($existingId) {
            Write-Info "early-red: $($f.Name) already tracked by open ticket $existingId" 'Yellow'
            $tickets += [ordered]@{ check = $f.Name; id = $existingId; action = 'existing' }
            continue
        }
        $slug = "early-red-$($f.Name)-$dateStamp"
        $tailLines = if (Test-IdlePath $f.LogFile) {
            if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) {
                $tailRaw = Read-FileDoText -Path $f.LogFile -Tail 40
                if ($tailRaw.Length -eq 0) { @() } else { @(($tailRaw -replace '\r?\n$', '') -split '\r?\n') }
            } else {
                @(Get-Content -LiteralPath $f.LogFile -Tail 40 -Encoding utf8)
            }
        } else { @('(log missing)') }
        $body = @(
            "Daily idle slow-check caught a red result before release day (D2HTML-0279)."
            ""
            "- Check: $($f.Script)"
            "- Verdict: $($f.Verdict)"
            "- Exit code: $($f.Code)"
            "- Tree: $(if ($treeAfter) { $treeAfter } else { '(unknown)' })"
            "- Time: $((Get-Date).ToString('o'))"
            "- Log: $($f.LogFile)"
            ""
            "Last log lines:"
            '```text'
        ) + $tailLines + @('```')
        $tmpBody = Join-Path ([System.IO.Path]::GetTempPath()) ("early-red-" + [System.IO.Path]::GetRandomFileName() + ".txt")
        if (Get-Command Write-FileDoText -ErrorAction SilentlyContinue) {
            Write-FileDoText -Path $tmpBody -Content (($body -join [Environment]::NewLine) + [Environment]::NewLine) -Replace
        } else {
            Set-Content -LiteralPath $tmpBody -Value $body -Encoding utf8
        }
        try {
            $draftOut = @()
            $draftCode = 2
            if ($TicketDrafter) {
                $draftOut = @(& $pwsh -NoProfile -File $TicketDrafter -Slug $slug -TextFile $tmpBody -Priority 60 -Complexity "4 - regression caught by daily idle slow check" -AllowClosedDuplicate *>&1 | ForEach-Object { "$_" })
                $draftCode = $LASTEXITCODE
            } else {
                $harness = Join-Path $PSScriptRoot 'harness.ps1'
                if (Test-IdlePath $harness Leaf) {
                    $draftOut = @(& $pwsh -NoProfile -File $harness spec_catalog/capture-draft -Slug $slug -TextFile $tmpBody -Priority 60 -Complexity "4 - regression caught by daily idle slow check" -AllowClosedDuplicate *>&1 | ForEach-Object { "$_" })
                    $draftCode = $LASTEXITCODE
                }
            }
            $newId = @($draftOut | ForEach-Object { "$_".Trim() } | Where-Object { $_ -match '^[A-Z0-9]+-\d+$' }) | Select-Object -Last 1
            if ($draftCode -eq 0 -and $newId) {
                Write-Info "early-red: filed Draft ticket $newId for $($f.Name)" 'Yellow'
                $tickets += [ordered]@{ check = $f.Name; id = $newId; action = 'created' }
            } else {
                Write-Info "early-red: could not file ticket for $($f.Name) (exit $draftCode)" 'Magenta'
                $tickets += [ordered]@{ check = $f.Name; id = $null; action = "failed(exit=$draftCode)" }
            }
        } finally {
            if (Get-Command Remove-FileDoItem -ErrorAction SilentlyContinue) {
                Remove-FileDoItem -Path $tmpBody -Permanent -IgnoreErrors
            } else {
                Remove-Item -LiteralPath $tmpBody -ErrorAction SilentlyContinue
            }
        }
    }
}

$durationSec = [math]::Round($swTotal.Elapsed.TotalSeconds, 1)
$nowIso = (Get-Date).ToString('o')
$word = Get-VerdictWord $code
$verdictText = "idle-slow-check: $word" + $(if ($detail) { " ($detail)" } else { '' })
$firstTicketId = @($tickets | Where-Object { $_.id } | ForEach-Object { $_.id }) | Select-Object -First 1

$record = [ordered]@{
    verdict     = $verdictText
    code        = $code
    date        = $todayStr
    time        = $nowIso
    tree        = if ($treeMoved) { $null } else { $treeAfter }
    treeMoved   = $treeMoved
    durationSec = $durationSec
    ticketId    = $firstTicketId
    tickets     = @($tickets)
    checks      = @($results | ForEach-Object {
        [ordered]@{
            name    = $_.Name
            script  = $_.Script
            code    = $_.Code
            verdict = $_.Verdict
            seconds = $_.Seconds
            log     = $_.LogFile
        }
    })
}
$latestJson = $record | ConvertTo-Json -Depth 5
$historyLine = $record | ConvertTo-Json -Compress -Depth 5
if (Get-Command Write-FileDoText -ErrorAction SilentlyContinue) {
    Write-FileDoText -Path $latestPath -Content ($latestJson + [Environment]::NewLine) -Replace
    Write-FileDoText -Path $historyPath -Content ($historyLine + [Environment]::NewLine) -Append
} else {
    $latestJson | Set-Content -LiteralPath $latestPath -Encoding utf8
    Add-Content -LiteralPath $historyPath -Value $historyLine -Encoding utf8
}

Write-Info ""
Write-Info "idle-slow-check timing: $($durationSec.ToString([cultureinfo]::InvariantCulture)) s wall" 'DarkGray'
Exit-Verdict 'idle-slow-check' $code $detail
