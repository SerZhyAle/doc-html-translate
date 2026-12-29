<#
.SYNOPSIS
  "Релиз" (release) - prints the complete, ordered release checklist. RUNS NOTHING.

.DESCRIPTION
  This is intentionally a checklist-only helper (see dev/RELEASE.md for the
  canonical definition). It performs ONLY read-only git/file inspection to fill
  in the current state - plus one read-only Store call, the preflight below - then
  prints every release step with the exact command to run by hand. It NEVER pushes
  a tag, submits to winget, uploads to the Store, or publishes the extension - so
  running it can never trigger a paid GitHub CI run or an external publish. You
  execute each step yourself.

  Its header carries the three verdicts the tag step takes as input: the gate evidence of the last
  scripts/check.ps1 run (the full default plan - the release tier included, never -Fast - every child passing, on HEAD's tree), the contract gate (scripts/contract-gate.ps1,
  read-only; FAIL or UNVERIFIED blocks) and the Store preflight (WINDOWS-STORE 0.4 section D, ticket
  E0132 Part 2: the sza plugin's shared tools/Store-Preflight.ps1, which can only issue
  `msstore submission get`). The preflight blocks on a pending submission, a package version not
  greater than the live one, a price that is not Free, or a state it cannot read; an unconfigured
  channel, a missing or expired credential or a refused token only make the Store step manual and
  never block. Exit code: 0 when all three allow the tag, 1 while any blocks it.

  Steps that cost money / are public are marked [PAID] / [PUBLIC].

.PARAMETER Version
  Optional version stamp (yy.MMdd.HHmm) to inline into the printed commands.
  Default: the suggested stamp computed from the current time. Anything that is not a real
  YY.MMDD.HHmm stamp stops the script with exit code 2 before the checklist prints.

.PARAMETER StoreCredentialExpiry
  Optional expiry date (yyyy-MM-dd) of the Store channel credential, from the owner's expiry list.
  The preflight treats an expired credential as an unavailable channel (the Store step is manual).
  Without it the expiry is not checked here; the preflight then relies on the token being refused.

.EXAMPLE
  ./scripts/release.ps1
#>
param(
    [string]$Version,
    [string]$StoreCredentialExpiry
)

$ErrorActionPreference = "Stop"
$script:ReleaseGateInputsHelper = Join-Path $PSScriptRoot "lib/gate-inputs.ps1"
# native-guard: loads helper library before the FileDO wrapper is loaded
if (Test-Path -LiteralPath $script:ReleaseGateInputsHelper) { . $script:ReleaseGateInputsHelper }
$script:ReleaseFileDoHelper = Join-Path $PSScriptRoot "lib/filedo-cli.ps1"
# native-guard: loads the FileDO wrapper library itself
if (Test-Path -LiteralPath $script:ReleaseFileDoHelper) { . $script:ReleaseFileDoHelper }

function Test-ReleasePath([string]$Path, [string]$Type = 'Any') {
    if (Get-Command Test-FileDoPath -ErrorAction SilentlyContinue) {
        try { return Test-FileDoPath -Path $Path -PathType $Type } catch { }
    }
    return Test-Path -LiteralPath $Path -PathType $Type # native-guard: fallback when the library is absent or filedo exists failed
}

function Read-ReleaseText([string]$Path) {
    if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) {
        try { return Read-FileDoText -Path $Path } catch { }
    }
    return [IO.File]::ReadAllText($Path, [Text.Encoding]::UTF8) # native-guard: fallback when the library is absent or filedo read-text failed
}

$script:ReleaseAccessHelper = Join-Path $PSScriptRoot "lib/release-access.ps1"
if (Test-ReleasePath -Path $script:ReleaseAccessHelper) { . $script:ReleaseAccessHelper }

function Get-GitValue([string[]]$GitArgs) {
    try {
        $out = & git @GitArgs 2>$null
        if ($LASTEXITCODE -ne 0) { return "" }
        return ($out | Out-String).Trim()
    } catch { return "" }
}

# ── read-only state ──────────────────────────────────────────
$branch   = Get-GitValue @("branch", "--show-current")
$dirty    = Get-GitValue @("status", "--porcelain")
$lastVer  = Get-GitValue @("describe", "--tags", "--abbrev=0", "--match", "v*")
$lastExt  = Get-GitValue @("describe", "--tags", "--abbrev=0", "--match", "ext-*-v*")

if (-not $Version) {
    $now = Get-Date
    $Version = "{0}.{1:D2}{2:D2}.{3:D4}" -f [int]$now.ToString('yy'), [int]$now.ToString('MM'), [int]$now.ToString('dd'), [int]$now.ToString('HHmm')
}
# The stamp becomes the tag, the file version and the winget version; release.yml rejects any
# other shape, so a malformed one would only surface after the tag is pushed.
if (-not ($Version -match '^\d{2}\.(\d{2})(\d{2})\.(\d{2})(\d{2})$') -or
    [int]$Matches[1] -lt 1 -or [int]$Matches[1] -gt 12 -or [int]$Matches[2] -lt 1 -or [int]$Matches[2] -gt 31 -or
    [int]$Matches[3] -gt 23 -or [int]$Matches[4] -gt 59) {
    Write-Host "-Version '$Version' is not a YY.MMDD.HHmm stamp (e.g. 26.0715.2003)" -ForegroundColor Red
    exit 2
}
$tag = "v$Version"

