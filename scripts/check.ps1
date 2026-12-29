<#
.SYNOPSIS
  The local quality gate: runs every child check, never stops at the first failure, and ends in
  one CHECK-VERDICT line.

.DESCRIPTION
  Children run as separate pwsh processes, so each one's exit code is its own and an environment
  change in one (test.ps1 sets GOARCH) cannot leak into the next. Every child runs whatever the one
  before it returned (CHECK-VERDICT rule 9), and its own verdict line is quoted in the summary.

  The last line is one of
      check: PASS
      check: PASS WITH ADVISORIES (n: <child>, ..)
      check: COULD NOT VERIFY (n: <child>, ..)
      check: FAIL (n: <child>, ..)
  with exit code 0, 3, 2 or 1. Precedence: any FAIL is a FAIL; otherwise any could-not-verify is
  a COULD NOT VERIFY, because a green line over an unrun check is the lie the contract forbids;
  advisories only colour an otherwise clean run. Only the bare PASS is a clean verdict.

  A child that exits 4 ("not looked at yet": a shared lock is held) is answered as a 2. A child
  that ends in NOT APPLICABLE (exit 0) is counted with the skipped: an otherwise clean run says
  "check: PASS (n skipped: <child>, ..)", and a run in which every child answered so says
  "check: NOT APPLICABLE (n skipped: <child>, ..)" with exit 0.

  The full gate runs scripts/help-check.ps1 with -Release, so any documentation debt fails; the fast tier runs it
  bare, which prints the debt as a count and passes (D2HTML-0381).

  Every non-fast run writes temp/logs/gate-evidence.json: the verdict, HEAD, the plan, every child's
  verdict, timing, per-child input hash, and the git tree hash of the working tree the gate read
  (untracked files included, exactly what `git add -A` would commit). The tree is hashed before the
  children run and again after; when the two differ, an edit landed while the gate ran, so the
  evidence carries no tree and the verdict is COULD NOT VERIFY (a FAIL stays a FAIL). Every non-fast
  run also appends one timing record to temp/logs/gate-history.jsonl (D2HTML-0279).

  scripts/release.ps1 compares that tree with the one it is about to tag - BUILD-EVIDENCE: the
  release binaries are rebuilt in CI from the tag, so the only thing binding them to a tested
  state is that the tag's tree is the tree the gate passed on. With -Rerun, children that passed in
  the previous run and whose inputs are provably unchanged (same SHA-256 input hash) are carried
  forward without re-running, and release.ps1 independently verifies every reused input hash against
  HEAD's tree.

.PARAMETER Plan
  Test hook: the child scripts to run instead of the default set. The default set is the one
  configs/check-placement.jsonl declares for runner scripts/check.ps1. A subset run still writes
  evidence, with its plan in it, and scripts/release.ps1 refuses anything short of the full set.
  With -Fast it narrows the fast tier to the children of the touched area. Cannot be combined with
  -Rerun.

.PARAMETER Fast
  The between-release tier (canon TESTING_AND_QA section 2: between releases nothing above 5 s runs).
  Runs only the gate children whose configs/check-placement.jsonl record says "tier": "fast" (each
  measured at 5 s or less), all at once, and prints each child's output in plan order. A child of the
  release tier named in -Plan is refused (exit 2), never run. A fast run hashes no tree and writes no
  gate evidence: it can never unlock the release, and it never overwrites the evidence of the last
  full gate. The default (no switch) is the full gate - the release tier included - and it is what
  scripts/build-local.ps1 -Release and the release pre-flight run.

.PARAMETER Rerun
  Partial rerun after a red full gate (D2HTML-0279): reads temp/logs/gate-evidence.json from the
  previous run, carries forward passing children whose conservative per-child input hash is provably
  identical on the current tree, and re-runs only failed children and children whose inputs changed
  (plus non-reusable diff checks such as parity-check). Inside scripts/test.ps1, when non-corpus
  inputs changed but the corpus inputs are unchanged and previously passed, passes -ReuseCorpus so
  the multi-minute corpus OCR pass is not repeated. Writes a combined gate-evidence.json that
  scripts/release.ps1 accepts after re-verifying every reused input hash against HEAD.
