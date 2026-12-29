<#
.SYNOPSIS
  The Store submission step of a release: package, listing notes, read-back, commit
  (WINDOWS-STORE section D, rules 19 to 26; ticket E0156).

.DESCRIPTION
  The agent-run half of the Microsoft Store leg of dev/RELEASE.md step 4. Until E0156 this leg
  was a manual Partner Center upload; the owner pre-authorized the machine channel on 2026-11-17,
  including the commit into certification (ticket E0156 section 0; the rule-22 difference is the
  dated exception row in the catalog registry, with the allowance asked to the contract owner as
  the proposal PROPOSAL-2026-11-17-doc-html-translate-store-commit-preauthorization.md). This step
  is that authorization's one subject: the tag, winget, Chrome and Edge steps keep their own
  confirmations and this script never touches them.

  What it does, in order, each refusal ending the run before the next step runs:

    1. Identity (rule 19): read publishing/msix/identity.json; no StoreId means the run stops before it
       talks to the Store.
    2. Channel (rule 21): the msstore CLI must be configured. If it is missing, the run falls back
       to the manual path: build the package and the listing import folder, print the upload
       instructions, record the state, exit 2. The channel never fails a release because it is
       unavailable.
    3. Preflight: the canon's shared read-only tools/Store-Preflight.ps1 (the same third header
       verdict of scripts/release.ps1) is re-run inline and must pass in this same run (A5 of the
       ticket: a verdict printed earlier in the release is not reused). A pending submission it
       refuses is resumed only when the product's own rule-26 record holds that submission id
       (this channel's draft); a pending submission the channel did not create is refused and,
       per rule 23(a), the owner clears it in the console - this channel never deletes or edits it.
    4. Package (rules 1 to 4, 23(c)): publishing/msix/build-msix.ps1 -Tag builds the unsigned .msix from the
       tag's exact tree (it refuses a HEAD that is not the tag's commit or a dirty tree, and reads
       the packed archive back), so the green gate evidence that held for the tag covers what is
       uploaded. The run refuses to run while the listing CSV builder writes the same publishing/msix/out/
       folder - not enforced here, the release flow orders the steps.
    5. Listing notes (rules 9, 12, 16, 24): the @@ReleaseNotes field of all 13 copy decks
       (publishing/store/listing/<code>.txt) - the rule-16 accumulated "What's new", translated in all
       columns - each non-empty and inside the 1500 cap, folded by the release flow before this
       step runs. A language that is missing or over cap refuses the write.
    6. Prepare / Read-back / Commit (delegated to canon tools/Store-Submission.ps1):
       The Store upload, 80-column JSON join, UTF-8 console encoding, package manifest check,
       whole-draft metadata update over UTF-8 stdin (13 BaseListing.ReleaseNotes cells), read-back
       verification (including PendingCommit + PendingUpload + empty Version + FileName matching),
       -ResumeChannelDraft support, and commit/poll run through the sza plugin's shared
       tools/Store-Submission.ps1 with E0156 standing pre-authorization (-PreAuthorized
       -PreAuthorizationRef 'E0156 (2026-11-17)'). A pre-write CLI/channel failure falls back to
       the manual path (exit 2, rule 21); a Store refusal stops the run with sanitized CLI
       diagnostics (exit 1, rule 23 (d)).
    7. Evidence (rule 26): every run appends one line to dev/release-verdicts/<msixVersion>.store-submission.
       jsonl and one publication event to the release ledger (dev/releases/history.jsonl + RELEASES.md)
       through scripts/release-ledger.ps1: Store ID, package version, submission id, the statuses read
       with their time, the listing path used - no account identifier, no credential, no upload address.

  MSIX version remap: the tag v<yy.MMdd.HHmm> becomes <yy.MMdd.HHmm>.0, exactly as scripts/release.ps1
  maps the preflight candidate and publishing/msix/build-msix.ps1 stamps the package; change both together.

  UNVERIFIED until the first real run (contract rung 6, the next approved release): live Store
  execution of positional msstore publish <msix> -id <StoreId> -nc, UTF-8 stdin delivery to
  msstore submission updateMetadata <StoreId> -s, and Listings.<lang>.BaseListing.ReleaseNotes
  write/read-back against Partner Center. A refusal the checks did not predict is a defect in
  the rules, amended in the catalog first (comply or amend), never here.

  Exit codes: 0 the run completed (draft prepared, or committed when -Commit was given); 1 refused -
  the run names the refusal, writes no Store object, and a prior draft is left exactly as it was;
  2 the channel is unavailable, the run fell back to the manual path and printed the instructions
  (the release continues; CHECK-VERDICT's COULD NOT VERIFY - a missing tool is never a pass).

.PARAMETER Tag
  The app release tag (v<yy.MMdd.HHmm>); the package version and the verdicts file name derive from it.

.PARAMETER Commit
  Commit the prepared draft for certification (rule 22's distinct switch; standing pre-authorization
  E0156). Without it the run stops at the draft and prints its identity.

.PARAMETER CredentialExpiry
  Optional credential expiry date (yyyy-MM-dd) from the owner's expiry list, passed to the preflight.

.PARAMETER Poll
  After a commit, also poll through the CLI (msstore submission poll) until PUBLISHED or FAILED.

.PARAMETER ResumeChannelDraft
  Resume this channel's own pending draft (recorded in dev/release-verdicts/) without re-uploading
  the package.

.PARAMETER MsstoreCommand
  The msstore CLI to invoke. Default: the one on PATH (the owner's terminal). The test points it at a
  stub that logs every invocation; production runs never pass it.

.PARAMETER PreflightCommand
  The canon store preflight tool (.ps1). Default: the sza plugin's shared tools/Store-Preflight.ps1.
  The test points it at a stub.

.PARAMETER SubmissionCommand
  The canon store submission tool (.ps1). Default: the sza plugin's shared tools/Store-Submission.ps1.
  The test may override it; production runs never pass it.

.PARAMETER IdentityFile
  The machine-readable identity file (rule 19). Default: publishing/msix/identity.json. The test points it at a
  scratch copy; production runs never pass it.

.PARAMETER ListingDir
  The folder of per-language decks whose @@ReleaseNotes this step sends. Default:
  publishing/store/listing - the same folder, and the same parameter name, as build-store-listing-csv.ps1.

.PARAMETER PackageBuildScript
  The package build the step runs. Default: publishing/msix/build-msix.ps1. The test points it at a stub.

.PARAMETER MsixOut
  The folder the package is expected in. Default: publishing/msix/out. The test points it at a scratch folder,
  so a stub never touches a real build artifact.

.PARAMETER VerdictsDir
  The rule-26 evidence folder, one <msixVersion>.store-submission.jsonl per run. Default:
  dev/release-verdicts. The test points it at a scratch folder.

.EXAMPLE
  # the release step (after the GitHub release is live; the commit is the pre-authorized act):
  ./scripts/store/submit-submission.ps1 -Tag v26.1117.1450 -Commit

.EXAMPLE
  # prepare only: leave the draft, prove it, print its identity and the console address:
  ./scripts/store/submit-submission.ps1 -Tag v26.1117.1450
#>
param(
    [Parameter(Mandatory)][string]$Tag,
    [switch]$Commit,
    [string]$CredentialExpiry,
    [switch]$Poll,
    [switch]$ResumeChannelDraft,
    [string]$MsstoreCommand,
    [string]$PreflightCommand,
    [string]$SubmissionCommand,
    [string]$IdentityFile,
    [string]$ListingDir,
    [string]$PackageBuildScript,
    [string]$MsixOut,
    [string]$VerdictsDir
)

$ErrorActionPreference = "Stop"
$RepoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
. (Join-Path $PSScriptRoot 'store-listing-checks.ps1')
$script:SubmitFileDoHelper = Join-Path $RepoRoot 'scripts/lib/filedo-cli.ps1'
if (Test-Path -LiteralPath $script:SubmitFileDoHelper) { . $script:SubmitFileDoHelper } # native-guard: loads the library itself

# File steps through FileDO. A missing library or a failing FileDO call answers natively, so a probe
# never throws where Test-Path would have answered $false.
function Test-SubmitPath([string]$Path, [string]$Type = 'Any') {
    if (Get-Command Test-FileDoPath -ErrorAction SilentlyContinue) {
        try { return (Test-FileDoPath -Path $Path -PathType $Type) } catch { Write-Verbose "filedo exists: $($_.Exception.Message)" }
    }
    return Test-Path -LiteralPath $Path -PathType $Type # native-guard: fallback when FileDO cannot answer
}

function Read-SubmitText([string]$Path) {
    if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) {
        try { return ([string](Read-FileDoText -Path $Path)).TrimStart([char]0xFEFF) } catch { Write-Verbose "filedo read-text: $($_.Exception.Message)" }
    }
    return Get-Content -LiteralPath $Path -Raw -Encoding utf8 # native-guard: fallback when FileDO cannot answer
}

# The lines Get-Content and ReadAllLines give: any line break ends a line, a final one adds none.
function Read-SubmitLines([string]$Path) {
    $text = [string](Read-SubmitText $Path)
    if (-not $text) { return @() }
    return @([regex]::Split(($text -replace '(\r\n|\r|\n)\z', ''), '\r\n|\r|\n'))
}

# The deck language code -> the Partner Center listing key (the same map the listing builder holds).
$Locale = [ordered]@{
    en = "en-us"; ru = "ru"; uk = "uk"; de = "de"; it = "it"; es = "es"; fr = "fr"
    pt = "pt-br"; ar = "ar"; hi = "hi"; bn = "bn"; ur = "ur"; zh = "zh-hans"
}

function Stop-Refused([string[]]$reasons) {
    foreach ($r in $reasons) { Write-Host "refused: $r" -ForegroundColor Red }
    Write-Host "store-submission: REFUSED (nothing was committed)" -ForegroundColor Red
    exit 1
}

# The copy-deck reader of build-store-listing-csv.ps1, restated here: dot-sourcing the builder would
# run it. Same shape, same tolerance: @@Field sections, lines starting '#' are comments.
function Read-ListingSource([string]$path) {
    $fields = [ordered]@{}
    $name = $null
    $buf = New-Object System.Collections.ArrayList
    foreach ($line in (Read-SubmitLines $path)) {
        if ($line -match '^@@(\w+)\s*$') {
            if ($name) { $fields[$name] = ($buf -join "`n").Trim() }
            $name = $Matches[1]; $buf.Clear()
        } elseif ($name -and $line -notmatch '^#') {
            [void]$buf.Add($line)
        }
    }
    if ($name) { $fields[$name] = ($buf -join "`n").Trim() }
    return $fields
}

function Get-ObjectProp([object]$Object, [string]$Name) {
    if ($null -eq $Object) { return $null }
    $prop = $Object.PSObject.Properties | Where-Object { $_.Name -ieq $Name } | Select-Object -First 1
    if ($null -eq $prop) { return $null }
    return $prop.Value
}

function Format-MsstoreOutput([string]$Text) {
    if ([string]::IsNullOrWhiteSpace($Text)) { return @() }
    $clean = [regex]::Replace($Text, '\x1B\[[0-9;?]*[ -/]*[@-~]', '')
    $lines = New-Object System.Collections.ArrayList
    foreach ($rawLine in ($clean -split '\r?\n')) {
        $line = $rawLine.Trim()
        if (-not $line) { continue }
        if ($line -match '^\s*[\{\}\[\]]\s*,?$' -or $line -match '^\s*"[^"]+"\s*:') { continue }
        $line = [regex]::Replace($line, 'https?://[^\s"''<>]+', {
            param($m)
            $u = $m.Value
            if ($u -match '(?i)(blob\.core\.windows\.net|[?&](sig|se|sv|sp)=)') { '<redacted-upload-url>' } else { $u }
        })
        $line = [regex]::Replace($line, '(?i)\bBearer\s+\S+', 'Bearer <redacted>')
        $line = [regex]::Replace($line, '(?i)(clientSecret|client_secret|password)\s*[:=]\s*\S+', '$1=<redacted>')
        [void]$lines.Add("msstore: $line")
    }
    if ($lines.Count -eq 0) { return @() }
    return @($lines | Select-Object -Last 12)
}

# Reading the CLI's output (the contract's rule, measured 2026-11-12): redirected, the payload is
# wrapped at 80 columns even inside \uXXXX escapes, because the real breaks inside values are the
# escaped "\r\n". Removing every raw CR and LF keeps the escaped ones and the payload then parses.
function ConvertFrom-MsstoreJson([string]$Text, [string]$What) {
    $joined = [regex]::Replace($Text, '\r|\n', '')
    $parsed = $null
    foreach ($line in ($Text -split '\r?\n')) {
        $l = $line.Trim()
        if ($l -match '^[\{\[].*[\}\]]$') {
            $alt = [regex]::Replace($l, '\r|\n', '')
            try { $parsed = $alt | ConvertFrom-Json } catch { }
        }
    }
    if ($null -ne $parsed) { return $parsed }
    $start = $Text.IndexOf('{')
    $end = $Text.LastIndexOf('}')
    if ($start -ge 0 -and $end -gt $start) {
        $span = [regex]::Replace($Text.Substring($start, $end - $start + 1), '\r|\n', '')
        try { return ($span | ConvertFrom-Json) } catch { }
    }
    try { return ($joined | ConvertFrom-Json) } catch { }
    Stop-Refused (@("the $What could not be read (rule 23: a state the channel cannot read refuses the run)") + @(Format-MsstoreOutput $Text))
}

function Invoke-Msstore {
    param([string[]]$Arguments, [string]$StdinText)
    $hasStdin = $PSBoundParameters.ContainsKey('StdinText')
    $prevEap = $ErrorActionPreference
    $prevOutEnc = $OutputEncoding
    $prevConsoleOut = [Console]::OutputEncoding
    $prevConsoleIn = [Console]::InputEncoding
    $utf8 = [System.Text.UTF8Encoding]::new($false)
    $ErrorActionPreference = 'Continue'
    $output = @()
    try {
        [Console]::OutputEncoding = $utf8
        [Console]::InputEncoding = $utf8
        $global:LASTEXITCODE = 0
        if ($hasStdin) {
            $OutputEncoding = $utf8
            $output = @($StdinText | & $script:Msstore @Arguments 2>&1 | ForEach-Object { "$_" })
        } else {
            $output = @(& $script:Msstore @Arguments 2>&1 | ForEach-Object { "$_" })
        }
        $code = if ($null -ne $LASTEXITCODE) { [int]$LASTEXITCODE } elseif ($?) { 0 } else { 1 }
    } finally {
        $ErrorActionPreference = $prevEap
        if ($hasStdin) { $OutputEncoding = $prevOutEnc }
        [Console]::OutputEncoding = $prevConsoleOut
        [Console]::InputEncoding = $prevConsoleIn
    }
    return @{ Text = ($output -join "`n"); Code = $code }
}

function Find-CanonStoreTool {
    param([Parameter(Mandatory)][string]$RelativePath)
    $cands = @()
    if ($env:CLAUDE_PLUGIN_ROOT -and (Test-SubmitPath $env:CLAUDE_PLUGIN_ROOT Container)) {
        $cands += $env:CLAUDE_PLUGIN_ROOT
    }
    if ($env:SZA_HARNESS_ROOT) {
        $harnessRoot = Join-Path $env:SZA_HARNESS_ROOT '../..'
        if (Test-SubmitPath $harnessRoot Container) {
            $cands += (Resolve-Path -LiteralPath $harnessRoot).Path
        }
    }
    $record = Join-Path $HOME '.claude/plugins/installed_plugins.json'
    if (Test-SubmitPath $record Leaf) {
        try {
            $cands += @((Read-SubmitText $record | ConvertFrom-Json).plugins.'sza@sza-unified-rules' |
                Sort-Object lastUpdated -Descending | ForEach-Object { $_.installPath })
        } catch { }
    }
    $agy = Join-Path $HOME '.gemini/config/plugins/sza'
    if (Test-SubmitPath $agy Container) {
        # native-guard: reads the junction target, which no library wrapper returns
        $t = (Get-Item -LiteralPath (Join-Path $agy 'tools') -ErrorAction SilentlyContinue).Target | Select-Object -First 1
        $a = if ($t) { Split-Path -Parent $t } else { $agy }
        if ($a -and (Test-SubmitPath $a Container)) { $cands += $a }
    }
    $valid = @($cands | Where-Object { $_ -and (Test-SubmitPath (Join-Path $_ $RelativePath) Leaf) } | Select-Object -Unique)
    if ($valid.Count -eq 0) { return $null }
    $best = $valid | Sort-Object {
        $v = Join-Path $_ 'CANON_VERSION'
        if (Test-SubmitPath $v Leaf) {
            try { [version](([string](Read-SubmitText $v)).Trim()) } catch { [version]'0.0.0.0' }
        } else { [version]'0.0.0.0' }
    } -Descending | Select-Object -First 1
    return (Join-Path $best $RelativePath)
}

# Rule 26: the evidence record, one JSON line per event, no account identifier, credential or
# upload address. The verdicts folder name follows StreamsPlayer's release-verdicts precedent.
if (-not $VerdictsDir) { $VerdictsDir = Join-Path $RepoRoot 'dev/release-verdicts' }
function Write-Verdict([hashtable]$Event) {
    if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) { New-FileDoDirectory -Path $VerdictsDir }
    else { New-Item -ItemType Directory -Force -Path $VerdictsDir | Out-Null }
    $row = @{ time = (Get-Date).ToUniversalTime().ToString('o'); storeId = $script:StoreIdOfRecord;
        packageVersion = $script:MsixVersionTag; listingPath = 'json-metadata' }
    foreach ($k in $Event.Keys) { $row[$k] = $Event[$k] }
    $line = $row | ConvertTo-Json -Compress
    $verdictPath = Join-Path $VerdictsDir "$($script:MsixVersionTag).store-submission.jsonl"
    if (Get-Command Write-FileDoText -ErrorAction SilentlyContinue) {
        try { Write-FileDoText -Path $verdictPath -Content ($line + [Environment]::NewLine) -Append; return } catch { Write-Verbose "filedo write-text: $($_.Exception.Message)" }
    }
    Add-Content -LiteralPath $verdictPath -Value $line -Encoding utf8 # native-guard: fallback when FileDO cannot answer
}
function Read-VerdictIds([string]$VerdictsFile) {
    if (-not (Test-SubmitPath $VerdictsFile)) { return @() }
    $ids = @()
    foreach ($line in (Read-SubmitLines $VerdictsFile)) {
        if (-not $line.Trim()) { continue }
        try { $r = $line | ConvertFrom-Json } catch { continue }
        if ($r.submissionId) { $ids += [string]$r.submissionId }
    }
    return $ids
}

