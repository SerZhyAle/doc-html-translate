<#
.SYNOPSIS
  Stub-proven refusals of scripts/store/submit-submission.ps1 (WINDOWS-STORE rung 5, stub half).

.DESCRIPTION
  WINDOWS-STORE section D, conformance rung 5: for each of rules 23 (a) to (d) and 25 "a negative
  run against a stub of the Store ends non-zero and writes nothing" - the stub half is owed by
  whoever builds a channel, and this test is that half for ticket E0156. Every case runs the real
  step against stubs of the msstore CLI, the canon preflight and the package build, and asserts
  three things: the exit code, the refusal or completion line, and the stub's call log - a write
  verb that must not have run (the commit, the metadata update, a delete) must not be in it.

  What it proves:

    - a malformed tag and an identity file with no StoreId refuse before anything is invoked;
    - a preflight refusal (rule 23 (b) through its refusal slug) refuses the run and invokes
      nothing at all;
    - an unavailable channel (rule 21) falls back to the manual path: package and listing folder
      built, instructions printed, exit 2, nothing written to the Store;
    - a pending submission the channel's own record does not hold is refused with the
      owner-clears-it line and never deleted or replaced (rule 23 (a), (f)), while a draft the
      channel's own record holds is resumed;
    - a missing deck, and an over-cap @@ReleaseNotes, refuse before any Store call (rules
      9, 12, 16);
    - a Store refusal of the upload or of the metadata update stops the run with sanitized CLI
      diagnostics (rule 23 (d)), while a pre-write channel/CLI failure on publish falls back to
      the manual path (exit 2, rule 21);
    - a draft that reads back without the uploaded package version, a listing language or
      BaseListing that is missing, or notes that differ from the decks refuse the run
      (criterion (c)) - and a read-back that disagrees keeps -Commit from committing;
    - the happy prepare sends the whole draft JSON over UTF-8 stdin (>65,000 chars tested,
      bypassing the 32,767-char CLI limit) with only the thirteen BaseListing.ReleaseNotes fields
      replaced (rule 24: the stub's draft carries a description per language, and it must survive
      unchanged in the payload), leaves the draft without committing (rule 22 without -Commit),
      and writes the rule-26 record and the dev/releases/history.jsonl + RELEASES.md event;
    - -Commit commits behind the proof, records the status, and writes the submitted ledger event,
      and a commit refusal surfaces sanitized CLI diagnostics.

  The stubs emulate the measured output defect of msstore 0.3.9.7: every payload is wrapped at 70
  columns and every unicode escape carries a raw line break inside it, exactly the "н\u 043E"
  shape the contract records, so a case only passes through the contract's raw-CR/LF repair
  ("Reading the CLI's output" of WINDOWS-STORE 0.4).

  Isolation: the step's -MsixOut and -VerdictsDir parameters point every case at this scratch
  folder, so no stub write ever touches publishing/msix/out or dev/release-verdicts; the release-ledger files
  a case still appends to (dev/releases/history.jsonl and RELEASES.md, through scripts/release-ledger.ps1)
  are snapshotted and restored around every case, and the decks it reads are the committed real decks
  (read-only) or scratch copies under -ListingDir.

  Exit codes: 0 every case passed; 1 a case failed. The last line is "cases=<N> failed=<M>".

.PARAMETER Work
  Scratch folder. Default: a new folder under the system temp folder, removed at the end. A caller
  that passes one owns its removal.

.EXAMPLE
  pwsh -NoProfile -File scripts\store\test-store-submission.ps1
#>
param([string]$Work)

$ErrorActionPreference = 'Stop'
$Repo = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$Step = Join-Path $PSScriptRoot 'submit-submission.ps1'
. (Join-Path $Repo 'scripts/lib/filedo-cli.ps1')

$ownsWork = -not $Work
if ($ownsWork) { $Work = Join-Path ([System.IO.Path]::GetTempPath()) ('store-submission-test-' + [guid]::NewGuid().ToString('N').Substring(0, 8)) }
$testOut      = Join-Path $Work 'out'
$testVerdicts = Join-Path $Work 'verdicts'
New-FileDoDirectory -Path @($Work, $testOut, $testVerdicts)
$expectedMsix = Join-Path $testOut 'SZA.Doc-HTML-Translate_26.1117.1450.0_x64.msix'
$import       = Join-Path $testOut 'store-import'

# The release-ledger files a case appends to (via the real scripts/release-ledger.ps1).
$realHistory      = Join-Path $Repo 'dev/releases/history.jsonl'
$realReleasesMd   = Join-Path $Repo 'dev/releases/RELEASES.md'
$historyBackup    = Join-Path $Work 'history.jsonl.bak'
$releasesMdBackup = Join-Path $Work 'RELEASES.md.bak'
if (Test-Path -LiteralPath $realHistory)    { Copy-FileDoItem -Source $realHistory -Destination $historyBackup -Replace -Permanent } # native-guard: test oracle and stub fixture
if (Test-Path -LiteralPath $realReleasesMd) { Copy-FileDoItem -Source $realReleasesMd -Destination $releasesMdBackup -Replace -Permanent } # native-guard: test oracle and stub fixture

$msstoreLog   = Join-Path $Work 'msstore-log.txt'
$msixLog      = Join-Path $Work 'msix-log.txt'
$metaFile     = Join-Path $Work 'metadata-sent.json'
$draftFlag    = Join-Path $Work 'draft-created.flag'
$commitFlag   = Join-Path $Work 'committed.flag'
$cfgFile      = Join-Path $Work 'stub-config.json'
$pfStub       = Join-Path $Work 'stub-preflight.ps1'
$cliStub      = Join-Path $Work 'stub-msstore.ps1'
$buildStub    = Join-Path $Work 'stub-msixbuild.ps1'
$decksDir     = Join-Path $Work 'decks'

