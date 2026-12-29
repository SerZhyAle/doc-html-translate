# Extension-edition unit tests (node --test over extension/test/*.test.mjs). Exit codes and the last
# line follow CHECK-VERDICT (scripts/lib/verdict.ps1): no Node or no installed dev dependencies is
# "could not verify" (2) - the JS edition was not inspected, which is not the same as it passing.
$ErrorActionPreference = "Stop"
. "$PSScriptRoot/lib/verdict.ps1"
$script:TestExtFileDoHelper = Join-Path $PSScriptRoot "lib/filedo-cli.ps1"
if (Test-Path -LiteralPath $script:TestExtFileDoHelper) { . $script:TestExtFileDoHelper } # native-guard: loads the library itself

if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) {
    New-FileDoDirectory -Path "temp/logs"
} else {
    New-Item -ItemType Directory -Force -Path "temp/logs" | Out-Null
}
$log = Join-Path (Get-Location) "temp/logs/test-extension.log"

if (-not $(if (Get-Command Get-FileDoCommandPath -ErrorAction SilentlyContinue) { Get-FileDoCommandPath -Name 'node' } else { Get-Command node -ErrorAction SilentlyContinue })) {
    Write-Host "node not found on PATH - the extension edition cannot be tested here."
    Exit-Verdict 'test-extension' 2 'node absent'
}
$hasModules = if (Get-Command Test-FileDoPath -ErrorAction SilentlyContinue) { Test-FileDoPath -Path 'extension/node_modules' } else {
    Test-Path -LiteralPath 'extension/node_modules' # native-guard: fallback when the library is absent
}
if (-not $hasModules) {
    Write-Host "extension/node_modules is missing (the DOM tests need linkedom). Run: cd extension; npm ci"
    Exit-Verdict 'test-extension' 2 'dev dependencies not installed'
}
$nodeVersion = (& node --version).Trim()
Write-Subject 'test-extension' "extension edition (JS), node $nodeVersion, extension/test/*.test.mjs, $(Get-TreeLabel)"

# The spec reporter is forced: piped output would otherwise switch node to TAP, and the summary
# lines read below are the spec reporter's.
if (Get-Command Invoke-FileDoRun -ErrorAction SilentlyContinue) {
    $res = Invoke-FileDoRun -Program 'node' -Arguments @('--test', '--test-reporter=spec', 'test/*.test.mjs') -WorkingDirectory 'extension' -LogPath $log
    $code = $res.ExitCode
    $logPath = if ($res.LogPath) { $res.LogPath } else { $log }
    $logText = if (Test-FileDoPath -Path $logPath) { Read-FileDoText -Path $logPath } else { '' }
    $lines = if ($logText.Length -eq 0) { @() } else { @($logText -split "`r?`n") }
} else {
    Push-Location extension
    try {
        # node writes UTF-8; a console-less host would decode it with the OEM page and lose the skip marks.
        [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
        # native-guard: fallback when lib/filedo-cli.ps1 is absent
        $lines = @(& node --test --test-reporter=spec "test/*.test.mjs" *>&1 | Tee-Object -FilePath $log | ForEach-Object { "$_" })
        $code = $LASTEXITCODE
    } finally {
        Pop-Location
    }
}

# Print the failures and the summary, not 150 green ticks.
$lines | Where-Object { $_ -notmatch '^\s*[\u2714]' -and ($_ -match '^\s*[\u2716\u2139]' -or $_ -match 'Error' -or $_ -match 'tests\s+\d+' -or $_ -match 'pass\s+\d+') } | ForEach-Object { Write-Host $_ }

function Get-Count([string]$label) {
    $m = $lines | Select-String -Pattern "(?:^|\s)$label\s+(\d+)" | Select-Object -Last 1
    if ($m) { return [int]$m.Matches[0].Groups[1].Value }
    return 0
}
$tests = Get-Count 'tests'
$fail = Get-Count 'fail'
$skipped = Get-Count 'skipped'
$todo = Get-Count 'todo'
# Node's `tests` total includes the skipped and the todo tests, so it is not the number executed
# (CHECK-VERDICT 2.13: the verdict line's run= is executed tests).
$executed = $tests - $skipped - $todo

# A skipped test is named above the verdict line; the spec reporter marks it with U+FE63.
$skipNames = @($lines | Where-Object { $_ -match '^\s*﹣\s' } | ForEach-Object { ($_ -replace '^\s*﹣\s+', '').Trim() })
if ($skipNames.Count -gt 0) {
    Write-Host "skipped ($($skipNames.Count)) - an environment the run did not have, not a pass on that item:" -ForegroundColor Yellow
    foreach ($s in $skipNames) { Write-Host "  - $s" -ForegroundColor Yellow }
}

if ($code -ne 0 -or $fail -gt 0) {
    Write-Host "See temp/logs/test-extension.log"
    Exit-Verdict 'test-extension' 1 "$(if ($fail -gt 0) { $fail } else { 1 })"
}
if ($executed -le 0) {
    Write-Host "node --test executed no test (no summary line with a count, or every test skipped) - see temp/logs/test-extension.log"
    Exit-Verdict 'test-extension' 2 'no test ran'
}
Exit-Verdict 'test-extension' 0 "run=$executed skipped=$skipped"