# -- identity (rule 19) and the tag --
if ($Tag -notmatch '^v\d{2}\.\d{4}\.\d{4}$') {
    Stop-Refused @("-Tag '$Tag' is not a v<yy.MMdd.HHmm> app tag")
}
$stamp = $Tag.TrimStart('v')
$sv = $stamp.Split('.')
$script:MsixVersionTag = '{0}.{1}.{2}.0' -f [int]$sv[0], [int]$sv[1], [int]$sv[2]
if (-not $IdentityFile) { $IdentityFile = Join-Path $RepoRoot 'publishing/msix/identity.json' }
if (-not (Test-SubmitPath $IdentityFile)) {
    Stop-Refused @("$IdentityFile is missing; the channel stops before it talks to the Store (rule 19)")
}
try { $identity = Read-SubmitText $IdentityFile | ConvertFrom-Json } catch {
    Stop-Refused @("$IdentityFile does not parse (rule 19)")
}
$StoreId = [string]$identity.StoreId
if (-not $StoreId -or $StoreId -notmatch '^[A-Za-z0-9]{12}$') {
    Stop-Refused @("publishing/msix/identity.json carries no usable StoreId (rule 19)")
}
$script:StoreIdOfRecord = $StoreId

# -- the channel (rule 21) --
if (-not $MsstoreCommand) {
    $cmd = Get-Command msstore -ErrorAction SilentlyContinue
    if (-not $cmd) { $MsstoreCommand = $null } else { $MsstoreCommand = $cmd.Source }
}
if (-not $PreflightCommand) {
    $PreflightCommand = Find-CanonStoreTool -RelativePath 'tools/Store-Preflight.ps1'
}
if (-not $SubmissionCommand) {
    $SubmissionCommand = Find-CanonStoreTool -RelativePath 'tools/Store-Submission.ps1'
}