# -- the preflight stub: exit 0 / 1 (rule 23 refusal slugs) / 2 (rule 21 manual) --
@'
param([Parameter(ValueFromRemainingArguments = $true)][string[]]$Rest)
$mode = $env:SZA_SUB_TEST_PF
switch ($mode) {
    'pass' { break }
    'version' {
        Write-Output 'refused: version-not-greater'
        Write-Output '{"checkedAt":"2026-11-17T00:00:00.0000000Z","mode":"refused","refusal":"version-not-greater","detail":"package version 26.1117.1450.0 is not greater than the live one"}'
        exit 1
    }
    'pending-foreign' {
        Write-Output 'refused: pending-submission'
        Write-Output '{"checkedAt":"2026-11-17T00:00:00.0000000Z","mode":"refused","refusal":"pending-submission","submissionId":"111111111111","detail":"status PendingCommit"}'
        exit 1
    }
    'pending-own' {
        Write-Output 'refused: pending-submission'
        Write-Output '{"checkedAt":"2026-11-17T00:00:00.0000000Z","mode":"refused","refusal":"pending-submission","submissionId":"222222222222","detail":"status PendingCommit"}'
        exit 1
    }
    'manual' {
        Write-Output 'the Store channel is unavailable (the credential is missing or expired); the Store step is manual and the release goes on'
        exit 2
    }
    default { Write-Output "stub-preflight: unknown mode '$mode'"; exit 9 }
}
Write-Output 'preflight-stub: PASS - last published submission, no pending one, price Free, candidate above every live version'
Write-Output '{"checkedAt":"2026-11-17T00:00:00.0000000Z","mode":"ready","submissionId":"123456789012","status":"Published","pricing":"Free"}'
exit 0
'@ | Set-Content -LiteralPath $pfStub -Encoding utf8 # native-guard: test oracle and stub fixture