# ── gate evidence (BUILD-EVIDENCE) ───────────────────────────
# CI rebuilds the release binaries from the tag and runs no tests, so the only thing binding
# them to a tested state is this: the last scripts/check.ps1 run passed on exactly the tree
# HEAD holds (the tree hash, not the commit - build-local commits after the gate ran), with the
# full default plan, every child at PASS or PASS WITH ADVISORIES.
#
# The one path allowed to differ between the gated tree and HEAD's is the build log
# scripts/build-local.ps1 appends after its commit (it needs the commit's hash, so it cannot exist
# before the gate): an append-only ledger no check reads for content.
$postGatePaths = @('dev/COMMIT_LOG.md')

# The full plan, from the placement record rather than from the evidence's own say-so: every
# check recorded as class gate for runner scripts/check.ps1 (tests/placement_test.go holds
# check.ps1's default plan equal to this set).
function Get-GatePlan {
    $recs = @((Read-ReleaseText 'configs/check-placement.jsonl') -split '\r?\n' |
        Where-Object { $_.Trim() } | ForEach-Object { $_ | ConvertFrom-Json })
    return @($recs | Where-Object { $_.class -eq 'gate' -and $_.runner -eq 'scripts/check.ps1' } | ForEach-Object check | Sort-Object)
}
function ConvertTo-PlanEntry([string]$p) { ($p -replace '\\', '/') -replace '^\./', '' }