$listingBuilder = Join-Path $RepoRoot 'scripts/store/build-store-listing-csv.ps1'
if (-not $PackageBuildScript) { $PackageBuildScript = Join-Path $RepoRoot 'publishing/msix/build-msix.ps1' }
if (-not $ListingDir) { $ListingDir = Join-Path $RepoRoot 'publishing/store/listing' }
if (-not $MsixOut) { $MsixOut = Join-Path $RepoRoot 'publishing/msix/out' }
$scratchDir = Join-Path $RepoRoot 'temp/E0156'
if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) { New-FileDoDirectory -Path $scratchDir }
else { New-Item -ItemType Directory -Force -Path $scratchDir | Out-Null }
$expectedMsix  = Join-Path $MsixOut ('{0}_{1}_x64.msix' -f ($identity.IdentityName -replace '[^A-Za-z0-9._-]', '_'), $script:MsixVersionTag)

# Runs a repo .ps1 and reports @{ Code; Text }. Hash splat, never an array: an array splatted to
# a script binds its "-Name" tokens as positional values (the observed failure mode, the same
# trap the harness fixed with PositionalBinding=$false) - a hashtable binds by name, and a
# refusal inside the child becomes this run's refusal instead of a terminating error.
# *>&1: repo scripts report through Write-Host (the preflight's refusal lines, the builders'
# "refused:" lines), and this run's refusals quote them.
function Invoke-RepoScript {
    param([string]$Path, [hashtable]$Arguments)
    $out = @()
    $global:LASTEXITCODE = 0
    try { $out = @(& $Path @Arguments *>&1 | ForEach-Object { "$_" }) }
    catch { $out = @("$out", $_.Exception.Message) }
    if (-not $out) { $out = @('') }
    $code = if ($LASTEXITCODE -gt 0) { $LASTEXITCODE } elseif ($?) { 0 } elseif ($LASTEXITCODE -lt 0) { - $LASTEXITCODE } else { 1 }
    return @{ Text = ($out -join "`n"); Code = $code }
}