# -- the msstore stub: a call log, per-mode refusals, and the wrapped output defect --
@'
[CmdletBinding(PositionalBinding = $false)]
param(
    [Parameter(ValueFromPipeline = $true)][object]$StdinLine,
    [Parameter(ValueFromRemainingArguments = $true)][string[]]$Rest
)
begin { $stdinBuf = New-Object System.Collections.ArrayList }
process { if ($null -ne $StdinLine) { [void]$stdinBuf.Add("$StdinLine") } }
end {
$stdinPayload = ($stdinBuf -join "`n").Trim()
# Emulates msstore 0.3.9.7's output defect: print a status line ahead of the payload, wrap the
# payload at 70 columns and break every unicode escape with a raw line break, so only the
# contract's de-wrap repair can parse it.
function Emit-Payload([string]$Json) {
    Write-Output 'Found Pending Submission'
    $broken = $Json -replace '\\u([0-9a-fA-F]{4})', ('\u' + "`n" + '$1')
    $out = New-Object System.Text.StringBuilder
    for ($i = 0; $i -lt $broken.Length; $i += 70) {
        [void]$out.Append($broken.Substring($i, [Math]::Min(70, $broken.Length - $i)))
        [void]$out.Append("`n")
    }
    Write-Output $out.ToString()
}
$log = $env:SZA_SUB_TEST_MSSTORE_LOG
$cfg = Get-Content -LiteralPath $env:SZA_SUB_TEST_MSSTORE_CFG -Raw | ConvertFrom-Json
$mode = [string]$cfg.mode
if ($Rest.Count -ge 2 -and $Rest[1] -eq 'updateMetadata') {
    $argvStr = $Rest -join ' '
    if ($Rest.Count -ne 4 -or ($Rest | Where-Object { $_.TrimStart().StartsWith('{') }) -or $argvStr.Length -gt 200) {
        Write-Output 'error: JSON must travel on stdin, not argv'
        exit 9
    }
    if (-not $stdinPayload) {
        Write-Output 'error: empty stdin payload'
        exit 9
    }
    [System.IO.File]::WriteAllText($env:SZA_SUB_TEST_MSSTORE_META, $stdinPayload)
    Add-Content -LiteralPath $log -Value ("submission updateMetadata argvlen=$($argvStr.Length) stdinlen=$($stdinPayload.Length)")
    if ($mode -eq 'fail-update') { Write-Output 'error: the submission metadata was refused (mock 422)'; exit 4 }
    Write-Output 'Submission metadata updated.'
    exit 0
}
if ($Rest[0] -eq 'publish') {
    for ($k = 0; $k -lt $Rest.Count; $k++) {
        if ($Rest[$k] -eq '-i' -and ($k + 1) -lt $Rest.Count -and -not (Test-Path -LiteralPath $Rest[$k + 1] -PathType Container)) {
            Write-Output 'Input directory does not exist.'
            exit 1
        }
    }
    if ($Rest.Count -lt 2 -or $Rest[1] -notmatch '\.msix$' -or -not (Test-Path -LiteralPath $Rest[1] -PathType Leaf)) {
        Write-Output 'We could not find a project publisher for the project.'
        exit 1
    }
    $tail = @($Rest | Select-Object -Skip 2 | Where-Object { $_ -ne '-nc' }) -join ' '
    Add-Content -LiteralPath $log -Value ("publish -nc $($Rest[1]) $tail".Trim())
    if ($mode -eq 'fail-publish-cli') {
        Write-Output 'Authentication failed: 401 Unauthorized'
        exit 1
    }
    if ($mode -eq 'fail-publish') {
        Write-Output 'error: the upload was refused (mock 409)'
        Write-Output 'upload url: https://store.blob.core.windows.net/pkg?sig=SECRETTOKEN'
        exit 3
    }
    [System.IO.File]::WriteAllText($env:SZA_SUB_TEST_DRAFT_FLAG, 'created')
    Write-Output 'Publishing without commit... Submission created and kept in draft.'
    exit 0
}
$verb = if ($Rest[0] -eq 'submission') { "submission $($Rest[1])" } else { "$($Rest[0])" }
Add-Content -LiteralPath $log -Value ("$verb " + (@($Rest | Select-Object -Skip 2) -join ' '))
switch ($verb) {
    'submission get' {
        $metaPath = $env:SZA_SUB_TEST_MSSTORE_META
        $isDraftCreated = Test-Path -LiteralPath $env:SZA_SUB_TEST_DRAFT_FLAG
        $isCommitted = Test-Path -LiteralPath $env:SZA_SUB_TEST_COMMIT_FLAG
        if ($isCommitted) {
            $stName = if ($cfg.statusText) { [string]$cfg.statusText } else { 'CommitStarted' }
            Emit-Payload ((@{ Id = $cfg.submissionId; Status = $stName; Pricing = @{ PriceId = 'Free' } }) | ConvertTo-Json -Depth 10 -Compress)
            exit 0
        }
        if (Test-Path -LiteralPath $metaPath) {
            $draft = [System.IO.File]::ReadAllText($metaPath) | ConvertFrom-Json
            if ($mode -eq 'readbackbad') { $draft.Listings.de.BaseListing.ReleaseNotes = 'mutated ' + $draft.Listings.de.BaseListing.ReleaseNotes }
            Emit-Payload ($draft | ConvertTo-Json -Depth 100 -Compress)
            exit 0
        }
        $initState = if ($cfg.initialState) { [string]$cfg.initialState } else { 'published' }
        if ($initState -eq 'published' -and -not $isDraftCreated) {
            Write-Output 'Could not find a pending submission. Found the last published submission.'
            $live = @{
                Id = '999999999999'
                Status = 'Published'
                Pricing = @{ PriceId = 'Free' }
                ApplicationPackages = @(@{ Version = '26.1001.0000.0'; MandatoryUpdate = $false })
                Listings = @{}
            }
            Emit-Payload ($live | ConvertTo-Json -Depth 20 -Compress)
            exit 0
        }
        $langs = @('en-us','ru','uk','de','it','es','fr','pt-br','ar','hi','bn','ur','zh-hans') | Where-Object { $_ -ne $cfg.dropLanguage }
        $pad = if ([int]$cfg.padLen -gt 0) { ' ' + ('x' * [int]$cfg.padLen) } else { '' }
        $listings = @{}
        foreach ($l in $langs) {
            if ($l -eq $cfg.dropBaseListing) {
                $listings[$l] = @{ PlatformOverrides = @{} }
            } else {
                $listings[$l] = @{
                    BaseListing = @{ Description = "keep me $l$pad"; ReleaseNotes = "старые notes $l line one`r`nline two" }
                    PlatformOverrides = @{}
                }
            }
        }
        $fileStatus = if ($cfg.fileStatus) { [string]$cfg.fileStatus } else { 'Uploaded' }
        $pkgFileName = if ($cfg.packageFileName) { [string]$cfg.packageFileName } else { 'SZA.Doc-HTML-Translate_26.1117.1450.0_x64.msix' }
        $draft = @{ Id = $cfg.submissionId; Status = 'PendingCommit'; Pricing = @{ PriceId = 'Free' }
            ApplicationPackages = @(@{ FileName = $pkgFileName; FileStatus = $fileStatus; Version = $cfg.draftVersion })
            Listings = $listings }
        Emit-Payload ($draft | ConvertTo-Json -Depth 100 -Compress)
        exit 0
    }
    'submission publish' {
        if ($mode -eq 'fail-commit') { Write-Output 'error: the commit was refused (mock 409: the current state of the app forbids it)'; exit 5 }
        [System.IO.File]::WriteAllText($env:SZA_SUB_TEST_COMMIT_FLAG, 'committed')
        Write-Output 'Committing the submission for certification...'
        exit 0
    }
    'submission poll' { Write-Output 'Polling... PUBLISHED'; exit 0 }
    'submission status' { Write-Output ([string]$cfg.statusText); exit 0 }
    default { Add-Content -LiteralPath $log -Value "UNEXPECTED-VERB $verb"; Write-Output "stub: unexpected call $verb"; exit 40 }
}
exit 0
}
'@ | Set-Content -LiteralPath $cliStub -Encoding utf8 # native-guard: test oracle and stub fixture

# -- the package build stub: writes a minimal unsigned .msix ZIP into the sandboxed msix folder --
@'
param([Parameter(ValueFromRemainingArguments = $true)][string[]]$Rest)
Add-Content -LiteralPath $env:SZA_SUB_TEST_MSIX_LOG -Value ($Rest -join ' ')
if ($env:SZA_SUB_TEST_MSIX -eq 'fail') { Write-Output 'build refused: HEAD is not the tag commit or the tree is dirty'; exit 5 }
Add-Type -AssemblyName System.IO.Compression.FileSystem
if (Test-Path -LiteralPath $env:SZA_SUB_TEST_MSIX_OUT) { Remove-Item -LiteralPath $env:SZA_SUB_TEST_MSIX_OUT -Force }
$zip = [System.IO.Compression.ZipFile]::Open($env:SZA_SUB_TEST_MSIX_OUT, 'Create')
try {
    $entry = $zip.CreateEntry('AppxManifest.xml')
    $sw = [System.IO.StreamWriter]::new($entry.Open(), [System.Text.UTF8Encoding]::new($false))
    try {
        $sw.Write('<Package xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10"><Identity Name="SZA.Doc-HTML-Translate" Publisher="CN=F98ACEDB-1E22-4C39-AF63-F9FCFE807DCD" Version="26.1117.1450.0" /></Package>')
    } finally { $sw.Dispose() }
} finally { $zip.Dispose() }
Write-Output 'stub package build OK'
exit 0
'@ | Set-Content -LiteralPath $buildStub -Encoding utf8 # native-guard: test oracle and stub fixture