#>
param(
    [string[]]$Plan,
    [switch]$Fast,
    [switch]$Rerun
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot/lib/verdict.ps1"
$script:GateInputsHelper = Join-Path $PSScriptRoot "lib/gate-inputs.ps1"
if (Test-Path -LiteralPath $script:GateInputsHelper) { . $script:GateInputsHelper } # native-guard: loads the helpers, before the library is there
$script:FileDoCliHelper = Join-Path $PSScriptRoot "lib/filedo-cli.ps1"
if (Test-Path -LiteralPath $script:FileDoCliHelper) { . $script:FileDoCliHelper } # native-guard: loads the library itself

# File steps through FileDO, with a native answer for a scratch copy of this script that carries no library.
function Test-GatePath([string]$Path, [string]$Type = 'Any') {
    if (Get-Command Test-FileDoPath -ErrorAction SilentlyContinue) { return Test-FileDoPath -Path $Path -PathType $Type }
    return Test-Path -LiteralPath $Path -PathType $Type # native-guard: fallback when the library is absent
}

function Read-GateText([string]$Path) {
    if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) { return Read-FileDoText -Path $Path }
    return Get-Content -LiteralPath $Path -Raw -Encoding utf8 # native-guard: fallback when the library is absent
}

# Writes lines as Set-Content / Add-Content -Encoding utf8 do: no BOM, a newline after each line.
function Write-GateText([string]$Path, [string[]]$Lines, [switch]$Append) {
    if (Get-Command Write-FileDoText -ErrorAction SilentlyContinue) {
        $text = -join @($Lines | ForEach-Object { $_ + [Environment]::NewLine })
        Write-FileDoText -Path $Path -Content $text -Replace:(-not $Append) -Append:$Append
    } elseif ($Append) {
        Add-Content -LiteralPath $Path -Value $Lines -Encoding utf8 # native-guard: fallback when the library is absent
    } else {
        Set-Content -LiteralPath $Path -Value $Lines -Encoding utf8 # native-guard: fallback when the library is absent
    }
}

if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) {
    New-FileDoDirectory -Path "temp/logs"
} else {
    New-Item -ItemType Directory -Force -Path "temp/logs" | Out-Null
}

# The default children. tests/placement_test.go compares this list with configs/check-placement.jsonl
# in both directions, so a check added here without a record (or recorded without being run) fails.
# Fast-tier children run before the two slow suites so small failures surface in seconds while every
# child still runs (CHECK-VERDICT rule 9).
$defaultPlan = @(
    'scripts/lint.ps1'
    'scripts/typo.ps1'
    'scripts/parity-check.ps1'
    'scripts/doc-registry.ps1'
    'scripts/site-addresses.ps1'
    'scripts/release-notes.ps1'
    'scripts/capability-matrix.ps1'
    'scripts/security-posture.ps1'
    'scripts/help-check.ps1'
    'scripts/settings-inventory.ps1'
    'scripts/cli-doc.ps1'
    'scripts/test-extension.ps1'
    'scripts/test.ps1'
)
# `pwsh -File check.ps1 -Plan a,b` binds "a,b" as one string; split it the way a call from inside
# PowerShell would have.
$Plan = @($Plan | ForEach-Object { $_ -split ',' } | Where-Object { $_ })

if ($Fast -and $Rerun) {
    Write-Host "check: -Fast and -Rerun cannot be combined (-Rerun is for the full release gate)."
    Exit-Verdict 'check' 2 'conflicting -Fast and -Rerun'
}
if ($Rerun -and $Plan) {
    Write-Host "check: -Rerun and -Plan cannot be combined (-Rerun derives its subset from prior evidence and input hashes)."
    Exit-Verdict 'check' 2 'conflicting -Rerun and -Plan'
}

if ($Fast) {
    # The tier is read from the placement records, so the fast set has one home and the placement
    # test holds every fast record to its measured seconds.
    $tiers = @{}
    if (Test-GatePath 'configs/check-placement.jsonl') {
        foreach ($l in (Read-GateText 'configs/check-placement.jsonl') -split "`r?`n") {
            if (-not $l.Trim()) { continue }
            $r = $l | ConvertFrom-Json
            if ($r.class -eq 'gate' -and $r.runner -eq 'scripts/check.ps1') { $tiers[$r.check] = $r.tier }
        }
    }
    $fastPlan = @($defaultPlan | Where-Object { $tiers[$_] -eq 'fast' })
    if (-not $fastPlan) { Exit-Verdict 'check' 2 'configs/check-placement.jsonl records no fast-tier gate child' }
    if ($Plan) {
        $Plan = @($Plan | ForEach-Object { ($_ -replace '\\', '/') -replace '^\./', '' })
        $slow = @($Plan | Where-Object { $_ -notin $fastPlan })
        if ($slow) {
            Write-Host "not in the fast tier: $($slow -join ', ') - it runs in the full gate (scripts/check.ps1 with no -Fast), at the release"
            Exit-Verdict 'check' 2 "not in the fast tier: $($slow -join ', ')"
        }
    } else {
        $Plan = $fastPlan
    }
}
$isSubset = [bool]$Plan
if (-not $Plan) { $Plan = $defaultPlan }