function Write-ReleaseLedgerPublish {
    param([string]$Version, [string]$State, [string]$Ref, [string]$Note)
    $ledgerScript = Join-Path $RepoRoot 'scripts/release-ledger.ps1'
    if (-not (Test-SubmitPath $ledgerScript)) { return }
    $argv = @('publish', '-Key', 'msstore', '-Version', $Version, '-State', $State)
    if ($Ref)  { $argv += @('-Ref', $Ref) }
    if ($Note) { $argv += @('-Note', $Note) }
    try {
        & $ledgerScript @argv 2>&1 | Out-Null
    } catch {
        Write-Warning "release ledger not updated: $($_.Exception.Message)"
    }
}

function Invoke-ManualFallback([string]$Why, [bool]$Built) {
    # Rule 21: the run builds and verifies the package and the listing exactly as without the
    # channel, ends with the manual instructions, and never fails the release because of the
    # channel. Only the channel-unavailable paths lead here, so the fallback never runs behind a
    # Store refusal.
    Write-Host "the Store channel is unavailable: $Why" -ForegroundColor Yellow
    Write-Host "the Store step is manual; the release goes on (rule 21)" -ForegroundColor Yellow
    if (-not $Built) {
        $build = Invoke-RepoScript $PackageBuildScript @{ Tag = $Tag }
        if ($build.Code -ne 0 -or -not (Test-SubmitPath $expectedMsix)) {
            Stop-Refused @("the package build for $Tag failed; the manual fallback has no package to hand over", (@($build.Text -split '\r?\n') | Select-Object -Last 3))
        }
    }
    # The listing half of the manual path: the folder import with the decks' ReleaseNotes
    # refreshed behind the builder's explicit replace switch (rule 12), the result written to the
    # scratch CSV and copied into the dashboard folder beside the package - the committed
    # listingData.csv (a fresh export the release flow keeps) is not rewritten by the fallback.
    $listing = Invoke-RepoScript $listingBuilder @{ Refresh = @('ReleaseNotes'); Out = (Join-Path $scratchDir 'manual-listing.csv'); ImportFolder = (Join-Path $MsixOut 'store-import') }
    if ($listing.Code -ne 0) {
        Stop-Refused @("the listing builder refused: $(@($listing.Text -split '\r?\n' | Where-Object { $_ -match '^refused:' } | Select-Object -First 3) -join '; ')")
    }
    Write-Host "manual path:" -ForegroundColor Yellow
    Write-Host "  - upload $expectedMsix in Partner Center (Products > $StoreId > Update)"
    Write-Host "  - import the listing from publishing/msix/out/store-import/ (folder import)"
    Write-Host "  - submit for certification by hand; record the state with scripts/release-ledger.ps1"
    Write-Verdict @{ mode = 'manual'; note = $Why }
    Write-ReleaseLedgerPublish -Version $stamp -State 'pending' -Note "channel unavailable ($Why); package built from $Tag; listing folder built; owner uploads by hand"
    Write-Host "store-submission: MANUAL (exit 2; nothing was written to the Store)" -ForegroundColor Yellow
    exit 2
}