$headTree = Get-GitValue @("rev-parse", "HEAD^{tree}")
$evidencePath = "temp/logs/gate-evidence.json"
$gateOk = $false
if (Test-ReleasePath -Path $evidencePath) {
    try {
        $ev = (Read-ReleaseText $evidencePath) | ConvertFrom-Json
        $fullPlan = Get-GatePlan
        $ranPlan = @($ev.plan | ForEach-Object { ConvertTo-PlanEntry $_ } | Sort-Object)
        $missing = @($fullPlan | Where-Object { $_ -notin $ranPlan })
        $extra = @($ranPlan | Where-Object { $_ -notin $fullPlan })
        $badChildren = @($ev.children | Where-Object { $_.code -notin 0, 3 })
        $treeDiff = @()
        if ($ev.tree -and $headTree -and $ev.tree -ne $headTree) {
            $treeDiff = @(Get-GitValue @("diff-tree", "-r", "--name-only", $ev.tree, $headTree) -split "`n" | ForEach-Object { $_.Trim() } | Where-Object { $_ })
        }
        $reusedChildren = @($ev.children | Where-Object { $_.PSObject.Properties['reused'] -and [bool]$_.reused })
        $corpusReusedChildren = @($ev.children | Where-Object { $_.PSObject.Properties['corpusReused'] -and [bool]$_.corpusReused })
        $combinedProblem = $null
        if ($reusedChildren.Count -gt 0 -or $corpusReusedChildren.Count -gt 0 -or ($ev.PSObject.Properties['combined'] -and [bool]$ev.combined)) {
            if (-not (Get-Command Get-GateChildInputHash -ErrorAction SilentlyContinue)) {
                $combinedProblem = 'scripts/lib/gate-inputs.ps1 is missing, so reused child input hashes cannot be verified'
            } elseif (-not $headTree) {
                $combinedProblem = 'HEAD tree hash is unavailable, so reused child input hashes cannot be verified'
            } else {
                $repoRootHere = (Get-Location).Path
                $headEntries = Get-TreeFileEntries $headTree
                if ($null -eq $headEntries) {
                    $combinedProblem = 'could not list HEAD tree blobs to verify reused child input hashes'
                } else {
                    foreach ($rc in $reusedChildren) {
                        $rcScript = if ($rc.PSObject.Properties['script'] -and $rc.script) { ConvertTo-NormalizedGatePath ([string]$rc.script) } else { '' }
                        $rcHash = if ($rc.PSObject.Properties['inputHash']) { [string]$rc.inputHash } else { '' }
                        $rcAt = if ($rc.PSObject.Properties['ranAt']) { [string]$rc.ranAt } else { '' }
                        $rcTree = if ($rc.PSObject.Properties['ranTree']) { [string]$rc.ranTree } else { '' }
                        if (-not $rcScript -or -not $rcHash -or -not $rcAt -or -not $rcTree) {
                            $combinedProblem = "reused child '$($rc.name)' is missing inputHash or provenance (ranAt/ranTree)"
                            break
                        }
                        if (-not (Test-GateChildReusable $rcScript)) {
                            $combinedProblem = "child '$($rc.name)' is not reusable and must run fresh"
                            break
                        }
                        $expectedHash = Get-GateChildInputHash $rcScript $headEntries $repoRootHere
                        if ($rcHash -ne $expectedHash) {
                            $combinedProblem = "reused child '$($rc.name)' input hash differs from HEAD; re-run scripts/build-local.ps1 -Release -Rerun"
                            break
                        }
                    }
                    if (-not $combinedProblem) {
                        foreach ($cc in $corpusReusedChildren) {
                            $ccScript = if ($cc.PSObject.Properties['script'] -and $cc.script) { ConvertTo-NormalizedGatePath ([string]$cc.script) } else { '' }
                            $ccOk = ($cc.PSObject.Properties['corpusPassed'] -and [bool]$cc.corpusPassed)
                            $ccHash = if ($cc.PSObject.Properties['corpusInputHash']) { [string]$cc.corpusInputHash } else { '' }
                            $ccAt = if ($cc.PSObject.Properties['corpusRanAt']) { [string]$cc.corpusRanAt } else { '' }
                            $ccTree = if ($cc.PSObject.Properties['corpusRanTree']) { [string]$cc.corpusRanTree } else { '' }
                            if ($ccScript -ne 'scripts/test.ps1' -or -not $ccOk -or -not $ccHash -or -not $ccAt -or -not $ccTree) {
                                $combinedProblem = "reused corpus pass on '$($cc.name)' is missing corpusPassed/corpusInputHash/provenance"
                                break
                            }
                            $expectedCorpus = Get-CorpusInputHash $headEntries $repoRootHere
                            if ($ccHash -ne $expectedCorpus) {
                                $combinedProblem = "reused corpus pass input hash differs from HEAD; re-run scripts/build-local.ps1 -Release -Rerun"
                                break
                            }
                        }
                    }
                }
            }
        }
        if ($ev.code -notin 0, 3) {
            $gateLine = "BLOCKED - the last gate did not pass: $($ev.verdict) ($($ev.time))"
        } elseif ($fullPlan.Count -eq 0) {
            $gateLine = "BLOCKED - configs/check-placement.jsonl records no gate check for scripts/check.ps1, so the full plan is unknown"
        } elseif ($missing -or $extra -or @($ev.children).Count -ne $fullPlan.Count) {
            $gateLine = "BLOCKED - the last gate ran a partial plan ($(@($ev.children).Count) child check(s)$(if ($missing) { '; missing ' + ($missing -join ', ') })$(if ($extra) { '; not in the gate ' + ($extra -join ', ') })); run scripts/build-local.ps1 -Release (the full gate: no -Plan, no -Fast)"
        } elseif ($badChildren) {
            $gateLine = "BLOCKED - a gate child did not pass: $(($badChildren | ForEach-Object verdict) -join '; ')"
        } elseif (@($ev.children | Where-Object { $_.notApplicable }).Count -gt 0) {
            # CHECK-VERDICT 10A: NOT APPLICABLE is exit 0 because the caller switched the work off. For a
            # release that is a check that proved nothing, so it never unlocks the tag step.
            $gateLine = "BLOCKED - a gate child was switched off (NOT APPLICABLE): $((@($ev.children | Where-Object { $_.notApplicable }) | ForEach-Object name) -join ', '); run it for real before the tag"
        } elseif (-not $ev.tree) {
            $gateLine = "BLOCKED - the last gate recorded no tree$(if ($ev.treeBefore -ne $ev.treeAfter) { ' (the working tree changed while it ran)' }); re-run scripts/build-local.ps1 -Release"
        } elseif ($ev.tree -ne $headTree -and (-not $treeDiff -or @($treeDiff | Where-Object { $_ -notin $postGatePaths }))) {
            $gateLine = "BLOCKED - the last passing gate ran on tree $($ev.tree), HEAD is tree $headTree$(if ($treeDiff) { " (differs in $(@($treeDiff).Count) path(s))" }); re-run scripts/build-local.ps1 -Release -Rerun"
        } elseif ($combinedProblem) {
            $gateLine = "BLOCKED - $combinedProblem"
        } elseif ($dirty) {
            $gateLine = "BLOCKED - the gate matches HEAD, but the working tree has changes the tag would not contain"
        } else {
            $gateOk = $true
            $durNote = if ($ev.PSObject.Properties['durationSec'] -and $null -ne $ev.durationSec) { ", $($ev.durationSec) s" } else { '' }
            $combNote = if ($reusedChildren.Count -gt 0 -or $corpusReusedChildren.Count -gt 0) {
                $ranN = if ($ev.PSObject.Properties['ranCount']) { $ev.ranCount } else { @($ev.children).Count - $reusedChildren.Count }
                "combined: $ranN rerun, $($reusedChildren.Count) reused$(if ($corpusReusedChildren.Count -gt 0) { ', corpus reused' }); "
            } else { '' }
            $gateLine = if ($ev.tree -eq $headTree) { "$($ev.verdict) on tree $headTree = HEAD ($combNote$($ev.time)$durNote)" }
                        else { "$($ev.verdict) on tree $($ev.tree) = HEAD but for $($treeDiff -join ', ') ($combNote$($ev.time)$durNote)" }
        }
    } catch {
        $gateLine = "BLOCKED - $evidencePath is unreadable: $($_.Exception.Message)"
    }
} else {
    $gateLine = "BLOCKED - no gate evidence ($evidencePath); run scripts/build-local.ps1 -Release first (a -Fast run writes none)"
}

