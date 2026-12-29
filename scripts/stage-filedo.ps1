<#
.SYNOPSIS
  Put the carried filedo.exe (canon "Carried FileDO") into an x64 package payload.

.DESCRIPTION
  Takes the current stable FileDO release, verifies the zip against its published SHA-256, probes
  the calls the program makes, and writes into -Dest:
    filedo.exe           the released binary, unmodified
    filedo.carried       the marker of a private copy (FileDO then writes no install record)
    filedo-version.txt   the FileDO version and the zip's SHA-256
  -Notices appends the release's LICENSE and THIRD-PARTY-NOTICES.txt to the payload's notices file.
  Any failure stops the build: a package is never made without the engine.

  The probe checks the `commands --compact --json` manifest (falling back to `commands --json`) for the
  file verbs and options the program calls (`unsecure` with `to`, `-y`, `pe:`; `delete` with `--yes`,
  `--json`, `nohist`), then runs `secure`, `unsecure`, and `delete --dry-run` against scratch files
  to verify the staged copy works end to end. On non-Windows cross-compile hosts (such as ubuntu-latest
  in CI), pass `-SkipProbe` to verify version, SHA-256, archive entries, non-empty notices, and the PE
  header (`MZ`) without executing `filedo.exe`.

.PARAMETER Archive
  A local FileDO-<version>-windows-x64.zip with its .sha256 beside it, instead of downloading.

.PARAMETER NewerThan
  The version must be above this: 2612161400 is the last release that does not honour the
  filedo.carried marker (FILEDO-0573).

.PARAMETER SkipProbe
  Skip executing Windows-only `filedo.exe` manifest and behavioural probes on non-Windows cross-compile
  hosts. Refused on Windows.
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Dest,
    [string]$Notices,
    [string]$Archive,
    [string]$NewerThan = '2612161400',
    [switch]$SkipProbe
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$RepoRoot = Split-Path -Parent $PSScriptRoot
$Cache = Join-Path $RepoRoot 'temp/filedo'
# Uses the machine's FileDO when there is one; a bootstrap without any FileDO runs the native fallbacks.
. (Join-Path $PSScriptRoot 'lib/filedo-cli.ps1')

if (-not (Test-FileDoPath -Path $Dest -PathType Container)) { throw "stage-filedo: no payload folder: $Dest" }
$onWindows = ($env:OS -eq 'Windows_NT') -or ($null -ne $IsWindows -and $IsWindows)
if ($SkipProbe -and $onWindows) {
    throw 'stage-filedo: -SkipProbe is only allowed on non-Windows cross-compile hosts'
}
if (-not $onWindows -and -not $SkipProbe) {
    throw 'stage-filedo: cannot execute Windows filedo.exe probes on this OS; pass -SkipProbe for non-Windows cross-compile staging'
}

if (-not $Archive) {
    $headers = @{ 'User-Agent' = 'doc-html-translate-build'; Accept = 'application/vnd.github+json' }
    if ($env:GITHUB_TOKEN) { $headers.Authorization = "Bearer $env:GITHUB_TOKEN" }
    # native-guard: the request carries GITHUB_TOKEN, which must never reach a command line
    $release = Invoke-RestMethod -Uri 'https://api.github.com/repos/SerZhyAle/FileDO/releases/latest' -Headers $headers
    $name = "FileDO-$($release.tag_name.TrimStart('v'))-windows-x64.zip"
    $asset = $release.assets | Where-Object name -CEQ $name
    $sum = $release.assets | Where-Object name -CEQ "$name.sha256"
    if (-not $asset -or -not $sum) { throw "stage-filedo: release $($release.tag_name) has no $name with its .sha256" }
    New-FileDoDirectory -Path $Cache
    $Archive = Join-Path $Cache $name
    $null = Save-FileDoUrl -Uri $sum.browser_download_url -Destination "$Archive.sha256" -Replace -Timeout '600s'
    if (-not (Test-FileDoPath -Path $Archive)) {
        $null = Save-FileDoUrl -Uri $asset.browser_download_url -Destination $Archive -Timeout '600s'
    }
}

if ((Split-Path -Leaf $Archive) -notmatch '^FileDO-(\d{10})-windows-x64\.zip$') {
    throw "stage-filedo: unexpected archive name: $Archive"
}
$version = $Matches[1]
if ([long]$version -le [long]$NewerThan) {
    throw "stage-filedo: FileDO $version does not honour the filedo.carried marker; a release newer than $NewerThan is needed (FILEDO-0573)"
}
$want = ((Read-FileDoText -Path "$Archive.sha256").Trim() -split '\s+')[0]
$got = Get-FileDoSha256 -Path $Archive -Upper
if ($got -ne $want) {
    Remove-FileDoItem -Path $Archive -Permanent   # a cut download must not stick in the cache
    throw "stage-filedo: SHA-256 of FileDO $version is $got, the release says $want"
}

