<#
.SYNOPSIS
    Packages the portable long-run load test into a single ZIP archive.
.DESCRIPTION
    Collects doc-html-translate.exe, tools/loadtest/run-load-test.ps1, and
    tools/loadtest/README.md into a self-contained ZIP archive ready to copy
    to an external Windows machine.
#>
[CmdletBinding()]
param(
    [string]$ExePath = '',
    [string]$OutZip = '',
    [switch]$Build
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$repoRoot = Split-Path -Parent $PSScriptRoot
. (Join-Path $PSScriptRoot 'lib/filedo-cli.ps1')
if ([string]::IsNullOrWhiteSpace($OutZip)) {
    $OutZip = Join-Path $repoRoot 'temp\load-test\doc-html-translate-load-test.zip'
}

if ($Build) {
    & (Join-Path $PSScriptRoot 'build.ps1')
    if ($LASTEXITCODE -ne 0) {
        throw "build.ps1 failed with exit code $LASTEXITCODE"
    }
}

if ([string]::IsNullOrWhiteSpace($ExePath)) {
    $candidates = @(
        'C:\GD\tc\SZA\_APP\doc-html-translate.exe',
        (Join-Path $repoRoot 'doc-html-translate.exe'),
        (Join-Path $repoRoot 'bin\doc-html-translate.exe')
    )
    foreach ($c in $candidates) {
        if (Test-FileDoPath -Path $c) {
            $ExePath = $c
            break
        }
    }
}

if ([string]::IsNullOrWhiteSpace($ExePath) -or -not (Test-FileDoPath -Path $ExePath)) {
    throw "doc-html-translate.exe not found. Run with -Build or pass -ExePath <path>."
}

$runnerSrc = Join-Path $repoRoot 'tools\loadtest\run-load-test.ps1'
$readmeSrc = Join-Path $repoRoot 'tools\loadtest\README.md'
foreach ($req in @($runnerSrc, $readmeSrc)) {
    if (-not (Test-FileDoPath -Path $req)) {
        throw "Required file missing: $req"
    }
}

$outDir = Split-Path -Parent $OutZip
$stageDir = Join-Path $outDir 'stage'
Remove-FileDoItem -Path $stageDir -Permanent
New-FileDoDirectory -Path $stageDir

Copy-FileDoItem -Source $ExePath -Destination (Join-Path $stageDir 'doc-html-translate.exe') -Replace -Permanent
Copy-FileDoItem -Source $runnerSrc -Destination (Join-Path $stageDir 'run-load-test.ps1') -Replace -Permanent
Copy-FileDoItem -Source $readmeSrc -Destination (Join-Path $stageDir 'README.md') -Replace -Permanent

# Replaces an existing ZIP; the entries sit at the archive root.
New-FileDoZip -Source $stageDir -Destination $OutZip
Remove-FileDoItem -Path $stageDir -Permanent

$zipSizeMb = [Math]::Round((Get-FileDoFileInfo -Path $OutZip).SizeBytes / 1MB, 2)
Write-Host "Packaged load test ZIP: $OutZip ($zipSizeMb MB)"
