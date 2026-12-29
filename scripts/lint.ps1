# golangci-lint gate. Exit codes and the last line follow CHECK-VERDICT (scripts/lib/verdict.ps1):
# 0 pass, 1 source findings, 2 analysis unavailable or incomplete.
$ErrorActionPreference = "Stop"
$PSNativeCommandUseErrorActionPreference = $false
. "$PSScriptRoot/lib/verdict.ps1"
. "$PSScriptRoot/lib/gobuildtags.ps1"
$script:LintFileDoHelper = Join-Path $PSScriptRoot "lib/filedo-cli.ps1"
if (Test-Path -LiteralPath $script:LintFileDoHelper) { . $script:LintFileDoHelper } # native-guard: loads the library itself

if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) {
    New-FileDoDirectory -Path "temp/logs"
} else {
    New-Item -ItemType Directory -Force -Path "temp/logs" | Out-Null
}

if (-not $(if (Get-Command Get-FileDoCommandPath -ErrorAction SilentlyContinue) { Get-FileDoCommandPath -Name 'golangci-lint' } else { Get-Command golangci-lint -ErrorAction SilentlyContinue })) {
    Write-Host "golangci-lint not found on PATH. Run ./scripts/bootstrap-tools.ps1"
    Exit-Verdict 'lint' 2 'golangci-lint absent'
}
if (-not $(if (Get-Command Get-FileDoCommandPath -ErrorAction SilentlyContinue) { Get-FileDoCommandPath -Name 'go' } else { Get-Command go -ErrorAction SilentlyContinue })) {
    Exit-Verdict 'lint' 2 'Go absent'
}
try {
    $lintVersion = (& golangci-lint version 2>&1 | Out-String)
    $lintVersionExit = $LASTEXITCODE
    $goVersion = (& go version 2>&1 | Out-String)
    $goVersionExit = $LASTEXITCODE
} catch {
    Write-Host $_
    Exit-Verdict 'lint' 2 'could not query the tool versions'
}
if ($lintVersionExit -ne 0 -or $goVersionExit -ne 0 -or
    $lintVersion -notmatch 'built with go(\d+)\.(\d+)') {
    Exit-Verdict 'lint' 2 'cannot determine linter Go version'
}
$lintGo = [version]::new([int]$Matches[1], [int]$Matches[2])
if ($goVersion -notmatch 'go version go(\d+)\.(\d+)') {
    Exit-Verdict 'lint' 2 'cannot determine active Go version'
}
$activeGo = [version]::new([int]$Matches[1], [int]$Matches[2])
if ($activeGo -gt $lintGo) {
    Exit-Verdict 'lint' 2 "golangci-lint built with Go $lintGo cannot inspect Go $activeGo; update golangci-lint"
}
Write-Subject 'lint' "Go source, configs/.golangci.yml, $(Get-TreeLabel)"

# Reserve a distinct exit for findings. The runner can also log an error alongside findings.
$findingsExitCode = 10
$analysisError = $false
$analysisErrorPattern = '^level=error\b|:\d+:\d+: .*\b(?:could not load export data|export data version \d+ is greater)\b.* \(typecheck\)$'
try {
    if (Get-Command Invoke-FileDoRun -ErrorAction SilentlyContinue) {
        $lintRes = Invoke-FileDoRun -Program 'golangci-lint' -Arguments @('run', '--config', 'configs/.golangci.yml', '--issues-exit-code', "$findingsExitCode", '--color', 'never', './...') -LogPath 'temp/logs/lint.log' -Echo
        $lintExit = $lintRes.ExitCode
        $lintLogPath = if ($lintRes.LogPath) { $lintRes.LogPath } else { 'temp/logs/lint.log' }
        $lintLogText = if (Test-FileDoPath -Path $lintLogPath) { Read-FileDoText -Path $lintLogPath } else { '' }
        foreach ($lintLine in ($lintLogText -split "`r?`n")) {
            if ($lintLine -match $analysisErrorPattern) {
                $analysisError = $true
                break
            }
        }
    } else {
        & golangci-lint run --config configs/.golangci.yml --issues-exit-code $findingsExitCode --color never ./... 2>&1 |
            ForEach-Object {
                if ("$_" -match $analysisErrorPattern) {
                    $analysisError = $true
                }
                $_
            } | Tee-Object -FilePath "temp/logs/lint.log" # native-guard: fallback when lib/filedo-cli.ps1 is absent
        $lintExit = $LASTEXITCODE
    }
} catch {
    Write-Host $_
    Exit-Verdict 'lint' 2 'could not complete the golangci-lint run'
}
if ($analysisError -or $lintExit -notin @(0, $findingsExitCode)) {
    Write-Host "See temp/logs/lint.log"
    Exit-Verdict 'lint' 2 "golangci-lint analysis failed, exit $lintExit"
}
if ($lintExit -eq $findingsExitCode) {
    Write-Host "See temp/logs/lint.log"
    Exit-Verdict 'lint' 1
}

Exit-Verdict 'lint' 0
