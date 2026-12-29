<#
.SYNOPSIS
  "Сборка" (local build) - the free, local-only flow. NOTHING here touches GitHub.

.DESCRIPTION
  One entry point for the build concept defined in dev/RELEASE.md:
    1. build.ps1   - doc-html-translate.exe (CLI, icon + version embedded)
    2. build-ui.ps1 - doc-html-ui.exe (GUI launcher)
    3. check.ps1   - the gate: the fast tier (check.ps1 -Fast, every child 5 s or less) by default,
                     the full gate (the Go and extension suites included) with -Release
    4. commit      - if the gate passed and there are changes, commit on the
                     current branch and append to local dev/COMMIT_LOG.md (untracked)

  The builds run before the gate on purpose: they rewrite tracked files (the generated icons; the
  two build/*.exe are ignored - the release asset is the only published binary), so building after
  the gate would leave HEAD on a tree the gate never read
  and scripts/release.ps1 could never go green. The gate's tree is then the commit's tree;
  dev/COMMIT_LOG.md is gitignored and stays local-only on disk.

  No tags, no push, no CI, no store publish - so a "test build" never costs a
  paid GitHub Actions run. The paid/published path is "релиз": scripts/release.ps1.

.PARAMETER Message
  Commit message. Required unless -NoCommit is passed.

.PARAMETER NoCommit
  Run the gate + both builds but stop before committing (build-only smoke test).

.PARAMETER Release
  Run the full gate instead of the fast tier. Only a full-gate run writes temp/logs/gate-evidence.json,
  which scripts/release.ps1 takes as the input of the tag step, so the final release commit goes through
  -Release once (after versions, release notes, store texts and help screenshots are ready). Between
  releases the full suites do not run (canon TESTING_AND_QA section 2).

.PARAMETER Rerun
  With -Release, run scripts/check.ps1 -Rerun instead of a fresh full gate (D2HTML-0279): repeats only
  the children that failed or whose inputs changed since the last full run, and combines the result with
  provably unchanged passing children. Refused without -Release.

.EXAMPLE
  ./scripts/build-local.ps1 -Message "fix: navbar position on index"

.EXAMPLE
  ./scripts/build-local.ps1 -NoCommit

.EXAMPLE
  ./scripts/build-local.ps1 -Release -Message "docs: release 26.1101.1200"

.EXAMPLE
  ./scripts/build-local.ps1 -Release -Rerun -Message "docs: release 26.1101.1200"
#>
param(
    [string]$Message,
    [switch]$NoCommit,
    [switch]$Release,
    [switch]$Rerun
)

$ErrorActionPreference = "Stop"

if ($Rerun -and -not $Release) {
    throw "-Rerun applies only to the release gate; pass -Release -Rerun."
}

if (-not $NoCommit -and [string]::IsNullOrWhiteSpace($Message)) {
    throw "Provide -Message ""...""  (or pass -NoCommit for a build-only smoke test)."
}

# ── Step 1-2: build both binaries ────────────────────────────
# The build scripts run in this process and set GOOS/GOARCH for their cross-build; put them back
# before the gate, whose children inherit this environment.
$goEnv = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH }
try {
    Write-Host "== [1/4] build CLI (doc-html-translate.exe) ==" -ForegroundColor Cyan
    ./scripts/build.ps1

    Write-Host "== [2/4] build UI (doc-html-ui.exe) ==" -ForegroundColor Cyan
    ./scripts/build-ui.ps1
} finally {
    foreach ($k in $goEnv.Keys) {
        if ($goEnv[$k]) { Set-Item -Path "Env:$k" -Value $goEnv[$k] } else { Remove-Item "Env:$k" -ErrorAction SilentlyContinue }
    }
}

# ── Step 3: quality gate, over the tree the commit will hold ─
if ($Release -and $Rerun) {
    Write-Host "== [3/4] check (release gate -Rerun, failed + changed inputs only) ==" -ForegroundColor Cyan
    ./scripts/check.ps1 -Rerun
} elseif ($Release) {
    Write-Host "== [3/4] check (the full gate, -Release) ==" -ForegroundColor Cyan
    ./scripts/check.ps1
} else {
    Write-Host "== [3/4] check (the fast tier; the full gate runs with -Release) ==" -ForegroundColor Cyan
    ./scripts/check.ps1 -Fast
}
# check.ps1 speaks CHECK-VERDICT: 0 pass, 3 pass with advisories (parity drift, named above),
# 1 fail, 2 could not verify. Only the first two may be committed on: "could not verify" is not a
# pass, however green the rest of the output looks.
$gate = $LASTEXITCODE
if ($gate -notin 0, 3) {
    Write-Host "build-local: stopped - the gate did not pass (exit $gate). Both binaries were rebuilt; nothing was committed." -ForegroundColor Red
    exit $gate
}

if ($NoCommit) {
    Write-Host "== done (NoCommit): both binaries built, gate passed, nothing committed ==" -ForegroundColor Green
    exit 0
}

# ── Step 4: commit on the current branch ─────────────────────
Write-Host "== [4/4] commit ==" -ForegroundColor Cyan

$branch = (git branch --show-current).Trim()
if (-not $branch) {
    throw "Detached HEAD (no current branch). Checkout a branch before committing."
}

& git add -A

$staged = git diff --cached --name-only
if (-not $staged) {
    Write-Host "Gate passed and both binaries built, but no changes to commit." -ForegroundColor Yellow
    exit 0
}

& git commit -m $Message
if ($LASTEXITCODE -ne 0) { throw "git commit failed" }

$hash = (git rev-parse --short HEAD).Trim()
$timestamp = Get-Date -Format "yyyy-MM-dd HH:mm:ss"
$files = git diff-tree --no-commit-id --name-only -r HEAD

$logFile = "dev/COMMIT_LOG.md"
. (Join-Path $PSScriptRoot "lib/filedo-cli.ps1")
if (-not (Test-FileDoPath -Path $logFile)) {
    $header = "# COMMIT LOG`n`n| Timestamp | Branch | Commit | Message |`n|---|---|---|---|"
    Write-FileDoText -Path $logFile -Content ($header + [Environment]::NewLine) -Replace
}

$entry = @("| $timestamp | $branch | $hash | $Message |", "", "Changed files:") + @($files | ForEach-Object { "- $_" }) + ""
Write-FileDoText -Path $logFile -Content (($entry -join [Environment]::NewLine) + [Environment]::NewLine) -Append

Write-Host "Committed $hash on '$branch' and updated local dev/COMMIT_LOG.md" -ForegroundColor Green
Write-Host "This was a local build - nothing was pushed. For a published release run scripts/release.ps1." -ForegroundColor DarkGray