if (-not $MsstoreCommand -and -not $PreflightCommand) { Invoke-ManualFallback 'the msstore CLI was not found on PATH and the shared preflight tool was not found' $false }
if (-not $MsstoreCommand) { Invoke-ManualFallback 'the msstore CLI was not found on PATH (the owner configures it in the owner terminal)' $false }
if (-not $PreflightCommand) { Invoke-ManualFallback "the canon's shared Store-Preflight.ps1 was not found (the sza plugin is not installed here)" $false }
if (-not $SubmissionCommand) { Invoke-ManualFallback "the canon's shared Store-Submission.ps1 was not found (the sza plugin is not installed here)" $false }
$script:Msstore = $MsstoreCommand

# -- preflight, re-run inline (ticket A5) --
$pfArgs = @{ ProductName = 'Doc-HTML-Translate'; IdentityFile = $IdentityFile;
    PackageVersion = $script:MsixVersionTag; Json = $true }
if ($CredentialExpiry) { $pfArgs['CredentialExpiry'] = $CredentialExpiry }
$pf = Invoke-RepoScript $PreflightCommand $pfArgs
$pfCode = $pf.Code
$pfText = $pf.Text
$pfJsonLine = @(($pfText -split '\r?\n') | Where-Object { $_ -match '^\{.*\}$' }) | Select-Object -Last 1
$pfJson = $null
if ($pfJsonLine) { try { $pfJson = $pfJsonLine | ConvertFrom-Json } catch { } }

