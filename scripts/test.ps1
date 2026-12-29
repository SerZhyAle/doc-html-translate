<#
.SYNOPSIS
  Go test gate. Exit codes and the last line follow CHECK-VERDICT (see scripts/lib/verdict.ps1).

.DESCRIPTION
  Runs `go test -json` rather than plain `go test`, because plain `go test` prints `ok` for a
  package whose tests all skipped: a fresh clone without test_doc/ used to print "Tests passed"
  over a full-corpus integration run that never happened.

  Skips are read from the event stream and split in two:
    - a skip whose message starts with "input absent:" means a declared input of the suite is
      missing (the test_doc/ corpus) - the run could not verify what it exists for, exit 2;
    - any other skip (one sample over the size cap, Calibre or 7-Zip not installed, a fixture
      that is only present on some machines) is counted on the verdict line and named above it.

  A passing test may also log a line "advisory: <text>" (tests/site_l10n_test.go does, for a
  translation older than its English source): something found that the change under test cannot be
  charged with. Advisories are named above the verdict and make it PASS WITH ADVISORIES, exit 3.

  A run in which no test executed (a module without test files, or every test skipped) is not a
  pass either: "test: COULD NOT VERIFY (no test ran)".

  Where a tests/ folder exists the run has two passes: every package without TestConvertTestDoc (the
  conversion of the local corpus), then that test alone. A failed first pass ends the run without the
  second and says so; a tests/ folder without that test is COULD NOT VERIFY. With -ReuseCorpus (used by
  scripts/check.ps1 -Rerun when corpus inputs are provably unchanged) the second pass is skipped and
  recorded as reused in temp/logs/test-state.json.

  Last line: "test: PASS (run=N skipped=M)", "test: PASS WITH ADVISORIES (run=N skipped=M
  advisories=A)", "test: FAIL (n)" or "test: COULD NOT VERIFY (n)".
  Raw events go to temp/logs/test.json, the readable log to temp/logs/test.log, and corpus pass metadata
  to temp/logs/test-state.json.
#>
param(
    [switch]$ReuseCorpus
)
$ErrorActionPreference = "Stop"
. "$PSScriptRoot/lib/verdict.ps1"
. "$PSScriptRoot/lib/gobuildtags.ps1"
$script:TestFileDoHelper = Join-Path $PSScriptRoot "lib/filedo-cli.ps1"
if (Test-Path -LiteralPath $script:TestFileDoHelper) { . $script:TestFileDoHelper } # native-guard: loads the library itself

function Test-GatePath([string]$Path, [string]$Type = 'Any') {
    if (Get-Command Test-FileDoPath -ErrorAction SilentlyContinue) { return Test-FileDoPath -Path $Path -PathType $Type }
    return Test-Path -LiteralPath $Path -PathType $Type # native-guard: fallback when the library is absent
}

if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) {
    New-FileDoDirectory -Path "temp/logs"
} else {
    New-Item -ItemType Directory -Force -Path "temp/logs" | Out-Null
}

# Test the arch we actually ship: amd64, pure Go (matches build.ps1, build-ui.ps1
# and release.yml). A dev machine's Go may default to 386, whose ~2 GB address
# space cumulatively OOMs the full-corpus integration run (TestConvertTestDoc)
# even though each real single-file conversion is fine. amd64 sidesteps that and
# keeps the gate representative. CGO stays off (the app shells out to tesseract).
$env:GOOS = "windows"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    Write-Host "go not found on PATH"
    Exit-Verdict 'test' 2 'go toolchain absent'
}
$goVersion = (& go env GOVERSION).Trim()

# Three suites compare this repo with the shared contracts catalog when SZA_CONTRACTS_ROOT names it
# (the vendored glyph bytes, the WINDOWS-UI reference, the DIAGNOSTIC-REPORT redaction vectors) and skip
# without it - so a gate run on a machine that has the catalog proved nothing against it unless the
# variable was set by hand. Resolve the catalog the way scripts/contract-gate.ps1 does (the path AGENTS.md
# states) and say which way it went; an unreachable catalog keeps the skips, which the verdict counts.
$catalogNote = 'catalog probes skip'
if (-not $env:SZA_CONTRACTS_ROOT) {
    if ($env:SZA_CONTRACTS_CATALOG) { $env:SZA_CONTRACTS_ROOT = $env:SZA_CONTRACTS_CATALOG }
    else {
        foreach ($rulesFile in @('CLAUDE.md', 'AGENTS.md')) {
            if (Test-GatePath $rulesFile) {
                $rulesText = if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) { Read-FileDoText -Path $rulesFile } else {
                    Get-Content -LiteralPath $rulesFile -Raw -Encoding utf8 # native-guard: fallback when the library is absent
                }
                $m = [regex]::Match($rulesText, 'The shared contracts catalog is at `([^`]+)`')
                if ($m.Success) { $env:SZA_CONTRACTS_ROOT = $m.Groups[1].Value; break }
            }
        }
    }
}
if ($env:SZA_CONTRACTS_ROOT -and (Test-GatePath $env:SZA_CONTRACTS_ROOT 'Container')) {
    $catalogNote = 'catalog probes run'
} else {
    $env:SZA_CONTRACTS_ROOT = $null
}
Write-Subject 'test' "Go edition, windows/amd64, CGO off, GOFLAGS $env:GOFLAGS, $goVersion, $(Get-TreeLabel), $catalogNote; the extension edition is scripts/test-extension.ps1"

