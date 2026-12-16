<#
.SYNOPSIS
  One-command resumable desktop release-publish chain (D2HTML-0280).

.DESCRIPTION
  Runs upfront read-only access, key-expiry, sign-in, gate-evidence, contract-gate, and Store
  preflight checks, then carries an approved desktop release from tag push through GitHub Release,
  executable/zip verification, universal installer, Microsoft Store submission, winget PR, and
  release ledger probe.

  Safety default: without -Publish (or with -DryRun), prints the full access report and step plan
  and changes nothing. With -Publish, runs every remaining step in order and stops on the first
  failure with the exact reason. Rerunning with the same -Version resumes from the failed step and
  never repeats already published steps.

.PARAMETER Version
  Release stamp (YY.MMDD.HHmm). Defaults to the latest unfinished chain state (when -Resume is set),
  the newest untagged record in docs/release-notes.json, or the current timestamp.

.PARAMETER Publish
  Execute the one-way publishing steps. Without -Publish, runs in dry-run mode.

.PARAMETER DryRun
  Explicit dry-run mode (overrides -Publish if both are passed).

.PARAMETER Resume
  Resume the latest unfinished release state in temp/release-chain/ when -Version is omitted.

.PARAMETER Channels
  Desktop channels to publish. Default: github, installer, winget, msstore.

.PARAMETER StoreCredentialExpiry
  Optional Store credential expiry date (yyyy-MM-dd) from the owner's expiry list.

.PARAMETER AllowManualStore
  Continue with manual Store fallback if msstore CLI is unavailable or expired (exit 2).

.PARAMETER IncludeExtensionKeys
  Treat an expired extension EDGE_API_KEY as a blocker instead of a warning.

.PARAMETER WingetUseUpdate
  Use `wingetcreate update` instead of `wingetcreate submit <staging-dir>`.

.PARAMETER StateDir
  Optional override for chain state directory (default: temp/release-chain).

.PARAMETER WarnDays
  Warn when a recorded credential expires within this many days. Default: 14.

.EXAMPLE
  ./scripts/publish-release.ps1 -Version 26.1216.1800 -DryRun

.EXAMPLE
  ./scripts/publish-release.ps1 -Version 26.1216.1800 -Publish
#>
param(
    [string]$Version,
    [switch]$Publish,
    [switch]$DryRun,
    [switch]$Resume,
    [string[]]$Channels = @('github', 'installer', 'winget', 'msstore'),
    [string]$StoreCredentialExpiry,
    [switch]$AllowManualStore,
    [switch]$IncludeExtensionKeys,
    [switch]$WingetUseUpdate,
    [string]$StateDir,
    [int]$WarnDays = 14
)

$ErrorActionPreference = 'Stop'
$RepoRoot = Split-Path -Parent $PSScriptRoot
. (Join-Path $PSScriptRoot 'lib/release-chain.ps1')

$res = Invoke-ReleasePublishChain -RepoRoot $RepoRoot -Version $Version -Publish:$Publish `
    -DryRun:$DryRun -Resume:$Resume -Channels $Channels `
    -StoreCredentialExpiry $StoreCredentialExpiry -AllowManualStore:$AllowManualStore `
    -IncludeExtensionKeys:$IncludeExtensionKeys -WingetUseUpdate:$WingetUseUpdate `
    -StateDir $StateDir -WarnDays $WarnDays

exit $res.ExitCode