if ($pfCode -eq 2) {
    Invoke-ManualFallback (@(($pfText -split '\r?\n') | Where-Object { $_ -match 'manual|unavailable|expired|refused token' } | Select-Object -First 1) -join ' ') $false
}
$verdictFiles = if (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) {
    @(Get-FileDoFiles -Path $VerdictsDir -Name '*.store-submission.jsonl' -Depth 1)
} else {
    @(Get-ChildItem -LiteralPath $VerdictsDir -Filter '*.store-submission.jsonl' -ErrorAction SilentlyContinue)
}
$knownIds = @(@(Read-VerdictIds (Join-Path $VerdictsDir "$($script:MsixVersionTag).store-submission.jsonl")) +
            @($verdictFiles | ForEach-Object { Read-VerdictIds $_.FullName }) | Where-Object { $_ } | Select-Object -Unique)
$resumeOwnDraft = [bool]$ResumeChannelDraft
if ($pfCode -ne 0) {
    $refusal = if ($pfJson -and $pfJson.refusal) { [string]$pfJson.refusal } else { "the preflight exited $pfCode" }
    $detail  = if ($pfJson -and $pfJson.detail) { [string]$pfJson.detail } else { (@(($pfText -split '\r?\n') | Where-Object { $_ -match '^refused:' }) -join '; ') }
    if ($refusal -eq 'pending-submission' -or $refusal -eq 'mixed-edit') {
        # Rule 23(a) and (f): a pending submission is refused unless this channel's own record
        # (rule 26) holds its id - a draft a previous run of this step left. The channel never
        # deletes or edits a submission it did not itself create; the owner clears it in the console.
        $liveRes = Invoke-Msstore @('submission', 'get', $StoreId)
        if ($liveRes.Code -ne 0) {
            Write-Verdict @{ mode = 'store-refused'; verb = 'submission get'; exitCode = $liveRes.Code }
            Stop-Refused (@("msstore submission get refused to read the pending submission (exit $($liveRes.Code))") + @(Format-MsstoreOutput $liveRes.Text))
        }
        $live = ConvertFrom-MsstoreJson $liveRes.Text "pending submission's state"
        $liveId = [string](Get-ObjectProp $live 'Id')
        $pendingId = if ($pfJson -and $pfJson.submissionId) { [string]$pfJson.submissionId }
                     elseif ($liveId) { $liveId } else { '' }
        if (-not $pendingId -or $knownIds -notcontains $pendingId) {
            Write-Verdict @{ mode = 'refused'; refusal = 'pending-submission'; submissionId = $pendingId; note = "not this channel's draft; the owner clears it in the console (rule 23 (a), (f))" }
            Stop-Refused @("a submission is already pending ($pendingId) and the product's own record does not hold it, so this channel will not update, replace or delete it (rule 23 (a)); the owner clears it in the console and runs the step again",
                $detail)
        }
        $resumeOwnDraft = $true
        Write-Host "resuming this channel's own draft $pendingId (recorded in dev/release-verdicts/)" -ForegroundColor Yellow
    } else {
        Write-Verdict @{ mode = 'refused'; refusal = $refusal }
        Stop-Refused @("the preflight refused this run: $refusal", $detail)
    }
}

