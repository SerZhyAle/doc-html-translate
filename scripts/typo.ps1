# typos gate. Exit codes and the last line follow CHECK-VERDICT (scripts/lib/verdict.ps1):
# a missing `typos` is "could not verify" (2), never "failed" - nothing was inspected.
$ErrorActionPreference = "Stop"
. "$PSScriptRoot/lib/verdict.ps1"
$script:TypoFileDoHelper = Join-Path $PSScriptRoot "lib/filedo-cli.ps1"
if (Test-Path -LiteralPath $script:TypoFileDoHelper) { . $script:TypoFileDoHelper } # native-guard: loads the library itself

if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) {
    New-FileDoDirectory -Path "temp/logs"
} else {
    New-Item -ItemType Directory -Force -Path "temp/logs" | Out-Null
}

if (-not $(if (Get-Command Get-FileDoCommandPath -ErrorAction SilentlyContinue) { Get-FileDoCommandPath -Name 'typos' } else { Get-Command typos -ErrorAction SilentlyContinue })) {
    Write-Host "typos not found on PATH. Run ./scripts/bootstrap-tools.ps1"
    Exit-Verdict 'typo' 2 'typos absent'
}
Write-Subject 'typo' "whole repository, configs/.typos.toml, $(Get-TreeLabel)"

if (Get-Command Invoke-FileDoRun -ErrorAction SilentlyContinue) {
    $typoRes = Invoke-FileDoRun -Program 'typos' -Arguments @('--config', 'configs/.typos.toml', '.') -LogPath 'temp/logs/typo.log' -Echo
    $typoExit = $typoRes.ExitCode
} else {
    typos --config configs/.typos.toml . *>&1 | Tee-Object -FilePath "temp/logs/typo.log" # native-guard: fallback when lib/filedo-cli.ps1 is absent
    $typoExit = $LASTEXITCODE
}
if ($typoExit -ne 0) {
    Write-Host "See temp/logs/typo.log"
    Exit-Verdict 'typo' 1
}

Exit-Verdict 'typo' 0