# Fallback Get-WorkingTreeHash when scripts/lib/gate-inputs.ps1 was not copied into a minimal scratch test.
if (-not (Get-Command Get-WorkingTreeHash -ErrorAction SilentlyContinue)) {
    function Get-WorkingTreeHash {
        $prevEap = $ErrorActionPreference
        $ErrorActionPreference = 'SilentlyContinue'
        try {
            $indexPath = (& git rev-parse --git-path index 2>$null)
            if ($LASTEXITCODE -ne 0 -or -not $indexPath) { return $null }
            $scratch = Join-Path ([System.IO.Path]::GetTempPath()) ("check-index-" + [System.IO.Path]::GetRandomFileName())
            try {
                if (Test-Path -LiteralPath $indexPath.Trim()) { Copy-Item -LiteralPath $indexPath.Trim() -Destination $scratch } # native-guard: stand-in for a copy of the script without scripts/lib
                $env:GIT_INDEX_FILE = $scratch
                & git add -A 2>$null | Out-Null
                if ($LASTEXITCODE -ne 0) { return $null }
                $tree = (& git write-tree 2>$null)
                if ($LASTEXITCODE -ne 0) { return $null }
                return $tree.Trim()
            } finally {
                Remove-Item Env:GIT_INDEX_FILE -ErrorAction SilentlyContinue
                Remove-Item -LiteralPath $scratch -ErrorAction SilentlyContinue # native-guard: stand-in for a copy of the script without scripts/lib
            }
        } finally {
            $ErrorActionPreference = $prevEap
        }
    }
}

$here = (Get-Location).Path
$hasInputHasher = [bool](Get-Command Get-GateChildInputHash -ErrorAction SilentlyContinue)
$gateSw = [System.Diagnostics.Stopwatch]::StartNew()

# Hashed before any child runs: the tree the children are about to read. A fast run writes no
# evidence, so it hashes nothing.
$treeBefore = if ($Fast) { $null } else { Get-WorkingTreeHash }
$treeEntriesBefore = if ($treeBefore -and $hasInputHasher) { Get-TreeFileEntries $treeBefore } else { $null }

$currentInputHashes = @{}
$currentCorpusHash = $null
if (-not $Fast -and $hasInputHasher -and $null -ne $treeEntriesBefore) {
    foreach ($c in $Plan) {
        $normC = ConvertTo-NormalizedGatePath $c
        $currentInputHashes[$normC] = Get-GateChildInputHash $normC $treeEntriesBefore $here
    }
    $currentCorpusHash = Get-CorpusInputHash $treeEntriesBefore $here
}

# Load prior evidence when -Rerun is requested.
$prevByScript = @{}
$prevByName = @{}
$rerunUsable = $false
if ($Rerun) {
    $evPath = "temp/logs/gate-evidence.json"
    if (Test-GatePath $evPath) {
        try {
            $prevEv = Read-GateText $evPath | ConvertFrom-Json
            if ($prevEv -and $prevEv.tree -and $prevEv.children) {
                $rerunUsable = $true
                foreach ($pc in @($prevEv.children)) {
                    if ($pc.script) { $prevByScript[(ConvertTo-NormalizedGatePath ([string]$pc.script))] = $pc }
                    if ($pc.name) { $prevByName[[string]$pc.name] = $pc }
                }
            }
        } catch {
            $rerunUsable = $false
        }
    }
    if (-not $rerunUsable) {
        Write-Host "rerun: no valid prior temp/logs/gate-evidence.json (or prior tree moved) - running full plan." -ForegroundColor Yellow
    }
}