# -- package (rules 1 to 4, 23(c); the build holds the step to the tag's exact tree) --
$build = Invoke-RepoScript $PackageBuildScript @{ Tag = $Tag }
if ($build.Code -ne 0 -or -not (Test-SubmitPath $expectedMsix)) {
    Stop-Refused @("publishing/msix/build-msix.ps1 -Tag $Tag did not produce $expectedMsix", (@($build.Text -split '\r?\n') | Select-Object -Last 3))
}

# -- listing notes (rules 9, 12, 16, 24): the decks are the single source of the copy --
$noteRefusals = @()
foreach ($code in $Locale.Keys) {
    $deck = Join-Path $ListingDir "$code.txt"
    if (-not (Test-SubmitPath $deck)) { $noteRefusals += "no copy deck at $deck (rule 12)"; continue }
    $fields = Read-ListingSource $deck
    if (-not $fields.Contains('ReleaseNotes')) { $noteRefusals += "$deck has no @@ReleaseNotes field (rule 16: the accumulated What's new, refreshed by the release flow)"; continue }
    $value = [string]$fields['ReleaseNotes']
    if (-not $value.Trim()) { $noteRefusals += "$deck @@ReleaseNotes is empty; the release flow refreshes all 13 decks before this step"; continue }
    if ((Get-ListingCap 'ReleaseNotes') -lt (Get-CellLength $value)) { $noteRefusals += "ReleaseNotes over its 1500-character cap in $deck ($(Get-CellLength $value)); fold the text (rule 9, counted after CRLF normalisation)" }
}
if ($noteRefusals) {
    Write-Verdict @{ mode = 'refused'; refusal = 'listing-notes' }
    Stop-Refused $noteRefusals
}