# ── contract gate (CONTRACTS section 6) ──────────────────────
# Read-only: scripts/contract-gate.ps1 reads dev/contracts/ and the catalog's registry. PASS and
# WARN let the tag step go (a WARN names what to re-verify); FAIL blocks it, and so does UNVERIFIED -
# an unreachable catalog proves nothing, and a release is cut on the machine that has it.
$contractOk = $false
$pwsh = if (Get-Command Get-FileDoProcessPath -ErrorAction SilentlyContinue) { Get-FileDoProcessPath -ProcessId $PID } else { (Get-Process -Id $PID).Path }
$gateOut = @(& $pwsh -NoProfile -File "$PSScriptRoot/contract-gate.ps1" *>&1 | ForEach-Object { "$_" })
$gateCode = $LASTEXITCODE
$gateLast = @($gateOut | Where-Object { $_ -match '^contract-gate: (PASS|FAIL|COULD NOT VERIFY)' }) | Select-Object -Last 1
$contractWord = switch ($gateCode) { 0 { 'PASS' } 3 { 'WARN' } 2 { 'UNVERIFIED' } default { 'FAIL' } }
$contractFindings = @($gateOut | Where-Object { $_ -match '^\s+(FAIL|WARN)\s' } | ForEach-Object { $_.Trim() })
if ($gateCode -in 0, 3) {
    $contractOk = $true
    $contractLine = "$contractWord - $gateLast"
} else {
    $contractLine = "BLOCKED ($contractWord) - $(if ($gateLast) { $gateLast } else { "contract-gate exited $gateCode" })"
}

# ── Store preflight (WINDOWS-STORE 0.4 section D, ticket E0132 Part 2) ───────
# The sza plugin's shared read-only preflight. The only Store call it can make is `msstore submission
# get <Store ID>`; this script makes no msstore call of its own and writes nothing to the Store. It
# reads the Store ID from publishing/msix/identity.json. Exit 0: the checks passed. Exit 1 blocks the tag step: a
# pending submission, a package version not greater than the live one, a price that is not Free, or a
# state it cannot read. Exit 2 does not: the channel is unconfigured, the credential is missing or
# expired or the token is refused - the Store step stays manual and the release goes on (rule 21). The
# candidate is the MSIX version of the stamp, mapped as publishing/msix/build-msix.ps1 maps it
# (YY . MMDD . HHmm . 0); change both together.
function Find-StorePreflight {
    $roots = @($env:CLAUDE_PLUGIN_ROOT)
    $record = Join-Path $HOME '.claude/plugins/installed_plugins.json'
    if (Test-ReleasePath -Path $record) {
        try {
            $roots += @((Read-ReleaseText $record | ConvertFrom-Json).plugins.'sza@sza-unified-rules' | ForEach-Object { $_.installPath })
        } catch {
            Write-Verbose "plugin record unreadable, so no preflight tool: $($_.Exception.Message)"
        }
    }
    foreach ($root in $roots) {
        if (-not $root) { continue }
        $tool = Join-Path $root 'tools/Store-Preflight.ps1'
        if (Test-ReleasePath -Path $tool) { return $tool }
    }
    return $null
}