$oldTicketSource = $env:SZA_TICKET_SOURCE
Remove-Item Env:SZA_TICKET_SOURCE -ErrorAction SilentlyContinue
$env:SZA_SUB_TEST_PF = 'pass'
$env:SZA_SUB_TEST_MSSTORE_LOG = $msstoreLog
$env:SZA_SUB_TEST_MSSTORE_CFG = $cfgFile
$env:SZA_SUB_TEST_MSSTORE_META = $metaFile
$env:SZA_SUB_TEST_DRAFT_FLAG = $draftFlag
$env:SZA_SUB_TEST_COMMIT_FLAG = $commitFlag
$env:SZA_SUB_TEST_MSIX_LOG = $msixLog
$env:SZA_SUB_TEST_MSIX = 'ok'
$env:SZA_SUB_TEST_MSIX_OUT = $expectedMsix

function Restore-LedgerSnapshot {
    if (Test-Path -LiteralPath $historyBackup)    { Copy-FileDoItem -Source $historyBackup -Destination $realHistory -Replace -Permanent } # native-guard: test oracle and stub fixture
    if (Test-Path -LiteralPath $releasesMdBackup) { Copy-FileDoItem -Source $releasesMdBackup -Destination $realReleasesMd -Replace -Permanent } # native-guard: test oracle and stub fixture
}
function Reset-Case {
    Remove-FileDoItem -Path @($msstoreLog, $msixLog, $metaFile, $draftFlag, $commitFlag, $cfgFile, $testOut, $testVerdicts) -Permanent -IgnoreErrors
    New-FileDoDirectory -Path @($testOut, $testVerdicts)
    Restore-LedgerSnapshot
}
function Set-StubConfig(
    [string]$Mode,
    [string]$SubmissionId = '333333333333',
    [string]$DraftVersion = '26.1117.1450.0',
    [string]$DropLanguage = '',
    [string]$StatusText = 'CommitStarted',
    [int]$PadLen = 0,
    [string]$DropBaseListing = '',
    [string]$InitialState = 'published',
    [string]$FileStatus = 'Uploaded',
    [string]$PackageFileName = 'SZA.Doc-HTML-Translate_26.1117.1450.0_x64.msix'
) {
    @{
        mode = $Mode; submissionId = $SubmissionId; draftVersion = $DraftVersion
        dropLanguage = $DropLanguage; statusText = $StatusText; padLen = $PadLen
        dropBaseListing = $DropBaseListing; initialState = $InitialState
        fileStatus = $FileStatus; packageFileName = $PackageFileName
    } | ConvertTo-Json -Compress | Set-Content -LiteralPath $cfgFile -Encoding utf8 # native-guard: test oracle and stub fixture
}
function Invoke-Step([hashtable]$Params) {
    # *>&1: the step reports through Write-Host, and the cases assert on the printed lines.
    # -MsixOut and -VerdictsDir are always the sandbox: no case may write to publishing/msix/out or
    # dev/release-verdicts.
    $Params['MsixOut'] = $testOut
    $Params['VerdictsDir'] = $testVerdicts
    $out = @(& $Step @Params *>&1 | ForEach-Object { "$_" })
    return @{ Text = ($out -join "`n"); Code = $LASTEXITCODE }
}
function LogLines {
    if (Test-Path -LiteralPath $msstoreLog) { return @(Get-Content -LiteralPath $msstoreLog | Where-Object { $_.Trim() }) } # native-guard: test oracle and stub fixture
    return @()
}
function VerdictText {
    if (Test-Path -LiteralPath $testVerdicts) { # native-guard: test oracle and stub fixture
        $rows = @(Get-FileDoFiles -Path $testVerdicts -Name '*.store-submission.jsonl' -Depth 1 | ForEach-Object { Get-Content -LiteralPath $_.FullName }) # native-guard: test oracle and stub fixture
        return ($rows -join "`n")
    }
    return ''
}
function LedgerHistoryText {
    if (Test-Path -LiteralPath $realHistory) { return (Get-Content -LiteralPath $realHistory -Raw) } # native-guard: test oracle and stub fixture
    return ''
}
function Read-DeckReleaseNotes([string]$Path) {
    $name = $null; $buf = New-Object System.Collections.ArrayList
    foreach ($line in [System.IO.File]::ReadAllLines($Path)) { # native-guard: test oracle and stub fixture
        if ($line -match '^@@(\w+)\s*$') {
            if ($name -eq 'ReleaseNotes') { return ($buf -join "`n").Trim() }
            $name = $Matches[1]; $buf.Clear()
        } elseif ($name -and $line -notmatch '^#') { [void]$buf.Add($line) }
    }
    if ($name -eq 'ReleaseNotes') { return ($buf -join "`n").Trim() }
    return $null
}