$pwsh = if (Get-Command Get-FileDoProcessPath -ErrorAction SilentlyContinue) { Get-FileDoProcessPath -ProcessId $PID } else { (Get-Process -Id $PID).Path }
$tierLabel = if ($Fast) { 'fast tier, in parallel' } elseif ($Rerun) { 'full gate (-Rerun, combining unchanged passes)' } else { 'full gate' }
Write-Subject 'check' "$($Plan.Count) child check(s), $tierLabel, $(Get-TreeLabel); per-child subjects below"

# The fast tier runs its children at once; each one's output is collected and printed below in plan
# order, so the log reads the same as a sequential run.
$runs = $null
if ($Fast) {
    $runs = @(0..($Plan.Count - 1) | ForEach-Object -ThrottleLimit ([Environment]::ProcessorCount) -Parallel {
            Set-Location -LiteralPath $using:here
            $child = ($using:Plan)[$_]
            $sw = [System.Diagnostics.Stopwatch]::StartNew()
            $out = @(& $using:pwsh -NoProfile -File $child *>&1 | ForEach-Object { "$_" })
            [pscustomobject]@{ Index = $_; Lines = $out; Code = $LASTEXITCODE; Seconds = $sw.Elapsed.TotalSeconds }
        } | Sort-Object Index)
}

$results = @()
$savedSec = 0.0
$reusedCount = 0
$ranCount = 0
$anyCombined = $false