$storeOk = $true
$storeColor = 'Yellow'
$storeWhy = ''
$sv = $Version.Split('.')
$msixVersion = '{0}.{1}.{2}.0' -f [int]$sv[0], [int]$sv[1], [int]$sv[2]
$storeTool = Find-StorePreflight
$storeCode = $null
$storeEvidence = $null
if ($storeTool) {
    $storeArgs = @('-NoProfile', '-File', $storeTool, '-ProductName', 'Doc-HTML-Translate',
        '-IdentityFile', (Join-Path (Split-Path -Parent $PSScriptRoot) 'publishing/msix/identity.json'),
        '-PackageVersion', $msixVersion, '-Json')
    if ($StoreCredentialExpiry) { $storeArgs += @('-CredentialExpiry', $StoreCredentialExpiry) }
    $storeOut = @(& $pwsh @storeArgs *>&1 | ForEach-Object { "$_" })
    $storeCode = $LASTEXITCODE
    $storeJsonLine = @($storeOut | Where-Object { $_ -match '^\{.*\}$' }) | Select-Object -Last 1
    if ($storeJsonLine) {
        try { $storeEvidence = $storeJsonLine | ConvertFrom-Json } catch { $storeEvidence = $null }
    }
}
# The evidence line carries only the preflight's fixed vocabulary - no identifier, no credential, no address (rule 26).
$storeAt = if ($storeEvidence -and $storeEvidence.checkedAt) { ([datetime]$storeEvidence.checkedAt).ToString('yyyy-MM-dd HH:mm') } else { Get-Date -Format 'yyyy-MM-dd HH:mm' }
$storeMode = if ($storeEvidence -and $storeEvidence.mode) { ([string]$storeEvidence.mode) -replace '[^A-Za-z-]', '' } elseif ($storeTool) { 'no-verdict' } else { 'not-run' }
$storeSlug = if ($storeEvidence -and $storeEvidence.refusal) { ([string]$storeEvidence.refusal) -replace '[^A-Za-z-]', '' } else { '' }
$storeDetail = ''
if ($storeEvidence -and $storeEvidence.submission) { $storeDetail += "; submission $(([string]$storeEvidence.submission) -replace '[^A-Za-z-]', '')" }
if ($storeEvidence -and $storeEvidence.pricing) { $storeDetail += "; price $(([string]$storeEvidence.pricing) -replace '[^A-Za-z-]', '')" }
$storeRefusals = @{
    'pending-submission'  = 'a submission is already pending or not published'
    'version-not-greater' = "package version $msixVersion is not greater than the live one"
    'pricing'             = 'the price is not confirmed Free'
    'mandatory-update'    = 'a live package carries a mandatory update'
    'no-live-submission'  = 'the product has no live submission'
    'state-unreadable'    = 'the submission state could not be read'
    'identity-file'       = 'publishing/msix/identity.json is missing or unusable'
    'mixed-edit'          = 'a channel-created submission is still open'
}
if (-not $storeTool) {
    $storeLine = 'MANUAL - the shared Store preflight (sza plugin, tools/Store-Preflight.ps1) was not found here; the Store step is manual and the release goes on'
} elseif ($storeCode -eq 0) {
    $storeColor = 'Green'
    $storeLine = "PASS - last published submission, no pending one, price Free, package $msixVersion above every live version ($storeAt)"
} elseif ($storeCode -eq 2) {
    $storeLine = "MANUAL - the Store channel is unavailable (CLI missing or unconfigured, credential missing or expired, or token refused); the Store step is manual and the release goes on ($storeAt)"
} else {
    $storeOk = $false
    $storeColor = 'Red'
    $reason = if ($storeSlug -and $storeRefusals.ContainsKey($storeSlug)) { $storeRefusals[$storeSlug] } elseif ($storeSlug) { "refused ($storeSlug)" } else { "the preflight gave no readable verdict (exit $storeCode)" }
    $storeLine = "BLOCKED - $reason ($storeAt)"
    $storeWhy = 'fix what the line names and re-run (an extension-only release pushes no v* tag and is not held by it).'
}

$extVer = ""
$extPkg = "extension/package.json"
if (Test-ReleasePath -Path $extPkg) {
    try { $extVer = (Read-ReleaseText $extPkg | ConvertFrom-Json).version } catch { $extVer = "" }
}

# ── early warning: latest idle slow-check record (informational, never blocks) ──
$idlePath = "temp/logs/idle-check-latest.json"
$idleColor = 'DarkGray'
$idleLine = '(no idle slow-check record yet - register via ./scripts/register-idle-check-task.ps1)'
if (Test-ReleasePath -Path $idlePath) {
    try {
        $iw = (Read-ReleaseText $idlePath) | ConvertFrom-Json
        $iwTreeNote = if ($iw.tree -and $headTree -and $iw.tree -eq $headTree) { 'matches HEAD' } elseif ($iw.tree) { "tree $($iw.tree.Substring(0, [Math]::Min(8, $iw.tree.Length)))" } else { 'tree moved' }
        $iwDur = if ($iw.PSObject.Properties['durationSec'] -and $null -ne $iw.durationSec) { ", $($iw.durationSec) s" } else { '' }
        $iwTicket = if ($iw.PSObject.Properties['ticketId'] -and $iw.ticketId) { "; ticket $($iw.ticketId)" } else { '' }
        if ($iw.code -in 0, 3) {
            $idleColor = 'Green'
            $idleLine = "$($iw.verdict) ($($iw.time)$iwDur; $iwTreeNote)"
        } elseif ($iw.code -eq 1) {
            $idleColor = 'Red'
            $idleLine = "$($iw.verdict) ($($iw.time)$iwDur; $iwTreeNote$iwTicket)"
        } else {
            $idleColor = 'Yellow'
            $idleLine = "$($iw.verdict) ($($iw.time)$iwDur; $iwTreeNote)"
        }
    } catch {
        $idleColor = 'Yellow'
        $idleLine = "unreadable ($idlePath): $($_.Exception.Message)"
    }
}

# ── recorded credential expiries (informational; checked before publish in publish-release.ps1) ──
$expiryColor = 'DarkGray'
$expiryLine = '(helper scripts/lib/release-access.ps1 not present)'
if (Get-Command Get-RecordedCredentialExpiries -ErrorAction SilentlyContinue) {
    $expRecs = Get-RecordedCredentialExpiries -RepoRoot (Split-Path -Parent $PSScriptRoot) -StoreCredentialExpiry $StoreCredentialExpiry
    $parts = @()
    $hasExpired = $false
    $hasWarn = $false
    foreach ($r in $expRecs) {
        if ($r.Status -eq 'expired' -or $r.Status -eq 'invalid') { $hasExpired = $true }
        elseif ($r.Status -eq 'expiring-soon') { $hasWarn = $true }
        if ($r.Expires) {
            $parts += "$($r.Name)=$($r.Expires) ($($r.Status))"
        } elseif ($r.Name -eq 'MSSTORE_CREDENTIAL') {
            $parts += "$($r.Name)=unrecorded"
        } else {
            $parts += "$($r.Name)=$($r.Status)"
        }
    }
    $expiryLine = $parts -join '; '
    $expiryColor = if ($hasExpired) { 'Red' } elseif ($hasWarn) { 'Yellow' } else { 'Green' }
}