$script:total = 0
$script:failed = 0
$script:caseFailed = $false
function Check($Cond, [string]$Why) {
    if ([bool]$Cond) { return }
    $script:caseFailed = $true
    Write-Host "    FAIL: $Why" -ForegroundColor Red
}
function Start-Case([string]$Name) {
    Reset-Case
    $script:total++
    $script:caseFailed = $false
    Write-Host "  case $($script:total): $Name" -ForegroundColor Cyan
}
function End-Case {
    if ($script:caseFailed) { $script:failed++; Write-Host "    -> case $($script:total) FAILED" -ForegroundColor Red }
    Restore-LedgerSnapshot
}

$localeMap = @{ en = 'en-us'; ru = 'ru'; uk = 'uk'; de = 'de'; it = 'it'; es = 'es'; fr = 'fr'; pt = 'pt-br'; ar = 'ar'; hi = 'hi'; bn = 'bn'; ur = 'ur'; zh = 'zh-hans' }

Write-Host 'store-submission stub test (WINDOWS-STORE rung 5, stub half; ticket E0156)' -ForegroundColor Cyan

# -- 1: a malformed tag refuses before anything is invoked --
Start-Case 'malformed tag refuses with nothing invoked'
$r = Invoke-Step @{ Tag = 'vbad'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; IdentityFile = (Join-Path $Repo 'publishing/msix/identity.json') }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code)"
Check ($r.Text -match 'is not a v<yy\.MMdd\.HHmm> app tag') 'the refusal names the tag shape'
Check (@(LogLines).Count -eq 0) 'no msstore call at all'
Check (-not (Test-Path -LiteralPath $msixLog)) 'no package build ran' # native-guard: test oracle and stub fixture
End-Case

# -- 2: an identity file with no StoreId refuses before anything is invoked (rule 19) --
Start-Case 'identity file with no StoreId refuses (rule 19)'
'{}' | Set-Content -LiteralPath (Join-Path $Work 'identity-noid.json') -Encoding utf8 # native-guard: test oracle and stub fixture
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; IdentityFile = (Join-Path $Work 'identity-noid.json') }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code)"
Check ($r.Text -match 'no usable StoreId') 'the refusal names the identity file'
Check (@(LogLines).Count -eq 0) 'no msstore call at all'
Check (-not (Test-Path -LiteralPath $msixLog)) 'no package build ran' # native-guard: test oracle and stub fixture
End-Case

# -- 3: a preflight refusal refuses the run and invokes nothing (rule 23 (b) via the slug) --
Start-Case 'preflight refusal (version not greater) invokes nothing'
$env:SZA_SUB_TEST_PF = 'version'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub }
$env:SZA_SUB_TEST_PF = 'pass'
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code)"
Check ($r.Text -match 'the preflight refused this run: version-not-greater') 'the refusal names the preflight refusal'
Check (@(LogLines).Count -eq 0) 'no msstore call at all'
Check (-not (Test-Path -LiteralPath $msixLog)) 'no package build ran' # native-guard: test oracle and stub fixture
End-Case

# -- 4: an unavailable channel falls back to the manual path (rule 21) --
Start-Case 'unavailable channel falls back to the manual path (rule 21)'
$env:SZA_SUB_TEST_PF = 'manual'
Set-StubConfig 'ok'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
$env:SZA_SUB_TEST_PF = 'pass'
Check ($r.Code -eq 2) "exit 2 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'the Store step is manual; the release goes on') 'the manual line printed'
Check ($r.Text -match 'upload .* in Partner Center') 'the manual instructions printed'
Check (@(LogLines).Count -eq 0) 'nothing was written to the Store'
Check (Test-Path -LiteralPath $msixLog) 'the package was built for the manual upload' # native-guard: test oracle and stub fixture
Check (Test-Path -LiteralPath (Join-Path $import 'listingData.csv')) 'the listing import folder was built with refreshed notes' # native-guard: test oracle and stub fixture
Check ((VerdictText) -match '"mode":"manual"') 'the verdict row records the manual fallback'
End-Case

# -- 5: a foreign pending submission refuses and is never replaced (rule 23 (a), (f)) --
Start-Case 'foreign pending submission refuses, never deleted (rule 23 (a), (f))'
$env:SZA_SUB_TEST_PF = 'pending-foreign'
Set-StubConfig 'ok' -SubmissionId '111111111111' -InitialState 'pending'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
$env:SZA_SUB_TEST_PF = 'pass'
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code)"
Check ($r.Text -match 'the owner clears it in the console') 'the refusal names the owner console action'
Check ((VerdictText) -match '"refusal":"pending-submission"') 'the verdict row records the refusal'
$lines = LogLines
Check (@($lines | Where-Object { $_ -match 'publish|delete|updateMetadata' }).Count -eq 0) 'no write verb was invoked'
Check (@($lines | Where-Object { $_ -match '^submission get' }).Count -ge 1) 'the pending state was read'
Check (-not (Test-Path -LiteralPath $msixLog)) 'no package build ran behind the refusal' # native-guard: test oracle and stub fixture
End-Case

# -- 6: a draft the channel's own record holds is resumed without re-uploading --
Start-Case "resumes the channel's own pending draft (rule 23 (a))"
$env:SZA_SUB_TEST_PF = 'pending-own'
Set-StubConfig 'ok' -SubmissionId '222222222222' -InitialState 'pending'
'{"time":"2026-11-17T00:00:00.0000000Z","storeId":"9PMHSWQPR6V1","packageVersion":"26.1117.1450.0","submissionId":"222222222222","mode":"prepared","listingPath":"json-metadata"}' |
    Add-Content -LiteralPath (Join-Path $testVerdicts '26.1117.1450.store-submission.jsonl') -Encoding utf8 # native-guard: test oracle and stub fixture
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
$env:SZA_SUB_TEST_PF = 'pass'
Check ($r.Code -eq 0) "exit 0 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match "resuming this channel's own draft 222222222222") 'the resume line printed'
Check ($r.Text -match 'DRAFT prepared') 'the run prepared the draft'
Check (@(LogLines | Where-Object { $_ -match '^publish -nc' }).Count -eq 0) 'resumed draft was not re-uploaded'
Check ((LogLines) -match 'submission updateMetadata') 'the metadata was refreshed on the resumed draft'
End-Case

