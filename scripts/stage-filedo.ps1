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

  The probe is behavioural: `commands --json` of FileDO lists no file verbs, so it cannot answer
  whether `unsecure` and `delete` take these options.

.PARAMETER Archive
  A local FileDO-<version>-windows-x64.zip with its .sha256 beside it, instead of downloading.

.PARAMETER NewerThan
  The version must be above this: 2612161400 is the last release that does not honour the
  filedo.carried marker (FILEDO-0573).
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Dest,
    [string]$Notices,
    [string]$Archive,
    [string]$NewerThan = '2612161400'
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$RepoRoot = Split-Path -Parent $PSScriptRoot
$Cache = Join-Path $RepoRoot 'temp/filedo'

if (-not (Test-Path -LiteralPath $Dest -PathType Container)) { throw "stage-filedo: no payload folder: $Dest" }

if (-not $Archive) {
    $headers = @{ 'User-Agent' = 'doc-html-translate-build'; Accept = 'application/vnd.github+json' }
    if ($env:GITHUB_TOKEN) { $headers.Authorization = "Bearer $env:GITHUB_TOKEN" }
    $release = Invoke-RestMethod -Uri 'https://api.github.com/repos/SerZhyAle/FileDO/releases/latest' -Headers $headers
    $name = "FileDO-$($release.tag_name.TrimStart('v'))-windows-x64.zip"
    $asset = $release.assets | Where-Object name -CEQ $name
    $sum = $release.assets | Where-Object name -CEQ "$name.sha256"
    if (-not $asset -or -not $sum) { throw "stage-filedo: release $($release.tag_name) has no $name with its .sha256" }
    New-Item -ItemType Directory -Force -Path $Cache | Out-Null
    $Archive = Join-Path $Cache $name
    Invoke-WebRequest -Uri $sum.browser_download_url -OutFile "$Archive.sha256"
    if (-not (Test-Path -LiteralPath $Archive)) {
        Invoke-WebRequest -Uri $asset.browser_download_url -OutFile $Archive
    }
}

if ((Split-Path -Leaf $Archive) -notmatch '^FileDO-(\d{10})-windows-x64\.zip$') {
    throw "stage-filedo: unexpected archive name: $Archive"
}
$version = $Matches[1]
if ([long]$version -le [long]$NewerThan) {
    throw "stage-filedo: FileDO $version does not honour the filedo.carried marker; a release newer than $NewerThan is needed (FILEDO-0573)"
}
$want = ((Get-Content -Raw -LiteralPath "$Archive.sha256").Trim() -split '\s+')[0]
$got = (Get-FileHash -Algorithm SHA256 -LiteralPath $Archive).Hash
if ($got -ne $want) {
    Remove-Item -LiteralPath $Archive -Force   # a cut download must not stick in the cache
    throw "stage-filedo: SHA-256 of FileDO $version is $got, the release says $want"
}

$work = Join-Path $Cache ("work-" + [guid]::NewGuid().ToString('N').Substring(0, 8))
New-Item -ItemType Directory -Force -Path $work | Out-Null
Add-Type -AssemblyName System.IO.Compression.FileSystem
$saved = $env:FILEDO_STATE_DIR
try {
    $zip = [System.IO.Compression.ZipFile]::OpenRead((Resolve-Path -LiteralPath $Archive).Path)
    try {
        foreach ($entry in 'filedo.exe', 'LICENSE', 'THIRD-PARTY-NOTICES.txt') {
            $e = $zip.GetEntry($entry)
            if (-not $e) { throw "stage-filedo: $entry is missing from FileDO $version" }
            [System.IO.Compression.ZipFileExtensions]::ExtractToFile($e, (Join-Path $work $entry), $true)
        }
    } finally { $zip.Dispose() }

    # Probe the two calls of the program, on files of our own, with the state kept here.
    Set-Content -LiteralPath (Join-Path $work 'filedo.carried') -Value 'Private copy carried by Doc-HTML-Translate.' -Encoding ascii
    $exe = Join-Path $work 'filedo.exe'
    $env:FILEDO_STATE_DIR = Join-Path $work 'state'
    $plain = Join-Path $work 'probe.txt'
    $sealed = Join-Path $work 'sealed'
    $opened = Join-Path $work 'opened'
    New-Item -ItemType Directory -Force -Path $sealed, $opened | Out-Null
    Set-Content -LiteralPath $plain -Value 'probe' -Encoding ascii
    function Invoke-Probe([string]$What, [string[]]$Arguments) {
        $out = & $exe @Arguments 2>&1
        if ($LASTEXITCODE -ne 0) { throw "stage-filedo: FileDO $version refused $What (exit $LASTEXITCODE): $($out -join ' | ')" }
    }
    Invoke-Probe 'secure' @('--no-history', $plain, 'secure', 'to', $sealed, 'p:', '-y')
    $container = Get-ChildItem -LiteralPath $sealed -Filter '*.fd-sec' | Select-Object -First 1
    if (-not $container) { throw "stage-filedo: FileDO $version wrote no .fd-sec" }
    Invoke-Probe 'unsecure' @('--no-history', $container.FullName, 'unsecure', 'to', $opened, 'p:', '-y')
    Invoke-Probe 'delete' @('delete', $plain, '--yes', '--json', 'nohist', '--dry-run')
    if (-not (Test-Path -LiteralPath $plain)) { throw "stage-filedo: FileDO $version deleted a file on a dry run" }

    foreach ($f in 'filedo.exe', 'filedo.carried') {
        Copy-Item -LiteralPath (Join-Path $work $f) -Destination (Join-Path $Dest $f) -Force
    }
    Set-Content -LiteralPath (Join-Path $Dest 'filedo-version.txt') -Value "FileDO $version`n$($got.ToLowerInvariant())  $(Split-Path -Leaf $Archive)" -Encoding ascii
    if ($Notices) {
        $text = @(
            '', ('=' * 79), "FileDO $version (filedo.exe, carried in this package) - LICENSE", ('=' * 79), ''
            Get-Content -Raw -LiteralPath (Join-Path $work 'LICENSE')
            '', ('=' * 79), "FileDO $version - third-party notices", ('=' * 79), ''
            Get-Content -Raw -LiteralPath (Join-Path $work 'THIRD-PARTY-NOTICES.txt')
        )
        Add-Content -LiteralPath $Notices -Value $text -Encoding utf8
    }
} finally {
    $env:FILEDO_STATE_DIR = $saved
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}

Write-Host "stage-filedo: FileDO $version staged into $Dest"
exit 0