# ── report ───────────────────────────────────────────────────
Write-Host ""
Write-Host "================ RELEASE CHECKLIST (nothing is executed) ================" -ForegroundColor Cyan
Write-Host ""
Write-Host "  branch          : $branch"
Write-Host ("  working tree    : {0}" -f $(if ($dirty) { "DIRTY - commit/clean first (run scripts/build-local.ps1 -Release)" } else { "clean" }))
Write-Host "  last app tag    : $(if ($lastVer) { $lastVer } else { '(none)' })"
Write-Host "  last ext tag    : $(if ($lastExt) { $lastExt } else { '(none)' })"
Write-Host "  app version now : $Version   ->  tag $tag"
Write-Host "  ext version now : $(if ($extVer) { $extVer } else { '(unknown)' })   (bump via: cd extension; npm run version:bump)"
Write-Host ("  gate evidence   : " + $gateLine) -ForegroundColor $(if ($gateOk) { 'Green' } else { 'Red' })
if (-not $gateOk) {
    Write-Host "                    Do NOT push the tag in step 2 until this line is green." -ForegroundColor Red
}
Write-Host ("  contract gate   : " + $contractLine) -ForegroundColor $(if ($gateCode -eq 0) { 'Green' } elseif ($contractOk) { 'Yellow' } else { 'Red' })
foreach ($f in $contractFindings) { Write-Host "                    $f" -ForegroundColor $(if ($f.StartsWith('FAIL')) { 'Red' } else { 'Yellow' }) }
if (-not $contractOk) {
    $why = if ($contractWord -eq 'UNVERIFIED') { 'run the release where the contracts catalog is reachable (AGENTS.md names it)' } else { 'fix what scripts/contract-gate.ps1 names, in the catalog first' }
    Write-Host "                    Do NOT push the tag in step 2: $why." -ForegroundColor Red
}
Write-Host ("  store preflight : " + $storeLine) -ForegroundColor $storeColor
if (-not $storeOk) {
    Write-Host "                    Do NOT push the v* tag in step 2: $storeWhy" -ForegroundColor Red
}
Write-Host ("  early warning   : " + $idleLine) -ForegroundColor $idleColor
Write-Host ("  key expiry      : " + $expiryLine) -ForegroundColor $expiryColor
Write-Host ""
Write-Host "  Legend: [PAID] uses paid GitHub Actions minutes   [PUBLIC] publishes to a store/index" -ForegroundColor DarkGray
Write-Host ""

function Step([string]$n, [string]$title) { Write-Host "[$n] $title" -ForegroundColor Yellow }
function Cmd([string]$c)                  { Write-Host "      $c" -ForegroundColor Gray }
function Note([string]$c)                 { Write-Host "      - $c" -ForegroundColor DarkGray }

Step "0" "Prepare - versions, docs, release notes, store decks, help screenshots (both editions together, free)"
Note "Do ALL preparation edits BEFORE running the full gate, so the full gate runs ONCE on the finished tree (D2HTML-0279)."
Note "Update README.md, site/docs*.html, site/index.html, site/extension.html, extension/store/LISTING.md, extension/README.md, dev/CHANGELOG.md, all 13 publishing/store/listing/*.txt decks."
Note "Add one unified release record in docs/release-notes.json (covering desktop + extension together when ready)."
Note "If extension changes ship in this release too, record extension.version in this same pass:"
Cmd  "node extension/build.mjs record-version"
Note "If GUI window inputs changed, regenerate help screenshots and run owed RELEASE UI checks now:"
Cmd  "node tools/helpgen/generate.mjs; node tools/helpgen/generate.mjs --check"
Cmd  "./scripts/release-notes.ps1 -Render"
Write-Host ""

Step "1" "Final build & ONE full gate (last, on the finished tree, local commit, free)"
Note "Runs both builds + the full gate (desktop and extension suites together) ONCE on the finished tree, then commits:"
Cmd  "./scripts/build-local.ps1 -Release -Message ""docs: release $Version"""
Note "If the full gate turns red: fix the defect(s), then repeat ONLY failed/changed checks (unchanged passes are reused; time recorded in temp/logs/gate-history.jsonl):"
Cmd  "./scripts/build-local.ps1 -Release -Rerun -Message ""docs: release $Version"""
Note "Optional real-install smoke test of the Store package:"
Cmd  "./publishing/msix/build-msix.ps1 -SelfSign"
Write-Host ""