# -- delegate upload, metadata update, read-back proof, and commit to canon tools/Store-Submission.ps1 --
$verdictFile = Join-Path $VerdictsDir "$($script:MsixVersionTag).store-submission.jsonl"
$verdictLinesBefore = if (Test-SubmitPath $verdictFile) { @(Read-SubmitLines $verdictFile).Count } else { 0 }
$subParams = @{
    ProductName          = 'Doc-HTML-Translate'
    IdentityFile         = $IdentityFile
    Package              = $expectedMsix
    PackageVersion       = $script:MsixVersionTag
    ListingDir           = $ListingDir
    LocaleMap            = $Locale
    Fields               = @('ReleaseNotes')
    FieldsExplicit       = $true
    ReplaceExisting      = $true
    ListingPath          = 'json-metadata'
    EvidencePath         = $verdictFile
    ChannelSubmissionIds = $knownIds
    ResumeChannelDraft   = $resumeOwnDraft
    Commit               = [bool]$Commit
    PreAuthorized        = [bool]$Commit
    PreAuthorizationRef  = $(if ($Commit) { 'E0156 (2026-11-17)' } else { '' })
    Poll                 = [bool]$Poll
    MsstoreCommand       = $script:Msstore
}
if ($CredentialExpiry) { $subParams['CredentialExpiry'] = $CredentialExpiry }

$subRun = & {
    . $SubmissionCommand -ProductName 'Doc-HTML-Translate' -Package $expectedMsix
    $msgs = @(Invoke-StoreSubmission @subParams)
    $code = [int]$msgs[-1]
    $lines = if ($msgs.Count -gt 1) { @($msgs | Select-Object -SkipLast 1 | ForEach-Object { "$_" }) } else { @() }
    return @{ Code = $code; Lines = $lines; Result = $script:LastSubmissionResult }
}

$subResult = $subRun.Result
$subLines = @($subRun.Lines)
$submissionId = if ($subResult -and $subResult.ContainsKey('submissionId')) { [string]$subResult['submissionId'] } else { '' }
$statusText = if ($subResult -and $subResult.ContainsKey('status')) { [string]$subResult['status'] } else { '' }

if ($subRun.Code -eq 2) {
    foreach ($line in $subLines) { Write-Host $line -ForegroundColor Yellow }
    $why = if ($subResult -and $subResult.ContainsKey('manualReason') -and $subResult['manualReason']) {
        [string]$subResult['manualReason']
    } else {
        'msstore channel unavailable'
    }
    Invoke-ManualFallback $why $true
}

if ($subRun.Code -ne 0) {
    $verdictLinesAfter = if (Test-SubmitPath $verdictFile) { @(Read-SubmitLines $verdictFile).Count } else { 0 }
    if ($verdictLinesAfter -le $verdictLinesBefore) {
        $refusalSlug = if ($subResult -and $subResult.ContainsKey('refusal') -and $subResult['refusal']) {
            [string]$subResult['refusal']
        } else {
            'store-refused'
        }
        $evRow = @{
            mode    = $(if ($refusalSlug -eq 'store-refused') { 'store-refused' } else { 'refused' })
            refusal = $refusalSlug
        }
        if ($submissionId) { $evRow['submissionId'] = $submissionId }
        Write-Verdict $evRow
    }
    $refusalLines = if ($subLines.Count -gt 0) { $subLines } else { @("canon Store-Submission.ps1 refused the run (exit $($subRun.Code))") }
    Stop-Refused $refusalLines
}

foreach ($line in $subLines) {
    if ($line -match 'listing path|replaced listing fields') { Write-Host $line }
}

if ($Commit) {
    Write-ReleaseLedgerPublish -Version $stamp -State 'submitted' -Ref $submissionId -Note "store-submission: committed $script:MsixVersionTag (listing path json-metadata, all 13 ReleaseNotes refreshed, read-back proved); status: $statusText"
    Write-Host "store-submission: COMMITTED $script:MsixVersionTag submission $submissionId; status: $statusText" -ForegroundColor Green
    Write-Host "the certification result and the published state are checked in step 6 of the checklist (Verify)"
    exit 0
}

# Prepare-only end (rule 22): print the draft's identity and the console address of the draft.
Write-Host "store-submission: DRAFT prepared - $script:MsixVersionTag submission $submissionId (PENDING COMMIT)" -ForegroundColor Green
Write-Host "the draft is not a dry run; nobody edits it in the console (rule 23 (f)); commit it with:"
Write-Host "  ./scripts/store/submit-submission.ps1 -Tag $Tag -Commit"
Write-Host "console address of the draft: https://partner.microsoft.com/dashboard/products/$StoreId"
Write-ReleaseLedgerPublish -Version $stamp -State 'pending' -Ref $submissionId -Note "store-submission: draft $submissionId of $script:MsixVersionTag prepared (listing path json-metadata, read-back proved), awaiting -Commit"
exit 0