# -- 7: a missing deck and an over-cap ReleaseNotes refuse before any Store call (rules 9, 12, 16) --
Start-Case 'missing deck and over-cap ReleaseNotes refuse before any write'
New-FileDoDirectory -Path $decksDir
foreach ($code in @('en','ru','uk','it','es','fr','pt','ar','hi','ur','zh')) {
    [System.IO.File]::WriteAllText((Join-Path $decksDir "$code.txt"), "# deck`n`n@@Title`ntranslate`n`n@@ReleaseNotes`nRelease notes for $code - short`n") # native-guard: test oracle and stub fixture
}
[System.IO.File]::WriteAllText((Join-Path $decksDir 'de.txt'), "# deck`n`n@@Title`ntranslate-de`n`n@@ReleaseNotes`n$([string]::new('d', 1600))`n") # native-guard: test oracle and stub fixture
# bn.txt deliberately absent
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub; ListingDir = $decksDir }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code)"
Check ($r.Text -match 'no copy deck at .*bn\.txt') 'the refusal names the missing deck'
Check ($r.Text -match 'over its 1500-character cap') 'the refusal names the cap'
Check (@(LogLines).Count -eq 0) 'no msstore call at all'
Check (Test-Path -LiteralPath $msixLog) 'the package build had already run' # native-guard: test oracle and stub fixture
Check ((VerdictText) -match '"refusal":"listing-notes"') 'the verdict row records the refusal'
End-Case

# -- 8: a Store refusal of the upload stops the run and prints sanitized diagnostics (rule 23 (d)) --
Start-Case 'Store refuses the upload stops the run with sanitized diagnostics (rule 23 (d))'
Set-StubConfig 'fail-publish'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'publish refused') 'the refusal names the upload'
Check ($r.Text -match 'mock 409') 'the sanitized msstore error line is printed'
Check ($r.Text -match '<redacted-upload-url>') 'the blob SAS upload URL is redacted'
Check ($r.Text -notmatch 'SECRETTOKEN') 'the SAS token never leaks into diagnostics'
Check (@(LogLines | Where-Object { $_ -match 'updateMetadata|submission publish' }).Count -eq 0) 'no metadata write, no commit'
Check ((VerdictText) -match 'store-refused') 'the verdict row records the refusal'
End-Case

# -- 9: a draft that reads back without the uploaded version refuses (criterion (c)) --
Start-Case 'draft without the uploaded package version refuses (criterion (c))'
Set-StubConfig 'ok' -DraftVersion '9.9.9.9.0'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'does not contain uploaded package version 26\.1117\.1450\.0') 'the refusal names the version'
Check (@(LogLines | Where-Object { $_ -match 'updateMetadata|submission publish' }).Count -eq 0) 'no metadata write, no commit'
End-Case

# -- 10: a missing listing language refuses before the metadata write (rule 7 via rule 24) --
Start-Case 'missing listing language refuses before any metadata write'
Set-StubConfig 'ok' -DropLanguage 'bn'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'no listing column for: bn') 'the refusal names the language'
Check (@(LogLines | Where-Object { $_ -match 'updateMetadata|submission publish' }).Count -eq 0) 'no metadata write, no commit'
End-Case

# -- 11: a Store refusal of the metadata update stops the run and prints CLI error --
Start-Case 'Store refuses the metadata update stops the run with diagnostics'
Set-StubConfig 'fail-update'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'updateMetadata refused') 'the refusal names the metadata update'
Check ($r.Text -match 'mock 422') 'the msstore updateMetadata error line is printed'
Check ((LogLines) -match 'submission updateMetadata') 'the update was attempted'
Check (@(LogLines | Where-Object { $_ -match 'submission publish' }).Count -eq 0) 'no commit behind a refused update'
End-Case

# -- 12: a read-back that disagrees keeps -Commit from committing (criterion (c)) --
Start-Case 'read-back disagreement blocks -Commit'
Set-StubConfig 'readbackbad'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub; Commit = $true }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'read-back mismatch') 'the refusal names the disagreement'
Check (@(LogLines | Where-Object { $_ -match 'submission publish' }).Count -eq 0) 'no commit behind a failed proof'
Check ((VerdictText) -match '"refusal":"readback-mismatch"') 'the verdict row records the failed proof'
End-Case

