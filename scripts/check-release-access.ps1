<#
.SYNOPSIS
  Read-only upfront access, sign-in, key-expiry, and preflight check for desktop releases (D2HTML-0280).

.DESCRIPTION
  Verifies all required tools, credentials, expiry dates, git state, gate evidence, contract gate,
  and Store preflight BEFORE any one-way publishing step runs. Writes nothing and performs no
  mutating remote call. Ends with one CHECK-VERDICT line.

.PARAMETER Version
  Target release stamp (YY.MMDD.HHmm). Defaults to the newest untagged record in
  docs/release-notes.json, or the current timestamp when none is pending.

.PARAMETER Channels
  Channels to verify. Default: github, installer, winget, msstore.

.PARAMETER StoreCredentialExpiry
  Optional Store credential expiry date (yyyy-MM-dd). Also checks env:SZA_STORE_CREDENTIAL_EXPIRY
  and optional publishing/store/credential-expiry.json.

.PARAMETER AllowManualStore
  Treat an unavailable/expired Store CLI channel as a warning instead of a blocker.

.PARAMETER IncludeExtensionKeys
  Fail instead of warn when extension EDGE_API_KEY is expired.

.PARAMETER WarnDays
  Warn when a recorded credential expires within this many days. Default: 14.

.EXAMPLE
  ./scripts/check-release-access.ps1 -Version 26.1216.1800
#>
param(
    [string]$Version,
    [string[]]$Channels = @('github', 'installer', 'winget', 'msstore'),
    [string]$StoreCredentialExpiry,
    [switch]$AllowManualStore,
    [switch]$IncludeExtensionKeys,
    [int]$WarnDays = 14
)

$ErrorActionPreference = 'Stop'
$RepoRoot = Split-Path -Parent $PSScriptRoot
. (Join-Path $PSScriptRoot 'lib/verdict.ps1')
. (Join-Path $PSScriptRoot 'lib/release-access.ps1')

if (-not $Version) {
    $rnPath = Join-Path $RepoRoot 'docs/release-notes.json'
    if (Test-Path -LiteralPath $rnPath -PathType Leaf) {
        try {
            $rn = [IO.File]::ReadAllText($rnPath, [Text.Encoding]::UTF8) | ConvertFrom-Json
            if ($rn.releases -and $rn.releases.Count -gt 0) {
                $cand = [string]$rn.releases[0].version
                $hasTag = & git -C $RepoRoot rev-parse --verify --quiet "refs/tags/v$cand^{commit}" 2>$null
                if ($LASTEXITCODE -ne 0 -or -not $hasTag) { $Version = $cand }
            }
        } catch { }
    }
    if (-not $Version) {
        $now = Get-Date
        $Version = '{0}.{1:D2}{2:D2}.{3:D4}' -f [int]$now.ToString('yy'), [int]$now.ToString('MM'), [int]$now.ToString('dd'), [int]$now.ToString('HHmm')
    }
}

Write-Subject 'check-release-access' "version $Version, channels=$($Channels -join ',')"

$res = Invoke-ReleaseAccessCheck -RepoRoot $RepoRoot -Version $Version -Channels $Channels `
    -StoreCredentialExpiry $StoreCredentialExpiry -AllowManualStore:$AllowManualStore `
    -IncludeExtensionKeys:$IncludeExtensionKeys -WarnDays $WarnDays

foreach ($c in $res.Checks) {
    $color = switch ($c.Status) {
        'PASS'  { 'Green' }
        'WARN'  { 'Yellow' }
        'BLOCK' { 'Red' }
        default { 'Gray' }
    }
    Write-Host ("  [{0,-5}] {1,-24} {2}" -f $c.Status, $c.Name, $c.Message) -ForegroundColor $color
}

$verdictCode = switch ($res.ExitCode) {
    0 { 0 }
    3 { 3 }
    2 { 2 }
    default { 1 }
}
$detail = if ($res.Blockers.Count -gt 0) {
    "$($res.Blockers.Count) blocker(s)$(if ($res.Warnings.Count -gt 0) { ", $($res.Warnings.Count) warning(s)" })"
} elseif ($res.Warnings.Count -gt 0) {
    "$($res.Warnings.Count) warning(s)"
} else {
    "$($res.Checks.Count) check(s)"
}
Exit-Verdict 'check-release-access' $verdictCode $detail