$logPath = Join-Path (Get-Location) "temp/logs/test.log"
$jsonPath = Join-Path (Get-Location) "temp/logs/test.json"
$log = [System.IO.StreamWriter]::new($logPath, $false) # native-guard: held open, written as go test streams
$raw = [System.IO.StreamWriter]::new($jsonPath, $false) # native-guard: held open, written as go test streams

$buffers = @{}        # "pkg test" -> the test's own output lines
$failedTests = [System.Collections.Generic.List[string]]::new()
$failedPkgs = [System.Collections.Generic.List[string]]::new()
$inputAbsent = [System.Collections.Generic.List[string]]::new()
$envSkips = [System.Collections.Generic.List[string]]::new()
$advisories = [System.Collections.Generic.List[string]]::new()
$passed = 0

function Out-Line([string]$text) {
    Write-Host $text
    $log.WriteLine($text)
}

# The reason a test gave for skipping: its own output minus the framework's RUN/SKIP lines.
function Get-SkipReason([string]$key) {
    $lines = @($buffers[$key] | ForEach-Object { $_.Trim() } |
            Where-Object { $_ -and $_ -notmatch '^(=== (RUN|PAUSE|CONT)|--- SKIP)' })
    if ($lines) { return ($lines -join ' ') -replace '^\S+\.go:\d+:\s*', '' }
    return '(no reason printed)'
}

# Two passes (D2HTML-0278). Converting the local corpus takes minutes and loads every core with text recognition, so
# it runs last and alone: a failed small check ends the run early, and no timing-sensitive check runs beside it.
$corpusTest = 'TestConvertTestDoc'
$hasCorpus = Test-GatePath 'tests' 'Container'
$passes = [System.Collections.Generic.List[string[]]]::new()
$passes.Add([string[]]@('./...', '-skip', "^$corpusTest`$"))
if ($hasCorpus -and -not $ReuseCorpus) { $passes.Add([string[]]@('./tests', '-run', "^$corpusTest`$")) }
$goExit = 0
$corpusSeen = $false
$corpusTestPassed = $false
$corpusHeld = $false
$corpusSeconds = 0.0

if ($hasCorpus -and $ReuseCorpus) {
    Out-Line "corpus: reused ($corpusTest inputs unchanged; verified in prior run)"
}

try {
    for ($i = 0; $i -lt $passes.Count; $i++) {
        if ($i -gt 0 -and ($goExit -ne 0 -or $failedTests.Count -gt 0 -or $failedPkgs.Count -gt 0)) {
            $corpusHeld = $true
            break
        }
        $passArgs = $passes[$i]
        $passSw = [System.Diagnostics.Stopwatch]::StartNew()
        # -timeout 30m: go test's default per-package limit is 10 minutes, a whole-comic run of the corpus
        # (DOC_HTML_TEST_COMIC_PAGES=0) is longer, and a run that reaches the limit dies with "panic: test timed
        # out" and hides every verdict of the package - so the limit names a real hang only.
        & go test -json @passArgs -count=1 -timeout 30m 2>&1 | ForEach-Object {
            $line = "$_"
            $raw.WriteLine($line)
            if (-not $line.StartsWith('{')) { Out-Line $line; return }
            $ev = $line | ConvertFrom-Json
            $key = "$($ev.Package) $($ev.Test)"
            if ($ev.Test -eq $corpusTest) { $corpusSeen = $true }
            switch ($ev.Action) {
                'output' {
                    if ($ev.Test) {
                        if (-not $buffers.ContainsKey($key)) { $buffers[$key] = [System.Collections.Generic.List[string]]::new() }
                        $buffers[$key].Add($ev.Output.TrimEnd())
                        if ($ev.Output -match '^\s*\S+\.go:\d+: advisory: (.*)$') { $advisories.Add("$($ev.Package) $($ev.Test): $($Matches[1].Trim())") }
                    } else {
                        $text = $ev.Output.TrimEnd()
                        if ($text -and $text -ne 'PASS' -and $text -notmatch '^testing: warning: no tests to run') { Out-Line $text }
                    }
                }
                'build-output' { Out-Line $ev.Output.TrimEnd() }
                'pass' {
                    if ($ev.Test) {
                        $passed++
                        if ($ev.Test -eq $corpusTest) { $corpusTestPassed = $true }
                    }
                }
                'skip' {
                    if ($ev.Test) {
                        $reason = Get-SkipReason $key
                        $entry = "$($ev.Package) $($ev.Test): $reason"
                        if ($reason -match '^input absent:') { $inputAbsent.Add($entry) } else { $envSkips.Add($entry) }
                    }
                }
                'fail' {
                    if ($ev.Test) {
                        $failedTests.Add("$($ev.Package) $($ev.Test)")
                        if ($buffers.ContainsKey($key)) { foreach ($l in $buffers[$key]) { Out-Line $l } }
                    } else {
                        $failedPkgs.Add($ev.Package)
                    }
                }
            }
        }
        if ($LASTEXITCODE -ne 0) { $goExit = $LASTEXITCODE }
        if ($i -eq 1) { $corpusSeconds = [math]::Round($passSw.Elapsed.TotalSeconds, 1) }
    }
} finally {
    $log.Dispose()
    $raw.Dispose()
}