# -- 13: the happy prepare sends the whole draft with only the 13 BaseListing.ReleaseNotes replaced --
Start-Case 'happy prepare: whole object back via stdin, only 13 BaseListing.ReleaseNotes replaced (rule 24)'
Set-StubConfig 'ok'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
Check ($r.Code -eq 0) "exit 0 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'DRAFT prepared - 26\.1117\.1450\.0 submission 333333333333 \(PENDING COMMIT\)') 'the draft identity printed'
Check ($r.Text -match 'partner\.microsoft\.com/dashboard/products/9PMHSWQPR6V1') 'the console address of the draft printed'
$lines = LogLines
Check (@($lines | Where-Object { $_ -match ('^publish -nc ' + [regex]::Escape($expectedMsix) + ' -id 9PMHSWQPR6V1') }).Count -eq 1) 'the positional upload ran exactly once'
Check (@($lines | Where-Object { $_ -match '^submission updateMetadata' }).Count -eq 1) 'the metadata update ran exactly once'
Check (@($lines | Where-Object { $_ -match '^submission get' }).Count -eq 3) 'the draft was read (live check, post-publish draft, post-update read-back)'
Check (@($lines | Where-Object { $_ -match 'submission publish|delete|rollout|UNEXPECTED' }).Count -eq 0) 'no commit, no delete, no rollout without -Commit'
Check (Test-Path -LiteralPath $metaFile) 'the stub captured the metadata the step sent' # native-guard: test oracle and stub fixture
if (Test-Path -LiteralPath $metaFile) { # native-guard: test oracle and stub fixture
    $sent = Get-Content -LiteralPath $metaFile -Raw | ConvertFrom-Json # native-guard: test oracle and stub fixture
    Check ([string]$sent.Id -eq '333333333333') 'the object went back whole: the Id survived'
    Check ([string]$sent.Pricing.PriceId -eq 'Free') 'the object went back whole: the Pricing.PriceId survived untouched'
    Check (@($sent.ApplicationPackages | Where-Object { [string]$_.Version -eq '26.1117.1450.0' }).Count -eq 1) 'the uploaded package survived in the object'
    $deckFailures = @()
    $topLevelLeak = @()
    foreach ($code in $localeMap.Keys) {
        $key = $localeMap[$code]
        $deckNotes = Read-DeckReleaseNotes (Join-Path $Repo "publishing/store/listing/$code.txt")
        $have = [string]$sent.Listings.$key.BaseListing.ReleaseNotes
        if ($have -ne $deckNotes) { $deckFailures += $key }
        if ($sent.Listings.$key.PSObject.Properties.Name -contains 'releaseNotes') { $topLevelLeak += $key }
    }
    Check ($deckFailures.Count -eq 0) "every listing carries its deck's BaseListing.ReleaseNotes (offenders: $($deckFailures -join ', '))"
    Check ($topLevelLeak.Count -eq 0) "no top-level releaseNotes property added (offenders: $($topLevelLeak -join ', '))"
    Check ([string]$sent.Listings.'en-us'.BaseListing.Description -eq 'keep me en-us') 'only the owned field changed: the BaseListing.Description survived'
}
Check ((VerdictText) -match '"mode":"prepared"') 'the rule-26 row records the prepared draft'
Check ((LedgerHistoryText) -match 'store-submission: draft 333333333333 of 26\.1117\.1450\.0 prepared') 'the release ledger records the draft'
End-Case

# -- 14: -Commit commits behind the proof and records the status (rule 22 pre-authorization) --
Start-Case 'happy commit: commits, records status and ledger event'
Set-StubConfig 'ok'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub; Commit = $true; Poll = $true }
Check ($r.Code -eq 0) "exit 0 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'COMMITTED 26\.1117\.1450\.0 submission 333333333333; status: CommitStarted') 'the commit line printed with the status'
$lines = LogLines
Check (@($lines | Where-Object { $_ -match '^submission publish' }).Count -eq 1) 'the commit verb ran exactly once'
Check (@($lines | Where-Object { $_ -match '^submission poll' }).Count -eq 1) 'the poll ran behind -Poll'
Check (@($lines | Where-Object { $_ -match 'delete|rollout|UNEXPECTED' }).Count -eq 0) 'no delete, no rollout'
$v = VerdictText
Check ($v -match '"mode":"committed"') 'the rule-26 row records the commit'
Check ($v -match 'CommitStarted') 'the rule-26 row records the status read'
Check ((LedgerHistoryText) -match 'store-submission: committed 26\.1117\.1450\.0') 'the release ledger records the commit'
End-Case

# -- 15: large >65,000-char payload succeeds via UTF-8 stdin without exceeding argv limit --
Start-Case 'large >65,000-char submission payload travels via stdin, not argv'
Set-StubConfig 'ok' -PadLen 5000
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
Check ($r.Code -eq 0) "exit 0 expected, was $($r.Code); output: $($r.Text)"
$updLine = @(LogLines | Where-Object { $_ -match '^submission updateMetadata' }) | Select-Object -First 1
Check ($updLine -match 'argvlen=(\d+)\s+stdinlen=(\d+)') "updateMetadata logged argvlen/stdinlen ($updLine)"
if ($updLine -match 'argvlen=(\d+)\s+stdinlen=(\d+)') {
    Check ([int]$Matches[1] -lt 200) "argvlen < 200 expected, was $($Matches[1])"
    Check ([int]$Matches[2] -gt 65000) "stdinlen > 65000 expected, was $($Matches[2])"
}
if (Test-Path -LiteralPath $metaFile) { # native-guard: test oracle and stub fixture
    $sent = Get-Content -LiteralPath $metaFile -Raw | ConvertFrom-Json # native-guard: test oracle and stub fixture
    Check ([string]$sent.Listings.'en-us'.BaseListing.Description -match '^keep me en-us x{100}') 'padded description preserved intact'
    $enNotes = Read-DeckReleaseNotes (Join-Path $Repo 'publishing/store/listing/en.txt')
    Check ([string]$sent.Listings.'en-us'.BaseListing.ReleaseNotes -eq $enNotes) 'BaseListing.ReleaseNotes updated on large draft'
}
End-Case