for ($i = 0; $i -lt $Plan.Count; $i++) {
    $child = $Plan[$i]
    $normChild = if ($hasInputHasher) { ConvertTo-NormalizedGatePath $child } else { ($child -replace '\\', '/') -replace '^\./', '' }
    $name = [System.IO.Path]::GetFileNameWithoutExtension($child)
    $childInputHash = if ($currentInputHashes.ContainsKey($normChild)) { $currentInputHashes[$normChild] } else { $null }

    $prevChild = $null
    if ($rerunUsable) {
        if ($prevByScript.ContainsKey($normChild)) { $prevChild = $prevByScript[$normChild] }
        elseif ($prevByName.ContainsKey($name)) { $prevChild = $prevByName[$name] }
    }

    $canReuseWhole = $false
    if ($Rerun -and $rerunUsable -and $hasInputHasher -and $prevChild -and $childInputHash) {
        $isReusable = Test-GateChildReusable $normChild
        $prevPassed = ($prevChild.code -in 0, 3) -and (-not $prevChild.notApplicable)
        $prevHashMatch = $prevChild.inputHash -and ($prevChild.inputHash -eq $childInputHash)
        $prevHasProvenance = [bool]($prevChild.ranAt -and $prevChild.ranTree)
        if ($isReusable -and $prevPassed -and $prevHashMatch -and $prevHasProvenance) {
            $canReuseWhole = $true
        }
    }

    Write-Host ""
    if ($canReuseWhole) {
        Write-Host "== $name == (reused; inputs unchanged since $($prevChild.ranAt))" -ForegroundColor DarkCyan
        Write-Host "  $($prevChild.verdict)" -ForegroundColor DarkGray
        $prevSec = if ($null -ne $prevChild.seconds) { [double]$prevChild.seconds } else { 0.0 }
        $savedSec += $prevSec
        $reusedCount++
        $anyCombined = $true
        $rec = [pscustomobject]@{
            Name            = $name
            Script          = $normChild
            Code            = [int]$prevChild.code
            Verdict         = [string]$prevChild.verdict
            NotApplicable   = [bool]$prevChild.notApplicable
            Seconds         = [math]::Round($prevSec, 1)
            InputHash       = $childInputHash
            Reused          = $true
            RanAt           = [string]$prevChild.ranAt
            RanTree         = [string]$prevChild.ranTree
            CorpusInputHash = if ($prevChild.PSObject.Properties['corpusInputHash']) { $prevChild.corpusInputHash } else { $null }
            CorpusPassed    = if ($prevChild.PSObject.Properties['corpusPassed']) { [bool]$prevChild.corpusPassed } else { $false }
            CorpusReused    = if ($prevChild.PSObject.Properties['corpusReused']) { [bool]$prevChild.corpusReused } else { $false }
            CorpusSeconds   = if ($prevChild.PSObject.Properties['corpusSeconds']) { [double]$prevChild.corpusSeconds } else { 0.0 }
            CorpusRanAt     = if ($prevChild.PSObject.Properties['corpusRanAt']) { $prevChild.corpusRanAt } else { $null }
            CorpusRanTree   = if ($prevChild.PSObject.Properties['corpusRanTree']) { $prevChild.corpusRanTree } else { $null }
        }
        $results += $rec
        continue
    }

    Write-Host "== $name ==" -ForegroundColor Cyan
    $logFile = "temp/logs/check-$name.log"
    $reuseCorpusPass = $false
    if ($Rerun -and $rerunUsable -and $hasInputHasher -and $normChild -eq 'scripts/test.ps1' -and $prevChild -and $currentCorpusHash) {
        $prevCorpusOk = ($prevChild.PSObject.Properties['corpusPassed'] -and [bool]$prevChild.corpusPassed)
        $prevCorpusHashMatch = ($prevChild.PSObject.Properties['corpusInputHash'] -and $prevChild.corpusInputHash -and ($prevChild.corpusInputHash -eq $currentCorpusHash))
        $prevCorpusProv = ($prevChild.PSObject.Properties['corpusRanAt'] -and $prevChild.corpusRanAt -and $prevChild.PSObject.Properties['corpusRanTree'] -and $prevChild.corpusRanTree)
        if ($prevCorpusOk -and $prevCorpusHashMatch -and $prevCorpusProv) {
            $reuseCorpusPass = $true
        }
    }

    $ranAtNow = (Get-Date).ToString('o')
    if ($runs) {
        $lines = @($runs[$i].Lines)
        Write-GateText $logFile $lines
        foreach ($line in $lines) { Write-Host $line }
        $code = $runs[$i].Code
        $seconds = $runs[$i].Seconds
    } else {
        $sw = [System.Diagnostics.Stopwatch]::StartNew()
        # Release mode of the documentation check: any debt fails here, where the fast tier only counts it
        # (D2HTML-0381).
        $childArgs = @()
        if ($normChild -eq 'scripts/help-check.ps1') { $childArgs += '-Release' }
        if ($reuseCorpusPass) {
            $childArgs += '-ReuseCorpus'
            Write-Host "  (reusing corpus pass; inputs unchanged since $($prevChild.corpusRanAt))" -ForegroundColor DarkCyan
        }
        if (Get-Command Invoke-FileDoRun -ErrorAction SilentlyContinue) {
            $runArgs = @('-NoProfile', '-File', $child) + $childArgs
            $res = Invoke-FileDoRun -Program $pwsh -Arguments $runArgs -LogPath $logFile -Echo
            $code = $res.ExitCode
            $logPath = if ($res.LogPath) { $res.LogPath } else { $logFile }
            $logText = if (Test-GatePath $logPath) { Read-GateText $logPath } else { '' }
            $lines = if ($logText.Length -eq 0) { @() } else { @($logText -split "`r?`n") }
        } else {
            # native-guard: fallback when lib/filedo-cli.ps1 is absent
            $lines = @(& $pwsh -NoProfile -File $child @childArgs *>&1 | Tee-Object -FilePath $logFile | ForEach-Object { Write-Host $_; "$_" })
            $code = $LASTEXITCODE
        }
        $seconds = $sw.Elapsed.TotalSeconds
    }
    $ranCount++
    # The wall time is the record the fast / release tier is judged from (configs/check-placement.jsonl).
    Write-Host "$name took $([math]::Round($seconds, 1).ToString([cultureinfo]::InvariantCulture)) s" -ForegroundColor DarkGray
    # The child's own verdict line, when it printed one; a child that died without one is quoted
    # by its exit code, and an unknown code is read as a failure (CHECK-VERDICT section 6).
    $verdict = @($lines | Where-Object { $_ -match "^${name}: (PASS|FAIL|COULD NOT VERIFY|NOT APPLICABLE)" }) | Select-Object -Last 1
    if (-not $verdict) { $verdict = "${name}: (no verdict line; exit $code)" }
    # NOT APPLICABLE travels with exit 0 (CHECK-VERDICT 10A): the caller switched the work off, so it
    # is counted as skipped, never as passed. The exit code wins over the word.
    $notApplicable = ($code -eq 0) -and ($verdict -match "^${name}: NOT APPLICABLE")
    # Exit 4 is "not looked at yet" (a lock held by another run), not a verdict: an aggregator that
    # does not queue answers it as could-not-verify (rule 2.1); any other unknown code is a failure.
    if ($code -eq 4) { $code = 2 } elseif ($code -notin 0, 1, 2, 3) { $code = 1 }

    $corpusPassed = $false
    $corpusReused = $false
    $corpusSec = 0.0
    $corpusRanAt = $null
    $corpusRanTree = $null
    if ($normChild -eq 'scripts/test.ps1') {
        if ($reuseCorpusPass) {
            $corpusPassed = $true
            $corpusReused = $true
            $corpusSec = if ($prevChild.PSObject.Properties['corpusSeconds']) { [double]$prevChild.corpusSeconds } else { 0.0 }
            $corpusRanAt = [string]$prevChild.corpusRanAt
            $corpusRanTree = [string]$prevChild.corpusRanTree
            $savedSec += $corpusSec
            $anyCombined = $true
        } elseif (Test-GatePath 'temp/logs/test-state.json') {
            try {
                $ts = Read-GateText 'temp/logs/test-state.json' | ConvertFrom-Json
                $corpusPassed = [bool]$ts.corpusPassed
                $corpusSec = if ($null -ne $ts.corpusSeconds) { [double]$ts.corpusSeconds } else { 0.0 }
                if ($corpusPassed) {
                    $corpusRanAt = $ranAtNow
                    $corpusRanTree = $treeBefore
                }
            } catch {
                $corpusPassed = $false
            }
        }
    }

    $results += [pscustomobject]@{
        Name            = $name
        Script          = $normChild
        Code            = $code
        Verdict         = $verdict
        NotApplicable   = $notApplicable
        Seconds         = [math]::Round($seconds, 1)
        InputHash       = $childInputHash
        Reused          = $false
        RanAt           = $ranAtNow
        RanTree         = $treeBefore
        CorpusInputHash = if ($normChild -eq 'scripts/test.ps1') { $currentCorpusHash } else { $null }
        CorpusPassed    = $corpusPassed
        CorpusReused    = $corpusReused
        CorpusSeconds   = [math]::Round($corpusSec, 1)
        CorpusRanAt     = $corpusRanAt
        CorpusRanTree   = $corpusRanTree
    }
}