Step "2-4,6 (one command)" "Desktop release chain (D2HTML-0280: access check -> tag -> GitHub -> installer -> Store -> winget -> ledger)"
Note "Preview the access/key-expiry checks and step plan (changes nothing):"
Cmd  "./scripts/publish-release.ps1 -Version $Version -DryRun"
Note "After the owner's release word, run the whole desktop chain in one resumable command (or ./a.ps1 rp -Version $Version -Publish):"
Cmd  "./scripts/publish-release.ps1 -Version $Version -Publish"
Write-Host ""

Step "2" "GitHub Release - app binaries  [PAID]"
Note "Precondition: the 'gate evidence' line above is green (the tag's tree is the tree the gate passed on),"
Note "and the 'contract gate' line is PASS or WARN - never FAIL, never UNVERIFIED."
Note "Pushing a v* tag triggers .github/workflows/release.yml (builds exes + GitHub Release)."
Cmd  "git tag -a $tag -m ""Release $tag"""
Cmd  "git push origin $tag"
Cmd  "gh run watch   # or: gh release view $tag --json assets"
Note "Then prove the shipped exes carry the tag's stamp (free, local):"
Cmd  "gh release download $tag -p ""*.exe"" -D temp/release-$Version"
Cmd  "`$exes = filedo list ""temp/release-$Version"" --name ""*.exe"" --depth 1 --json nohist | ConvertFrom-Json; ./scripts/verify-exe-version.ps1 -Path @(`$exes.data.files | ForEach-Object { Join-Path `$exes.data.root `$_.path }) -Expect $Version"
Note "Without FileDO: ./scripts/verify-exe-version.ps1 -Path (Get-ChildItem temp/release-$Version/*.exe).FullName -Expect $Version"
Note "Attach the universal installer (CI does not build it): build locally from the tag, then upload."
Note "-Tag takes the version from the tag and refuses unless HEAD is $tag and the tree is clean:"
Cmd  "./scripts/build-installer.ps1 -Tag $tag"
Note "Before installer upload, run the SIBLING-INVOCATION section 4 upgrade/read/uninstall case on the leased test profile (dev/RELEASE.md)."
Cmd  "./scripts/check-sibling-install-record.ps1 -Exe <installed-cli-absolute-path> -Channel installer -Version $Version"
Cmd  "./scripts/check-sibling-install-record.ps1 -Absent   # after uninstall"
Cmd  "`$setupName = ""doc-html-translate-setup-$Version.exe""; `$setupHash = (filedo hash ""dist/`$setupName"" --json nohist | ConvertFrom-Json).data.hash.ToUpperInvariant(); ""`$setupHash  `$setupName"" | Set-Content -LiteralPath ""dist/`$setupName.sha256"" -Encoding ascii"
Note "Without FileDO: replace the hash call with (Get-FileHash -Algorithm SHA256 -LiteralPath ""dist/`$setupName"").Hash"
Cmd  "gh release upload $tag ""dist/doc-html-translate-setup-$Version.exe"" ""dist/doc-html-translate-setup-$Version.exe.sha256"""
Cmd  "./scripts/release-ledger.ps1 publish -Key github -Version $Version -State live -Ref $tag -Url https://github.com/SerZhyAle/doc-html-translate/releases/tag/$tag"
Cmd  "./scripts/release-ledger.ps1 confirm -Key installer -Version $Version -State live -Ref $tag -Url https://github.com/SerZhyAle/doc-html-translate/releases/tag/$tag"
Write-Host ""

Step "3" "winget (Microsoft community index)  [PUBLIC]"
Note "Needs the GitHub Release from step 2 to exist (stable URL + SHA256)."
Note "Before validate/install, re-stamp all 15 flat publishing/winget/*.yaml files: PackageVersion in every file; InstallerUrl and InstallerSha256 in the installer file; ReleaseNotesUrl in the default locale."
Cmd  "gh release download $tag -p ""doc-html-translate-$Version-windows-x64.zip"" -D temp/release-$Version"
Cmd  "filedo hash ""temp/release-$Version/doc-html-translate-$Version-windows-x64.zip"" --json nohist   # use data.hash (uppercase) as InstallerSha256"
Note "Without FileDO: Get-FileHash temp/release-$Version/doc-html-translate-$Version-windows-x64.zip -Algorithm SHA256"
Cmd  "winget validate --manifest winget"
Note "ALWAYS local-install-test the manifest first (downloads the zip, verifies SHA256 - the best gate):"
Cmd  "winget install --manifest winget   # one-time: winget settings --enable LocalManifestFiles"
Note "On a separate leased profile, convert a small TXT without opening the browser to exercise WinGet first start (dev/RELEASE.md)."
Cmd  "./scripts/check-sibling-install-record.ps1 -Exe <winget-package-cli-absolute-path> -Channel winget -Version $Version"
Cmd  "wingetcreate update SerZhyAle.DocHtmlTranslate --version $Version ``"
Cmd  "  --urls https://github.com/SerZhyAle/doc-html-translate/releases/download/$tag/doc-html-translate-$Version-windows-x64.zip ``"
Cmd  "  --submit"
Note "To ALSO change description/tags: edit publishing/winget/ then 'wingetcreate submit publishing/winget' (update copies old metadata forward)."
Note "Then sign the CLA on the PR if prompted: gh pr comment <PR#> --repo microsoft/winget-pkgs --body ""@microsoft-github-policy-service agree"""
Note "Replace the empty auto-generated PR body (wingetcreate leaves an unchecked template):"
Cmd  "gh pr edit <PR#> --repo microsoft/winget-pkgs --body-file <notes>   # version, release URL, 'SHA256 verified via winget install', tick the checklist"
Cmd  "./scripts/release-ledger.ps1 publish -Key winget -Version $Version -State submitted -Ref PR#<PR#>"
Note "Details: docs/how-i-posted-this-project-to-winget.md"
Write-Host ""