# -- 16: pre-write publish CLI/channel failure falls back to manual path (exit 2, rule 21) --
Start-Case 'pre-write publish CLI/channel failure falls back to manual path (exit 2, rule 21)'
Set-StubConfig 'fail-publish-cli'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
Check ($r.Code -eq 2) "exit 2 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match '401 Unauthorized') 'the sanitized msstore error line is printed'
Check ($r.Text -match 'the Store step is manual; the release goes on') 'the manual fallback line printed'
Check ($r.Text -match 'upload .* in Partner Center') 'the manual instructions printed'
Check (Test-Path -LiteralPath (Join-Path $import 'listingData.csv')) 'the listing import folder was built for manual fallback' # native-guard: test oracle and stub fixture
Check ((VerdictText) -match '"mode":"manual"') 'the verdict row records the manual fallback'
Check (@(LogLines | Where-Object { $_ -match 'updateMetadata|submission publish' }).Count -eq 0) 'no metadata write or commit after publish failure'
End-Case

# -- 17: missing BaseListing in a draft listing refuses before any metadata write --
Start-Case 'missing BaseListing refuses before any metadata write'
Set-StubConfig 'ok' -DropBaseListing 'bn'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'no BaseListing object for: bn') 'the refusal names the language missing BaseListing'
Check (@(LogLines | Where-Object { $_ -match 'updateMetadata|submission publish' }).Count -eq 0) 'no metadata write, no commit'
End-Case

# -- 18: submission publish commit failure prints sanitized msstore diagnostics and exits 1 --
Start-Case 'commit refusal prints sanitized msstore diagnostics (rule 23 (d))'
Set-StubConfig 'fail-commit'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub; Commit = $true }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'submission publish refused commit') 'the refusal names the commit'
Check ($r.Text -match 'mock 409') 'the sanitized msstore commit error is printed'
Check ($r.Text -cnotmatch 'COMMITTED') 'never claims commit on failure'
End-Case

# -- 19: fresh upload with PendingCommit + PendingUpload + empty Version + matching FileName succeeds --
Start-Case 'fresh upload PendingUpload with empty Version matches FileName'
Set-StubConfig 'ok' -DraftVersion '' -FileStatus 'PendingUpload' -PackageFileName 'SZA.Doc-HTML-Translate_26.1117.1450.0_x64.msix'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
Check ($r.Code -eq 0) "exit 0 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'DRAFT prepared - 26\.1117\.1450\.0 submission 333333333333') 'the draft prepared cleanly'
Check ((LogLines) -match 'submission updateMetadata') 'metadata updated after PendingUpload FileName match'
End-Case

# -- 20: fresh upload with PendingUpload + empty Version + wrong FileName refuses (readback-package) --
Start-Case 'fresh upload PendingUpload with wrong FileName refuses with readback-package'
Set-StubConfig 'ok' -DraftVersion '' -FileStatus 'PendingUpload' -PackageFileName 'SZA.Doc-HTML-Translate_99.9999.9999.0_x64.msix'
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub }
Check ($r.Code -eq 1) "exit 1 expected, was $($r.Code); output: $($r.Text)"
Check ((VerdictText) -match '"refusal":"readback-package"') 'the verdict records readback-package'
Check (@(LogLines | Where-Object { $_ -match 'updateMetadata|submission publish' }).Count -eq 0) 'no metadata write or commit on wrong FileName'
End-Case

# -- 21: -ResumeChannelDraft -Commit resumes owned PendingUpload draft without re-uploading --
Start-Case 'ResumeChannelDraft -Commit resumes owned PendingUpload draft without publish -nc'
$env:SZA_SUB_TEST_PF = 'pending-own'
Set-StubConfig 'ok' -SubmissionId '222222222222' -InitialState 'pending' -DraftVersion '' -FileStatus 'PendingUpload' -PackageFileName 'SZA.Doc-HTML-Translate_26.1117.1450.0_x64.msix'
'{"time":"2026-11-17T00:00:00.0000000Z","storeId":"9PMHSWQPR6V1","packageVersion":"26.1117.1450.0","submissionId":"222222222222","mode":"prepared","listingPath":"json-metadata"}' |
    Add-Content -LiteralPath (Join-Path $testVerdicts '26.1117.1450.store-submission.jsonl') -Encoding utf8 # native-guard: test oracle and stub fixture
$r = Invoke-Step @{ Tag = 'v26.1117.1450'; MsstoreCommand = $cliStub; PreflightCommand = $pfStub; PackageBuildScript = $buildStub; ResumeChannelDraft = $true; Commit = $true }
$env:SZA_SUB_TEST_PF = 'pass'
Check ($r.Code -eq 0) "exit 0 expected, was $($r.Code); output: $($r.Text)"
Check ($r.Text -match 'COMMITTED 26\.1117\.1450\.0 submission 222222222222') 'resumed draft committed cleanly'
Check (@(LogLines | Where-Object { $_ -match '^publish -nc' }).Count -eq 0) 'did not re-upload package on resume'
Check (@(LogLines | Where-Object { $_ -match '^submission publish' }).Count -eq 1) 'committed resumed draft once'
End-Case

# -- restore the ledger files the cases appended to, and clean the scratch --
if ($null -eq $oldTicketSource) { Remove-Item Env:SZA_TICKET_SOURCE -ErrorAction SilentlyContinue } else { $env:SZA_TICKET_SOURCE = $oldTicketSource }
Restore-LedgerSnapshot
if ($ownsWork) { Remove-FileDoItem -Path $Work -Permanent -IgnoreErrors }

. (Join-Path $PSScriptRoot '../../scripts/lib/verdict.ps1')
Write-Host ("cases={0} failed={1}" -f $script:total, $script:failed)
$verdictCode = if ($script:failed -gt 0) { 1 } else { 0 }
Exit-Verdict 'test-store-submission' $verdictCode ("run={0} failed={1}" -f $script:total, $script:failed)