Write-Host ""
Write-Host "summary:" -ForegroundColor Cyan
foreach ($r in $results) {
    $tag = if ($r.Reused) { ' [reused]' } elseif ($r.CorpusReused) { ' [corpus reused]' } else { '' }
    Write-Host "  [$($r.Code)] $($r.Verdict)$tag"
}

$failed = @($results | Where-Object Code -EQ 1)
$unverified = @($results | Where-Object Code -EQ 2)
$advisory = @($results | Where-Object Code -EQ 3)
if ($failed) { $code = 1; $named = $failed }
elseif ($unverified) { $code = 2; $named = $unverified }
elseif ($advisory) { $code = 3; $named = $advisory }
else { $code = 0; $named = @() }
$detail = if ($named) { "$($named.Count): " + (($named | ForEach-Object Name) -join ', ') } else { '' }

# Hashed again after the last child: a different tree means an edit landed while the gate ran, and
# the children judged a mix of the two. That is not evidence about either, so it is not a pass.
$treeAfter = if ($Fast) { $null } else { Get-WorkingTreeHash }
$treeMoved = $treeBefore -ne $treeAfter
if ($treeMoved) {
    Write-Host "  the working tree changed while the gate ran (tree $treeBefore before, $treeAfter after)" -ForegroundColor Magenta
    if ($code -ne 1) { $code = 2; $detail = 'the working tree changed during the run' }
}

# Not-applicable children are counted with the skipped, in the parenthesis of an otherwise clean
# verdict. Only when every quoted child answered so does the aggregator answer NOT APPLICABLE
# (exit 0, still not a pass); any other mix follows the precedence above.
$skipped = @($results | Where-Object NotApplicable)
$word = Get-VerdictWord $code
if ($code -eq 0 -and $skipped) {
    $detail = "$($skipped.Count) skipped: " + (($skipped | ForEach-Object Name) -join ', ')
    if ($skipped.Count -eq $results.Count) { $word = 'NOT APPLICABLE' }
}

$durationSec = [math]::Round($gateSw.Elapsed.TotalSeconds, 1)
$savedRounded = [math]::Round($savedSec, 1)