Step "4" "Windows Store - submission  [PUBLIC]"
Note "The agent-run Store submission channel (ticket E0156, WINDOWS-STORE section D, rules 22 to 26). The commit into certification is"
Note "the owner's standing pre-authorization of 2026-11-17 - the one outward act it covers; the tag, winget, Chrome and Edge steps keep their own confirmations."
Note "It refuses unless the store preflight passes in the SAME run and HEAD is $tag with a clean tree (the unsigned package is built from the tag inside it);"
Note "it refreshes the 13 ReleaseNotes from publishing/store/listing/*.txt (refresh the decks in step 1 first: en, ru, uk authored, the other ten machine-translated,"
Note "the rule-16 accumulated What's new, folded to 1500, all 13 in the same edit), proves the draft read-back, commits behind -Commit, and records the evidence."
Cmd  "./scripts/store/submit-submission.ps1 -Tag $tag -Commit"
Cmd  "./scripts/store/submit-submission.ps1 -Tag $tag -Commit -CredentialExpiry yyyy-MM-dd   # with the expiry from the owner's expiry list"
Note "Prepare only, no commit: the same command without -Commit leaves the draft in the Store and prints its identity and the console address."
Note "Channel unavailable (CLI missing or unconfigured, credential missing or expired, token refused) -> exit 2, the manual path: the package and the listing"
Note "import folder are built for a hand upload in Partner Center and the release goes on."
Note "Every run appends to dev/release-verdicts/<msixVersion>.store-submission.jsonl (rule 26) and records a publish event in the release ledger (dev/releases/), no account identifiers or secrets."
Note "The header's 'store preflight' line stays the read-only check before the tag; nothing is written to the Store before the tag is pushed."
Note "Details: publishing/msix/README.md, scripts/store/submit-submission.ps1 (its preflight is still the canon's shared tool: the step re-runs it, never edits it)."
Write-Host ""

Step "5" "Chrome / Edge extension  [PAID] [PUBLIC]"
Note "Chrome and Edge publish INDEPENDENTLY: separate tags, separate runs. The build stamps the version its tag names and stops on any other."
Note "When prepared together with desktop in Step 0, extension.version is already recorded and tested by the single Step 1 gate - push the store tags directly."
Note "For an extension-only release, run 'node extension/build.mjs record-version' in Step 0 and Step 1 first."
Note "Chrome -> ext-cws-v<version> (publish-cws.yml); Edge -> ext-edge-v<version> (publish-edge.yml)."
Cmd  "git tag ext-cws-v<version>; git push origin ext-cws-v<version>    # Chrome only"
Cmd  "git tag ext-edge-v<version>; git push origin ext-edge-v<version>  # Edge only"
Cmd  "./scripts/release-notes.ps1 -Render    # updates the site once both store tags exist"
Cmd  "./scripts/release-ledger.ps1 publish -Key chrome -Version <version> -State submitted -Ref ext-cws-v<version>"
Cmd  "./scripts/release-ledger.ps1 publish -Key edge -Version <version> -State submitted -Ref ext-edge-v<version>"
Note "Details: extension/PUBLISHING.md"
Write-Host ""

Step "6" "Verify"
Cmd  "gh release view $tag --json assets"
Cmd  "winget search SerZhyAle.DocHtmlTranslate   # appears ~30-60 min after winget PR merge"
Cmd  "./scripts/release-ledger.ps1 probe         # read-only channel probe; updates dev/releases/RELEASES.md"
Note "Confirm Store listing updated and extension live in the Chrome/Edge dashboards."
Note "Once per release, after the site is live - never per edit - tell search engines the sitemap changed:"
Note "resubmit https://serzhyale.github.io/doc-html-translate/sitemap.xml in Google Search Console and Bing Webmaster Tools."
Write-Host ""
Write-Host "========================================================================" -ForegroundColor Cyan
Write-Host "Nothing above was executed. Copy a command to run it. Full doc: dev/RELEASE.md" -ForegroundColor Green

# Exit 1 while the tag step is blocked (gate evidence not green, the contract gate at FAIL or
# UNVERIFIED, or the Store preflight refusing), so a caller reading the exit code cannot mistake a
# blocked checklist for a ready one; 0 when all three lines allow the tag. The read-only git probes
# above leave their own codes behind.
if ($gateOk -and $contractOk -and $storeOk) { exit 0 }
exit 1