$work = Join-Path $Cache ("work-" + [guid]::NewGuid().ToString('N').Substring(0, 8))
New-FileDoDirectory -Path $work
$saved = $env:FILEDO_STATE_DIR
try {
    foreach ($entry in 'filedo.exe', 'LICENSE', 'THIRD-PARTY-NOTICES.txt') {
        try {
            Expand-FileDoArchiveEntry -Archive $Archive -Entry $entry -Destination (Join-Path $work $entry) -Replace
        } catch {
            throw "stage-filedo: $entry could not be extracted from FileDO $version ($($_.Exception.Message))"
        }
    }

    foreach ($notice in 'LICENSE', 'THIRD-PARTY-NOTICES.txt') {
        $noticeInfo = Get-FileDoFileInfo -Path (Join-Path $work $notice)
        if (-not $noticeInfo -or $noticeInfo.SizeBytes -le 0) {
            throw "stage-filedo: $notice extracted from FileDO $version is empty"
        }
    }
    $exe = Join-Path $work 'filedo.exe'
    $magic = Read-FileDoBytes -Path $exe -Length 2
    if ($magic.Length -ne 2 -or $magic[0] -ne 0x4D -or $magic[1] -ne 0x5A) {
        throw "stage-filedo: extracted filedo.exe from FileDO $version is not a Windows PE executable"
    }

    Write-FileDoText -Path (Join-Path $work 'filedo.carried') -Content ("Private copy carried by Doc-HTML-Translate." + [Environment]::NewLine) -Replace
    if (-not $SkipProbe) {
        # Verify the commands --json contract (canon "Carried FileDO"): file verbs live in families[].operations[].
        $env:FILEDO_STATE_DIR = Join-Path $work 'state'
        $manifestOut = & $exe commands --compact --json 2>&1
        if ($LASTEXITCODE -ne 0) {
            $manifestOut = & $exe commands --json 2>&1
            if ($LASTEXITCODE -ne 0) {
                throw "stage-filedo: FileDO $version refused commands --json (exit $LASTEXITCODE): $($manifestOut -join ' | ')"
            }
        }
        $manifest = ($manifestOut -join "`n") | ConvertFrom-Json
        $opOptions = @{}
        foreach ($fam in @($manifest.families)) {
            foreach ($op in @($fam.operations)) {
                if ($op -and $op.name) {
                    $opOptions[[string]$op.name] = @($op.options | ForEach-Object { [string]$_ })
                }
            }
        }
        $required = [ordered]@{
            'unsecure' = @('to', '-y', 'pe:')
            'delete'   = @('--yes', '--json', 'nohist')
        }
        foreach ($verb in $required.Keys) {
            if (-not $opOptions.ContainsKey($verb)) {
                throw "stage-filedo: FileDO $version commands --json is missing required operation '$verb'"
            }
            foreach ($opt in $required[$verb]) {
                if ($opOptions[$verb] -notcontains $opt) {
                    throw "stage-filedo: FileDO $version operation '$verb' is missing required option '$opt'"
                }
            }
        }

        # Probe the two calls of the program, on files of our own, with the state kept here.
        $plain = Join-Path $work 'probe.txt'
        $sealed = Join-Path $work 'sealed'
        $opened = Join-Path $work 'opened'
        New-FileDoDirectory -Path $sealed, $opened
        Write-FileDoText -Path $plain -Content ("probe" + [Environment]::NewLine) -Replace
        function Invoke-Probe([string]$What, [string[]]$Arguments) {
            $out = & $exe @Arguments 2>&1
            if ($LASTEXITCODE -ne 0) { throw "stage-filedo: FileDO $version refused $What (exit $LASTEXITCODE): $($out -join ' | ')" }
        }
        Invoke-Probe 'secure' @('--no-history', $plain, 'secure', 'to', $sealed, 'p:', '-y')
        $container = @(Get-FileDoFiles -Path $sealed -Name '*.fd-sec' -Depth 1) | Select-Object -First 1
        if (-not $container) { throw "stage-filedo: FileDO $version wrote no .fd-sec" }
        Invoke-Probe 'unsecure' @('--no-history', $container.FullName, 'unsecure', 'to', $opened, 'p:', '-y')
        Invoke-Probe 'delete' @('delete', $plain, '--yes', '--json', 'nohist', '--dry-run')
        # native-guard: oracle for the staged FileDO, which must not be judged by FileDO
        if (-not (Test-Path -LiteralPath $plain)) { throw "stage-filedo: FileDO $version deleted a file on a dry run" }
    } else {
        Write-Host "stage-filedo: skipping Windows-only probes on non-Windows host (-SkipProbe)"
    }

    foreach ($f in 'filedo.exe', 'filedo.carried') {
        Copy-FileDoItem -Source (Join-Path $work $f) -Destination (Join-Path $Dest $f) -Replace -Permanent
    }
    Write-FileDoText -Path (Join-Path $Dest 'filedo-version.txt') -Content ("FileDO $version`n$($got.ToLowerInvariant())  $(Split-Path -Leaf $Archive)" + [Environment]::NewLine) -Replace
    if ($Notices) {
        $text = @(
            '', ('=' * 79), "FileDO $version (filedo.exe, carried in this package) - LICENSE", ('=' * 79), ''
            Read-FileDoText -Path (Join-Path $work 'LICENSE')
            '', ('=' * 79), "FileDO $version - third-party notices", ('=' * 79), ''
            Read-FileDoText -Path (Join-Path $work 'THIRD-PARTY-NOTICES.txt')
        )
        Write-FileDoText -Path $Notices -Content (($text -join [Environment]::NewLine) + [Environment]::NewLine) -Append
    }
} finally {
    $env:FILEDO_STATE_DIR = $saved
    Remove-FileDoItem -Path $work -Permanent -IgnoreErrors
}

Write-Host "stage-filedo: FileDO $version staged into $Dest"
exit 0