if (-not $Fast) {
    $prevEap = $ErrorActionPreference
    $ErrorActionPreference = 'SilentlyContinue'
    $head = (& git rev-parse HEAD 2>$null)
    $dirty = [bool](& git status --porcelain 2>$null)
    $ErrorActionPreference = $prevEap

    $childRecords = @($results | ForEach-Object {
        $obj = [ordered]@{
            name          = $_.Name
            script        = $_.Script
            code          = $_.Code
            verdict       = $_.Verdict
            notApplicable = $_.NotApplicable
            seconds       = $_.Seconds
            inputHash     = $_.InputHash
            reused        = $_.Reused
            ranAt         = $_.RanAt
            ranTree       = if ($treeMoved -and -not $_.Reused) { $null } else { $_.RanTree }
        }
        if ($_.Script -eq 'scripts/test.ps1') {
            $obj['corpusInputHash'] = $_.CorpusInputHash
            $obj['corpusPassed'] = $_.CorpusPassed
            $obj['corpusReused'] = $_.CorpusReused
            $obj['corpusSeconds'] = $_.CorpusSeconds
            $obj['corpusRanAt'] = $_.CorpusRanAt
            $obj['corpusRanTree'] = if ($treeMoved -and -not $_.CorpusReused) { $null } else { $_.CorpusRanTree }
        }
        $obj
    })

    $nowIso = (Get-Date).ToString('o')
    $verdictText = "check: $word" + $(if ($detail) { " ($detail)" } else { '' })
    $evidence = [ordered]@{
        verdict      = $verdictText
        code         = $code
        head         = if ($head) { $head.Trim() } else { $null }
        # The tree scripts/release.ps1 matches against HEAD: empty when the tree moved under the gate.
        tree         = if ($treeMoved) { $null } else { $treeAfter }
        treeBefore   = $treeBefore
        treeAfter    = $treeAfter
        dirty        = $dirty
        time         = $nowIso
        durationSec  = $durationSec
        savedSec     = $savedRounded
        rerun        = [bool]$Rerun
        combined     = [bool]$anyCombined
        ranCount     = $ranCount
        reusedCount  = $reusedCount
        subject      = 'Go edition (windows/amd64) + extension edition (node); see each child banner'
        # What ran, as given. release.ps1 compares it with configs/check-placement.jsonl itself rather
        # than trusting fullPlan, which is here for a reader.
        plan         = @($Plan)
        fullPlan     = ($Plan.Count -eq $defaultPlan.Count) -and -not @($defaultPlan | Where-Object { $_ -notin $Plan })
        children     = $childRecords
    }
    Write-GateText 'temp/logs/gate-evidence.json' ($evidence | ConvertTo-Json -Depth 6)

    # Append a durable timing record so every full and rerun pass of a release is measured on disk (D2HTML-0279).
    $modeLabel = if ($isSubset) { 'subset' } elseif ($Rerun) { 'rerun' } else { 'full' }
    $childTimes = [ordered]@{}
    foreach ($r in $results) { $childTimes[$r.Name] = $r.Seconds }
    $histRow = [ordered]@{
        time        = $nowIso
        mode        = $modeLabel
        verdict     = $verdictText
        code        = $code
        tree        = if ($treeMoved) { $null } else { $treeAfter }
        durationSec = $durationSec
        savedSec    = $savedRounded
        ranCount    = $ranCount
        reusedCount = $reusedCount
        ran         = @($results | Where-Object { -not $_.Reused } | ForEach-Object Name)
        reused      = @($results | Where-Object { $_.Reused } | ForEach-Object Name)
        failed      = @($failed | ForEach-Object Name)
        children    = $childTimes
    }
    Write-GateText 'temp/logs/gate-history.jsonl' ($histRow | ConvertTo-Json -Compress -Depth 4) -Append
}

$timingNote = if ($anyCombined) {
    "check timing: $($durationSec.ToString([cultureinfo]::InvariantCulture)) s wall ($ranCount ran, $reusedCount reused, saved $($savedRounded.ToString([cultureinfo]::InvariantCulture)) s)"
} else {
    "check timing: $($durationSec.ToString([cultureinfo]::InvariantCulture)) s wall ($ranCount ran)"
}
Write-Host ""
Write-Host $timingNote -ForegroundColor DarkGray
if ($word -eq 'NOT APPLICABLE') {
    # verdict.ps1 maps a code to a word, and this word shares exit 0 with PASS.
    Write-Host "check: NOT APPLICABLE ($detail)" -ForegroundColor Yellow
    exit 0
}
Exit-Verdict 'check' $code $detail