# A renamed or removed corpus test would leave the second pass empty and green.
if ($hasCorpus -and -not $ReuseCorpus -and -not $corpusHeld -and -not $corpusSeen) {
    $inputAbsent.Add("$($corpusTest): input absent: tests/ holds no test of that name, so the corpus was not converted")
}

$corpusPassedNow = $hasCorpus -and ($ReuseCorpus -or ($corpusTestPassed -and $inputAbsent.Count -eq 0 -and -not $corpusHeld))
$stateObj = [ordered]@{
    hasCorpus     = $hasCorpus
    corpusReused  = [bool]($hasCorpus -and $ReuseCorpus)
    corpusRan     = [bool]($hasCorpus -and -not $ReuseCorpus -and $corpusSeen)
    corpusPassed  = [bool]$corpusPassedNow
    corpusSeconds = $corpusSeconds
    time          = (Get-Date).ToString('o')
}
$stateJson = $stateObj | ConvertTo-Json -Depth 3
if (Get-Command Write-FileDoText -ErrorAction SilentlyContinue) {
    Write-FileDoText -Path 'temp/logs/test-state.json' -Content ($stateJson + [Environment]::NewLine) -Replace
} else {
    Set-Content -LiteralPath 'temp/logs/test-state.json' -Value $stateJson -Encoding utf8 # native-guard: fallback when the library is absent
}

Write-Host ""
if ($envSkips.Count -gt 0) {
    Write-Host "skipped ($($envSkips.Count)) - an environment the run did not have, not a pass on that item:" -ForegroundColor Yellow
    foreach ($s in $envSkips) { Write-Host "  - $s" -ForegroundColor Yellow }
}

if ($goExit -ne 0 -or $failedTests.Count -gt 0 -or $failedPkgs.Count -gt 0) {
    # A package that failed with no failing test failed to build or panicked outside a test.
    $pkgOnly = @($failedPkgs | Where-Object { $p = $_; -not ($failedTests | Where-Object { $_.StartsWith("$p ") }) })
    Write-Host "failed:" -ForegroundColor Red
    foreach ($f in $failedTests) { Write-Host "  - $f" -ForegroundColor Red }
    foreach ($p in $pkgOnly) { Write-Host "  - $p (package)" -ForegroundColor Red }
    if ($corpusHeld) { Write-Host "the corpus was not converted: the first pass failed" -ForegroundColor Red }
    Write-Host "See temp/logs/test.log"
    Exit-Verdict 'test' 1 "$([Math]::Max(1, $failedTests.Count + $pkgOnly.Count))"
}

# Named before the input-absent verdict too: exit 2 outranks 3, and a stale locale found on a
# machine without test_doc/ must not vanish just because the corpus run could not happen.
if ($advisories.Count -gt 0) {
    Write-Host "advisories ($($advisories.Count)) - found, not charged to this change:" -ForegroundColor Yellow
    foreach ($a in $advisories) { Write-Host "  - $a" -ForegroundColor Yellow }
}

if ($inputAbsent.Count -gt 0) {
    Write-Host "declared input absent - these tests inspected nothing:" -ForegroundColor Magenta
    foreach ($s in $inputAbsent) { Write-Host "  - $s" -ForegroundColor Magenta }
    Exit-Verdict 'test' 2 "$($inputAbsent.Count)"
}

# go test exits 0 over a module with no test file, and over a run whose tests all skipped. Nothing
# was executed, so nothing was inspected: CHECK-VERDICT 2.13 - a zero-test input is never a pass.
if ($passed -eq 0) {
    Write-Host "go test ran no test - see temp/logs/test.log"
    Exit-Verdict 'test' 2 'no test ran'
}

if ($advisories.Count -gt 0) {
    Exit-Verdict 'test' 3 "run=$passed skipped=$($envSkips.Count) advisories=$($advisories.Count)"
}

Exit-Verdict 'test' 0 "run=$passed skipped=$($envSkips.Count)"
