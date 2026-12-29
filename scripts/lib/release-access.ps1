<#
.SYNOPSIS
  Read-only access, key-expiry, sign-in, and preflight checks for desktop releases (D2HTML-0280).

.DESCRIPTION
  Shared helper library dot-sourced by scripts/check-release-access.ps1, scripts/publish-release.ps1,
  and optionally scripts/release.ps1. All checks are strictly read-only: no tag is created, no
  remote is pushed, no Store draft is written, and no secret or token is printed.
#>

$script:ReleaseAccessGateInputs = Join-Path $PSScriptRoot 'gate-inputs.ps1'
# native-guard: loads the helpers, before the library is there
if ((Test-Path -LiteralPath $script:ReleaseAccessGateInputs) -and -not (Get-Command Get-GateChildInputHash -ErrorAction SilentlyContinue)) {
    . $script:ReleaseAccessGateInputs
}
$script:ReleaseAccessFileDo = Join-Path $PSScriptRoot 'filedo-cli.ps1'
# native-guard: loads the library itself
if ((Test-Path -LiteralPath $script:ReleaseAccessFileDo) -and -not (Get-Command Get-FileDoSha256 -ErrorAction SilentlyContinue)) {
    . $script:ReleaseAccessFileDo
}
$script:ReleaseAccessListingChecks = Join-Path (Split-Path -Parent $PSScriptRoot) 'store/store-listing-checks.ps1'
# native-guard: loads the helpers
if ((Test-Path -LiteralPath $script:ReleaseAccessListingChecks) -and -not (Get-Command Get-CellLength -ErrorAction SilentlyContinue)) {
    . $script:ReleaseAccessListingChecks
}

# File steps through FileDO, with a native answer when the library is absent or FileDO fails.
function Test-ReleaseAccessPath([string]$Path, [string]$Type = 'Any') {
    if (Get-Command Test-FileDoPath -ErrorAction SilentlyContinue) {
        try { return Test-FileDoPath -Path $Path -PathType $Type } catch { }
    }
    return Test-Path -LiteralPath $Path -PathType $Type # native-guard: fallback when the library is absent or filedo exists failed
}

function Read-ReleaseAccessText([string]$Path) {
    if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) {
        try { return Read-FileDoText -Path $Path } catch { }
    }
    return [IO.File]::ReadAllText($Path, [Text.Encoding]::UTF8) # native-guard: fallback when the library is absent or filedo read-text failed
}

function Format-SanitizedReleaseText {
    param([string]$Text)
    if ([string]::IsNullOrWhiteSpace($Text)) { return '' }
    $clean = [regex]::Replace($Text, '\x1B\[[0-9;?]*[ -/]*[@-~]', '')
    $clean = [regex]::Replace($clean, 'https?://[^\s"''<>]+', {
        param($m)
        $u = $m.Value
        if ($u -match '(?i)(blob\.core\.windows\.net|[?&](sig|se|sv|sp)=)') { '<redacted-upload-url>' } else { $u }
    })
    $clean = [regex]::Replace($clean, '(?i)\bBearer\s+\S+', 'Bearer <redacted>')
    $clean = [regex]::Replace($clean, '(?i)(clientSecret|client_secret|password|EDGE_API_KEY|CWS_SERVICE_ACCOUNT_KEY)\s*[:=]\s*\S+', '$1=<redacted>')
    return $clean.Trim()
}

function Test-ReleaseVersionStamp {
    param([string]$Version)
    if (-not $Version) { return $false }
    $m = [regex]::Match($Version, '^(\d{2})\.(\d{2})(\d{2})\.(\d{2})(\d{2})$')
    if (-not $m.Success) { return $false }
    $yy = [int]$m.Groups[1].Value
    $mm = [int]$m.Groups[2].Value
    $dd = [int]$m.Groups[3].Value
    $hh = [int]$m.Groups[4].Value
    $mi = [int]$m.Groups[5].Value
    if ($mm -lt 1 -or $mm -gt 12 -or $dd -lt 1 -or $dd -gt 31 -or $hh -gt 23 -or $mi -gt 59) { return $false }
    $parsed = [datetime]::MinValue
    $dateStr = '20{0:D2}-{1:D2}-{2:D2}' -f $yy, $mm, $dd
    return [datetime]::TryParseExact($dateStr, 'yyyy-MM-dd', [cultureinfo]::InvariantCulture, [System.Globalization.DateTimeStyles]::None, [ref]$parsed)
}

function ConvertTo-MsixVersionStamp {
    param([Parameter(Mandatory)][string]$Version)
    $sv = $Version.Split('.')
    return '{0}.{1}.{2}.0' -f [int]$sv[0], [int]$sv[1], [int]$sv[2]
}

function Read-ReleaseListingDeck {
    param([Parameter(Mandatory)][string]$Path)
    $fields = [ordered]@{}
    $name = $null
    $buf = [System.Collections.ArrayList]::new()
    foreach ($line in [System.IO.File]::ReadAllLines($Path)) { # native-guard: called once per listing language (13); a FileDO process per deck is too slow and the library has no batched read
        if ($line -match '^@@(\w+)\s*$') {
            if ($name) { $fields[$name] = ($buf -join "`n").Trim() }
            $name = $Matches[1]
            $buf.Clear() | Out-Null
        } elseif ($name -and $line -notmatch '^#') {
            [void]$buf.Add($line)
        }
    }
    if ($name) { $fields[$name] = ($buf -join "`n").Trim() }
    return $fields
}

function Get-RecordedCredentialExpiries {
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
        [string]$StoreCredentialExpiry,
        [int]$WarnDays = 14,
        [Nullable[datetime]]$Now
    )

    $today = if ($null -ne $Now) { ([datetime]$Now).Date } else { (Get-Date).Date }
    $records = [System.Collections.Generic.List[object]]::new()

    # 1. EDGE_API_KEY in extension/PUBLISHING.md (single source of truth in repo)
    $extPub = Join-Path $RepoRoot 'extension/PUBLISHING.md'
    $edgeExpiry = ''
    $edgeSource = 'extension/PUBLISHING.md'
    if (Test-ReleaseAccessPath -Path $extPub -Type Leaf) {
        $text = Read-ReleaseAccessText $extPub
        $m = [regex]::Match($text, 'EDGE_API_KEY[^\r\n]*?expires\s+[`''"]?(\d{4}-\d{2}-\d{2})')
        if ($m.Success) { $edgeExpiry = $m.Groups[1].Value }
    }
    $records.Add((New-ExpiryStatusRecord -Name 'EDGE_API_KEY' -Scope 'extension' -Expires $edgeExpiry -Source $edgeSource -Today $today -WarnDays $WarnDays))

    # 2. Store credential expiry (explicit arg -> env -> optional gitignored file)
    $storeExpiry = ''
    $storeSource = 'not recorded'
    if ($StoreCredentialExpiry) {
        $storeExpiry = $StoreCredentialExpiry.Trim()
        $storeSource = '-StoreCredentialExpiry'
    } elseif ($env:SZA_STORE_CREDENTIAL_EXPIRY) {
        $storeExpiry = $env:SZA_STORE_CREDENTIAL_EXPIRY.Trim()
        $storeSource = 'env:SZA_STORE_CREDENTIAL_EXPIRY'
    } else {
        $localExpiryFile = Join-Path $RepoRoot 'publishing/store/credential-expiry.json'
        if (Test-ReleaseAccessPath -Path $localExpiryFile -Type Leaf) {
            try {
                $obj = Read-ReleaseAccessText $localExpiryFile | ConvertFrom-Json
                if ($obj.expires) {
                    $storeExpiry = ([string]$obj.expires).Trim()
                    $storeSource = 'publishing/store/credential-expiry.json'
                }
            } catch {
                $storeExpiry = 'INVALID'
                $storeSource = 'publishing/store/credential-expiry.json'
            }
        }
    }
    $records.Add((New-ExpiryStatusRecord -Name 'MSSTORE_CREDENTIAL' -Scope 'msstore' -Expires $storeExpiry -Source $storeSource -Today $today -WarnDays $WarnDays))

    return @($records)
}

function New-ExpiryStatusRecord {
    param(
        [string]$Name,
        [string]$Scope,
        [string]$Expires,
        [string]$Source,
        [datetime]$Today,
        [int]$WarnDays
    )
    if ([string]::IsNullOrWhiteSpace($Expires)) {
        return [pscustomobject]@{
            Name = $Name; Scope = $Scope; Expires = ''; Source = $Source
            Status = 'unrecorded'; DaysLeft = $null; Message = "$Name expiry is not recorded ($Source)"
        }
    }
    $dt = [datetime]::MinValue
    if (-not [datetime]::TryParseExact($Expires, 'yyyy-MM-dd', [cultureinfo]::InvariantCulture, [System.Globalization.DateTimeStyles]::None, [ref]$dt)) {
        return [pscustomobject]@{
            Name = $Name; Scope = $Scope; Expires = $Expires; Source = $Source
            Status = 'invalid'; DaysLeft = $null; Message = "$Name expiry '$Expires' in $Source is not yyyy-MM-dd"
        }
    }
    $days = ($dt.Date - $Today).Days
    if ($days -lt 0) {
        return [pscustomobject]@{
            Name = $Name; Scope = $Scope; Expires = $Expires; Source = $Source
            Status = 'expired'; DaysLeft = $days; Message = "$Name expired on $Expires ($(-$days) day(s) ago; $Source)"
        }
    }
    if ($days -le $WarnDays) {
        return [pscustomobject]@{
            Name = $Name; Scope = $Scope; Expires = $Expires; Source = $Source
            Status = 'expiring-soon'; DaysLeft = $days; Message = "$Name expires on $Expires ($days day(s) left; $Source)"
        }
    }
    return [pscustomobject]@{
        Name = $Name; Scope = $Scope; Expires = $Expires; Source = $Source
        Status = 'ok'; DaysLeft = $days; Message = "$Name valid until $Expires ($days day(s) left)"
    }
}

function Invoke-AccessTool {
    param(
        [Parameter(Mandatory)][string]$ToolKey,
        [string]$DefaultExe,
        [string[]]$Arguments = @(),
        [string]$StdinText,
        [string]$WorkingDir,
        [hashtable]$ToolOverrides = @{}
    )
    $hasStdin = $PSBoundParameters.ContainsKey('StdinText')
    $override = if ($ToolOverrides -and $ToolOverrides.ContainsKey($ToolKey)) { $ToolOverrides[$ToolKey] } else { $null }

    if ($ToolOverrides -and $ToolOverrides.ContainsKey($ToolKey) -and ($null -eq $override -or $override -eq '' -or $override -eq $false)) {
        return @{ Missing = $true; Code = 127; Text = "$ToolKey not found" }
    }

    $target = $override
    if (-not $target) {
        $cmd = if ([IO.Path]::IsPathRooted($DefaultExe) -and (Test-ReleaseAccessPath -Path $DefaultExe -Type Leaf)) {
            $DefaultExe
        } elseif ($fn = Get-Command -Name $DefaultExe -CommandType Function -ErrorAction SilentlyContinue | Select-Object -First 1) {
            $fn.Name
        } elseif (Get-Command Get-FileDoCommandPath -ErrorAction SilentlyContinue) {
            Get-FileDoCommandPath -Name $DefaultExe
        } else {
            $c = Get-Command $DefaultExe -ErrorAction SilentlyContinue | Select-Object -First 1
            if ($c) { if ($c.Source) { $c.Source } else { $c.Name } }
        }
        if (-not $cmd) {
            return @{ Missing = $true; Code = 127; Text = "$DefaultExe not found on PATH" }
        }
        $target = [string]$cmd
    }

    $pushed = $false
    if ($WorkingDir) {
        Push-Location $WorkingDir
        $pushed = $true
    }
    $prevEap = $ErrorActionPreference
    $prevOutEnc = $OutputEncoding
    try {
        $ErrorActionPreference = 'Continue'
        $global:LASTEXITCODE = 0
        if ($target -is [scriptblock]) {
            $res = if ($hasStdin) { & $target $Arguments $StdinText } else { & $target $Arguments }
            if ($res -is [hashtable] -and $res.ContainsKey('Code')) {
                return @{ Missing = $false; Code = [int]$res.Code; Text = ([string]$res.Text).Trim() }
            }
            $code = if ($null -ne $LASTEXITCODE) { [int]$LASTEXITCODE } elseif ($?) { 0 } else { 1 }
            $txt = (@($res) | ForEach-Object { "$_" }) -join "`n"
            return @{ Missing = $false; Code = $code; Text = $txt.Trim() }
        }
        if (([string]$target) -match '\.ps1$') {
            $pwshExe = if (Get-Command Get-FileDoProcessPath -ErrorAction SilentlyContinue) { Get-FileDoProcessPath -ProcessId $PID } else { (Get-Process -Id $PID).Path }
            if (-not $pwshExe) { $pwshExe = 'pwsh' }
            $psArgs = @('-NoProfile', '-File', [string]$target) + @($Arguments)
            if ($hasStdin) {
                $OutputEncoding = [System.Text.UTF8Encoding]::new($false)
                $out = @($StdinText | & $pwshExe @psArgs 2>&1 | ForEach-Object { "$_" })
            } else {
                $out = @(& $pwshExe @psArgs 2>&1 | ForEach-Object { "$_" })
            }
        } elseif ($hasStdin) {
            $OutputEncoding = [System.Text.UTF8Encoding]::new($false)
            $out = @($StdinText | & $target @Arguments 2>&1 | ForEach-Object { "$_" })
        } else {
            $out = @(& $target @Arguments 2>&1 | ForEach-Object { "$_" })
        }
        $code = if ($null -ne $LASTEXITCODE) { [int]$LASTEXITCODE } elseif ($?) { 0 } else { 1 }
        return @{ Missing = $false; Code = $code; Text = ($out -join "`n").Trim() }
    } finally {
        $ErrorActionPreference = $prevEap
        if ($hasStdin) { $OutputEncoding = $prevOutEnc }
        if ($pushed) { Pop-Location }
    }
}

function Test-AccessToolPresent {
    param(
        [Parameter(Mandatory)][string]$ToolKey,
        [string]$DefaultExe,
        [hashtable]$ToolOverrides = @{}
    )
    if ($ToolOverrides -and $ToolOverrides.ContainsKey($ToolKey)) {
        $v = $ToolOverrides[$ToolKey]
        if ($null -eq $v -or $v -eq '' -or $v -eq $false) { return $false }
        if ($v -is [scriptblock]) { return $true }
        return (Test-ReleaseAccessPath -Path ([string]$v) -Type Leaf) -or ($null -ne (Get-Command -Name ([string]$v) -CommandType Function -ErrorAction SilentlyContinue | Select-Object -First 1)) -or ($null -ne $(if (Get-Command Get-FileDoCommandPath -ErrorAction SilentlyContinue) { Get-FileDoCommandPath -Name ([string]$v) } else { Get-Command ([string]$v) -ErrorAction SilentlyContinue }))
    }
    if ($null -ne (Get-Command -Name $DefaultExe -CommandType Function -ErrorAction SilentlyContinue | Select-Object -First 1)) { return $true }
    return $null -ne $(if (Get-Command Get-FileDoCommandPath -ErrorAction SilentlyContinue) { Get-FileDoCommandPath -Name $DefaultExe } else { Get-Command $DefaultExe -ErrorAction SilentlyContinue | Select-Object -First 1 })
}

function Find-ReleaseIsccPath {
    param([hashtable]$ToolOverrides = @{})
    if ($ToolOverrides -and $ToolOverrides.ContainsKey('Iscc')) {
        $v = $ToolOverrides['Iscc']
        if (-not $v) { return $null }
        if ($v -is [scriptblock]) { return '<stub-iscc>' }
        if (Test-ReleaseAccessPath -Path ([string]$v) -Type Leaf) { return [string]$v }
        return $null
    }
    if ($env:DOCHT_ISCC -and (Test-ReleaseAccessPath -Path $env:DOCHT_ISCC -Type Leaf)) { return $env:DOCHT_ISCC }
    $onPath = if (Get-Command Get-FileDoCommandPath -ErrorAction SilentlyContinue) { Get-FileDoCommandPath -Name 'ISCC.exe' } else { $c = Get-Command ISCC.exe -ErrorAction SilentlyContinue | Select-Object -First 1; if ($c) { $c.Source } }
    if ($onPath) { return [string]$onPath }
    foreach ($c in @(
        "$env:LocalAppData\Programs\Inno Setup 6\ISCC.exe",
        "C:\Program Files (x86)\Inno Setup 6\ISCC.exe",
        "C:\Program Files\Inno Setup 6\ISCC.exe"
    )) {
        if (Test-ReleaseAccessPath -Path $c -Type Leaf) { return $c }
    }
    return $null
}

function Find-CanonStorePreflight {
    param([hashtable]$ToolOverrides = @{})
    if ($ToolOverrides -and $ToolOverrides.ContainsKey('PreflightScript')) {
        $v = $ToolOverrides['PreflightScript']
        if (-not $v) { return $null }
        return $v
    }
    $cands = @()
    if ($env:CLAUDE_PLUGIN_ROOT -and (Test-ReleaseAccessPath -Path $env:CLAUDE_PLUGIN_ROOT -Type Container)) {
        $cands += $env:CLAUDE_PLUGIN_ROOT
    }
    if ($env:SZA_HARNESS_ROOT) {
        $harnessRoot = Join-Path $env:SZA_HARNESS_ROOT '../..'
        if (Test-ReleaseAccessPath -Path $harnessRoot -Type Container) {
            $cands += (Resolve-Path -LiteralPath $harnessRoot).Path
        }
    }
    $record = Join-Path $HOME '.claude/plugins/installed_plugins.json'
    if (Test-ReleaseAccessPath -Path $record -Type Leaf) {
        try {
            $cands += @((Read-ReleaseAccessText $record | ConvertFrom-Json).plugins.'sza@sza-unified-rules' |
                Sort-Object lastUpdated -Descending | ForEach-Object { $_.installPath })
        } catch { }
    }
    $agy = Join-Path $HOME '.gemini/config/plugins/sza'
    if (Test-ReleaseAccessPath -Path $agy -Type Container) {
        # native-guard: the junction target is needed; filedo exists does not give it
        $t = (Get-Item -LiteralPath (Join-Path $agy 'tools') -ErrorAction SilentlyContinue).Target | Select-Object -First 1
        $a = if ($t) { Split-Path -Parent $t } else { $agy }
        if ($a -and (Test-ReleaseAccessPath -Path $a -Type Container)) { $cands += $a }
    }
    $valid = @($cands | Where-Object { $_ -and (Test-ReleaseAccessPath -Path (Join-Path $_ 'tools/Store-Preflight.ps1') -Type Leaf) } | Select-Object -Unique)
    if ($valid.Count -eq 0) { return $null }
    $best = $valid | Sort-Object {
        $v = Join-Path $_ 'CANON_VERSION'
        if (Test-ReleaseAccessPath -Path $v -Type Leaf) {
            try { [version]((Read-ReleaseAccessText $v).Trim()) } catch { [version]'0.0.0.0' }
        } else { [version]'0.0.0.0' }
    } -Descending | Select-Object -First 1
    return (Join-Path $best 'tools/Store-Preflight.ps1')
}

function Test-GateEvidenceReady {
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
        [string]$HeadTree,
        [string]$DirtyText,
        [bool]$AllowDirtyWingetOnly = $false,
        [hashtable]$ToolOverrides = @{}
    )

    $postGatePaths = @('dev/COMMIT_LOG.md')
    $placementPath = Join-Path $RepoRoot 'configs/check-placement.jsonl'
    $evidencePath = Join-Path $RepoRoot 'temp/logs/gate-evidence.json'
    if (-not (Test-ReleaseAccessPath -Path $evidencePath -Type Leaf)) {
        return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - no gate evidence ($evidencePath); run scripts/build-local.ps1 -Release first" }
    }
    if (-not (Test-ReleaseAccessPath -Path $placementPath -Type Leaf)) {
        return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - configs/check-placement.jsonl is missing" }
    }

    try {
        $ev = Read-ReleaseAccessText $evidencePath | ConvertFrom-Json
        $recs = @((Read-ReleaseAccessText $placementPath) -split "`r?`n" | Where-Object { $_.Trim() } | ForEach-Object { $_ | ConvertFrom-Json })
        $fullPlan = @($recs | Where-Object { $_.class -eq 'gate' -and $_.runner -eq 'scripts/check.ps1' } | ForEach-Object check | Sort-Object)
        $ranPlan = @($ev.plan | ForEach-Object { (($_ -replace '\\', '/') -replace '^\./', '') } | Sort-Object)
        $missing = @($fullPlan | Where-Object { $_ -notin $ranPlan })
        $extra = @($ranPlan | Where-Object { $_ -notin $fullPlan })
        $badChildren = @($ev.children | Where-Object { $_.code -notin 0, 3 })

        $treeDiff = @()
        if ($ev.tree -and $HeadTree -and $ev.tree -ne $HeadTree) {
            $dtRes = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('diff-tree', '-r', '--name-only', [string]$ev.tree, $HeadTree) -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
            if ($dtRes.Code -eq 0 -and $dtRes.Text) {
                $treeDiff = @($dtRes.Text -split "`r?`n" | ForEach-Object { $_.Trim() } | Where-Object { $_ })
            }
        }

        $reusedChildren = @($ev.children | Where-Object { $_.PSObject.Properties['reused'] -and [bool]$_.reused })
        $corpusReusedChildren = @($ev.children | Where-Object { $_.PSObject.Properties['corpusReused'] -and [bool]$_.corpusReused })
        $combinedProblem = $null
        if ($reusedChildren.Count -gt 0 -or $corpusReusedChildren.Count -gt 0 -or ($ev.PSObject.Properties['combined'] -and [bool]$ev.combined)) {
            if (-not (Get-Command Get-GateChildInputHash -ErrorAction SilentlyContinue)) {
                $combinedProblem = 'scripts/lib/gate-inputs.ps1 is missing, so reused child input hashes cannot be verified'
            } elseif (-not $HeadTree) {
                $combinedProblem = 'HEAD tree hash is unavailable, so reused child input hashes cannot be verified'
            } else {
                Push-Location $RepoRoot
                try {
                    $headEntries = Get-TreeFileEntries $HeadTree
                } finally {
                    Pop-Location
                }
                if ($null -eq $headEntries) {
                    $combinedProblem = 'could not list HEAD tree blobs to verify reused child input hashes'
                } else {
                    foreach ($rc in $reusedChildren) {
                        $rcScript = if ($rc.PSObject.Properties['script'] -and $rc.script) { ConvertTo-NormalizedGatePath ([string]$rc.script) } else { '' }
                        $rcHash = if ($rc.PSObject.Properties['inputHash']) { [string]$rc.inputHash } else { '' }
                        $rcAt = if ($rc.PSObject.Properties['ranAt']) { [string]$rc.ranAt } else { '' }
                        $rcTree = if ($rc.PSObject.Properties['ranTree']) { [string]$rc.ranTree } else { '' }
                        if (-not $rcScript -or -not $rcHash -or -not $rcAt -or -not $rcTree) {
                            $combinedProblem = "reused child '$($rc.name)' is missing inputHash or provenance"
                            break
                        }
                        if (-not (Test-GateChildReusable $rcScript)) {
                            $combinedProblem = "child '$($rc.name)' is not reusable and must run fresh"
                            break
                        }
                        $expectedHash = Get-GateChildInputHash $rcScript $headEntries $RepoRoot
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
                            $expectedCorpus = Get-CorpusInputHash $headEntries $RepoRoot
                            if ($ccHash -ne $expectedCorpus) {
                                $combinedProblem = "reused corpus pass input hash differs from HEAD; re-run scripts/build-local.ps1 -Release -Rerun"
                                break
                            }
                        }
                    }
                }
            }
        }

        $dirtyBlocking = $false
        if ($DirtyText) {
            if ($AllowDirtyWingetOnly) {
                $dirtyPaths = @($DirtyText -split "`r?`n" | ForEach-Object { ($_ -replace '^[ MADRCU?!]{1,2}\s+', '').Trim().Trim('"') } | Where-Object { $_ })
                if (@($dirtyPaths | Where-Object { $_ -notmatch '^publishing/winget/[^/]+\.yaml$' }).Count -gt 0) {
                    $dirtyBlocking = $true
                }
            } else {
                $dirtyBlocking = $true
            }
        }

        if ($ev.code -notin 0, 3) {
            return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - the last gate did not pass: $($ev.verdict) ($($ev.time))" }
        }
        if ($fullPlan.Count -eq 0) {
            return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - configs/check-placement.jsonl records no gate check for scripts/check.ps1" }
        }
        if ($missing -or $extra -or @($ev.children).Count -ne $fullPlan.Count) {
            return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - the last gate ran a partial plan ($(@($ev.children).Count)/$($fullPlan.Count)); run scripts/build-local.ps1 -Release" }
        }
        if ($badChildren) {
            return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - a gate child did not pass: $(($badChildren | ForEach-Object verdict) -join '; ')" }
        }
        if (@($ev.children | Where-Object { $_.notApplicable }).Count -gt 0) {
            return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - a gate child was NOT APPLICABLE" }
        }
        if (-not $ev.tree) {
            return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - the last gate recorded no tree; re-run scripts/build-local.ps1 -Release" }
        }
        if ($ev.tree -ne $HeadTree -and (-not $treeDiff -or @($treeDiff | Where-Object { $_ -notin $postGatePaths }))) {
            return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - the last passing gate ran on tree $($ev.tree), HEAD is $HeadTree; re-run scripts/build-local.ps1 -Release -Rerun" }
        }
        if ($combinedProblem) {
            return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - $combinedProblem" }
        }
        if ($dirtyBlocking) {
            return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - working tree is dirty; commit via scripts/build-local.ps1 -Release first" }
        }
        return [pscustomobject]@{ Ok = $true; Message = "$($ev.verdict) on HEAD ($($ev.time))" }
    } catch {
        return [pscustomobject]@{ Ok = $false; Message = "BLOCKED - gate-evidence.json is unreadable: $($_.Exception.Message)" }
    }
}

function Invoke-ReleaseAccessCheck {
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
        [Parameter(Mandatory)][string]$Version,
        [string[]]$Channels = @('github', 'installer', 'winget', 'msstore'),
        [string[]]$RemainingSteps,
        [string]$StoreCredentialExpiry,
        [switch]$AllowManualStore,
        [switch]$IncludeExtensionKeys,
        [int]$WarnDays = 14,
        [Nullable[datetime]]$Now,
        [hashtable]$ToolOverrides = @{}
    )

    $checks = [System.Collections.Generic.List[object]]::new()
    $blockers = [System.Collections.Generic.List[string]]::new()
    $warnings = [System.Collections.Generic.List[string]]::new()
    $manualStoreUnavailable = $false
    $openWingetPrs = @()

    function Add-CheckResult([string]$Name, [string]$Status, [string]$Message) {
        $checks.Add([pscustomobject]@{ Name = $Name; Status = $Status; Message = $Message })
        if ($Status -eq 'BLOCK') { $blockers.Add("${Name}: $Message") }
        elseif ($Status -eq 'WARN') { $warnings.Add("${Name}: $Message") }
    }

    if (-not $RemainingSteps -or $RemainingSteps.Count -eq 0) {
        $steps = [System.Collections.Generic.List[string]]::new()
        $steps.Add('tag-push')
        $steps.Add('github-wait')
        $steps.Add('verify-assets')
        if ($Channels -contains 'installer') { $steps.Add('installer') }
        if ($Channels -contains 'msstore')   { $steps.Add('store-submit') }
        if ($Channels -contains 'winget')    { $steps.Add('winget-submit') }
        $steps.Add('release-record')
        $RemainingSteps = $steps.ToArray()
    }

    $needsTag = $RemainingSteps -contains 'tag-push'
    $needsGh = ($RemainingSteps -contains 'tag-push') -or ($RemainingSteps -contains 'github-wait') -or ($RemainingSteps -contains 'verify-assets') -or ($RemainingSteps -contains 'installer') -or ($RemainingSteps -contains 'winget-submit')
    $needsInstaller = ($RemainingSteps -contains 'installer') -and ($Channels -contains 'installer')
    $needsStore = ($RemainingSteps -contains 'store-submit') -and ($Channels -contains 'msstore')
    $needsWinget = ($RemainingSteps -contains 'winget-submit') -and ($Channels -contains 'winget')

    # 1. Version stamp
    if (-not (Test-ReleaseVersionStamp $Version)) {
        Add-CheckResult 'version-stamp' 'BLOCK' "'$Version' is not a valid YY.MMDD.HHmm release stamp"
    } else {
        Add-CheckResult 'version-stamp' 'PASS' "$Version (MSIX $(ConvertTo-MsixVersionStamp $Version))"
    }

    # 2. Credential expiries
    $expiries = Get-RecordedCredentialExpiries -RepoRoot $RepoRoot -StoreCredentialExpiry $StoreCredentialExpiry -WarnDays $WarnDays -Now $Now
    foreach ($rec in $expiries) {
        if ($rec.Name -eq 'EDGE_API_KEY') {
            if ($rec.Status -eq 'expired' -or $rec.Status -eq 'invalid') {
                if ($IncludeExtensionKeys) { Add-CheckResult 'edge-api-key' 'BLOCK' $rec.Message }
                else { Add-CheckResult 'edge-api-key' 'WARN' "$($rec.Message) (extension channel; desktop release unaffected)" }
            } elseif ($rec.Status -eq 'expiring-soon') {
                Add-CheckResult 'edge-api-key' 'WARN' $rec.Message
            } elseif ($rec.Status -eq 'ok') {
                Add-CheckResult 'edge-api-key' 'PASS' $rec.Message
            } else {
                Add-CheckResult 'edge-api-key' 'WARN' $rec.Message
            }
        } elseif ($rec.Name -eq 'MSSTORE_CREDENTIAL' -and $needsStore) {
            if ($rec.Status -eq 'expired') {
                $manualStoreUnavailable = $true
                if ($AllowManualStore) { Add-CheckResult 'msstore-expiry' 'WARN' "$($rec.Message); -AllowManualStore uses manual fallback" }
                else { Add-CheckResult 'msstore-expiry' 'BLOCK' "$($rec.Message); rotate credential or pass -AllowManualStore" }
            } elseif ($rec.Status -eq 'invalid') {
                Add-CheckResult 'msstore-expiry' 'BLOCK' $rec.Message
            } elseif ($rec.Status -eq 'expiring-soon') {
                Add-CheckResult 'msstore-expiry' 'WARN' $rec.Message
            } elseif ($rec.Status -eq 'ok') {
                Add-CheckResult 'msstore-expiry' 'PASS' $rec.Message
            } else {
                Add-CheckResult 'msstore-expiry' 'PASS' 'no Store expiry date provided (Preflight verifies live token)'
            }
        }
    }

    # 3. Git branch, tree cleanliness, tag state
    $tag = "v$Version"
    $headTree = ''
    $dirtyText = ''
    $branchRes = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('branch', '--show-current') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
    $headCommitRes = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('rev-parse', 'HEAD') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
    $headTreeRes = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('rev-parse', 'HEAD^{tree}') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
    $statusRes = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('status', '--porcelain') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides

    if ($headTreeRes.Code -eq 0) { $headTree = $headTreeRes.Text.Trim() }
    if ($statusRes.Code -eq 0) { $dirtyText = $statusRes.Text }

    $branch = $branchRes.Text.Trim()
    $headCommit = $headCommitRes.Text.Trim()
    $allowWingetDirty = (-not $needsTag) -and (-not $needsInstaller) -and (-not $needsStore)
    if ($branch -and $branch -ne 'main') {
        Add-CheckResult 'git-branch' 'BLOCK' "expected branch 'main', got '$branch'"
    } elseif (-not $branch) {
        # Detached HEAD is allowed on resume if it is the target tag commit
        $tagCommitRes = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('rev-parse', '--verify', '--quiet', "refs/tags/$tag^{commit}") -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
        if (-not $needsTag -and $tagCommitRes.Code -eq 0 -and $tagCommitRes.Text.Trim() -eq $headCommit) {
            Add-CheckResult 'git-branch' 'PASS' "detached HEAD at $tag"
        } else {
            Add-CheckResult 'git-branch' 'BLOCK' 'HEAD is detached and not on main'
        }
    } else {
        Add-CheckResult 'git-branch' 'PASS' 'main'
    }

    if ($dirtyText) {
        $dirtyPaths = @($dirtyText -split "`r?`n" | ForEach-Object { ($_ -replace '^[ MADRCU?!]{1,2}\s+', '').Trim().Trim('"') } | Where-Object { $_ })
        if ($allowWingetDirty -and (@($dirtyPaths | Where-Object { $_ -notmatch '^publishing/winget/[^/]+\.yaml$' }).Count -eq 0)) {
            Add-CheckResult 'git-tree' 'PASS' 'only publishing/winget/*.yaml modified (allowed for winget resume)'
        } else {
            Add-CheckResult 'git-tree' 'BLOCK' "working tree has uncommitted changes ($($dirtyPaths.Count) path(s)); commit via build-local.ps1 -Release first"
        }
    } else {
        Add-CheckResult 'git-tree' 'PASS' 'clean'
    }

    $localTagRes = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('rev-parse', '--verify', '--quiet', "refs/tags/$tag^{commit}") -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
    $remoteTagRes = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('ls-remote', '--tags', 'origin', "refs/tags/$tag") -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
    if ($needsTag) {
        $tagConflict = $false
        if ($localTagRes.Code -eq 0 -and $localTagRes.Text.Trim() -and $localTagRes.Text.Trim() -ne $headCommit) {
            Add-CheckResult 'git-tag' 'BLOCK' "local tag $tag already exists at a different commit ($($localTagRes.Text.Trim()))"
            $tagConflict = $true
        }
        if ($remoteTagRes.Code -eq 0 -and $remoteTagRes.Text.Trim()) {
            $remoteSha = ($remoteTagRes.Text.Trim() -split '\s+')[0]
            if ($remoteSha -ne $headCommit) {
                Add-CheckResult 'git-tag' 'BLOCK' "remote tag $tag already exists on origin ($remoteSha)"
                $tagConflict = $true
            }
        }
        if (-not $tagConflict) {
            Add-CheckResult 'git-tag' 'PASS' "$tag ready on HEAD"
        }
    } else {
        if ($localTagRes.Code -ne 0 -or -not $localTagRes.Text.Trim()) {
            Add-CheckResult 'git-tag' 'BLOCK' "resume expects tag $tag to exist locally"
        } else {
            Add-CheckResult 'git-tag' 'PASS' "$tag exists ($($localTagRes.Text.Trim().Substring(0, [Math]::Min(8, $localTagRes.Text.Trim().Length))))"
        }
    }

    # 4. Release notes record for version
    $rnPath = Join-Path $RepoRoot 'docs/release-notes.json'
    if ($needsTag -and (Test-ReleaseAccessPath -Path $rnPath -Type Leaf)) {
        try {
            $rnData = Read-ReleaseAccessText $rnPath | ConvertFrom-Json
            $hasVersion = @($rnData.releases | Where-Object { $_.version -eq $Version }).Count -gt 0
            if ($hasVersion) {
                Add-CheckResult 'release-notes' 'PASS' "docs/release-notes.json holds $Version"
            } else {
                Add-CheckResult 'release-notes' 'BLOCK' "docs/release-notes.json has no record for $Version (prepare release notes before tagging)"
            }
        } catch {
            Add-CheckResult 'release-notes' 'BLOCK' "docs/release-notes.json is unreadable: $($_.Exception.Message)"
        }
    }

    # 5. Gate evidence + contract gate (before tag-push)
    if ($needsTag) {
        $gateRes = Test-GateEvidenceReady -RepoRoot $RepoRoot -HeadTree $headTree -DirtyText $dirtyText -AllowDirtyWingetOnly:$false -ToolOverrides $ToolOverrides
        if ($gateRes.Ok) { Add-CheckResult 'gate-evidence' 'PASS' $gateRes.Message }
        else { Add-CheckResult 'gate-evidence' 'BLOCK' $gateRes.Message }

        $cgScript = if ($ToolOverrides -and $ToolOverrides.ContainsKey('ContractGateScript')) { $ToolOverrides['ContractGateScript'] } else { Join-Path $RepoRoot 'scripts/contract-gate.ps1' }
        if (-not $cgScript -or (-not ($cgScript -is [scriptblock]) -and -not (Test-ReleaseAccessPath -Path ([string]$cgScript) -Type Leaf))) {
            Add-CheckResult 'contract-gate' 'BLOCK' 'scripts/contract-gate.ps1 is missing'
        } else {
            $cgRes = if ($cgScript -is [scriptblock]) {
                Invoke-AccessTool -ToolKey 'ContractGateScript' -DefaultExe 'pwsh' -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
            } else {
                Invoke-AccessTool -ToolKey '_ContractGateScript' -DefaultExe 'pwsh' -WorkingDir $RepoRoot -ToolOverrides @{ _ContractGateScript = [string]$cgScript }
            }
            if ($cgRes.Code -eq 0) { Add-CheckResult 'contract-gate' 'PASS' 'PASS' }
            elseif ($cgRes.Code -eq 3) { Add-CheckResult 'contract-gate' 'WARN' 'PASS WITH ADVISORIES (warnings present)' }
            else { Add-CheckResult 'contract-gate' 'BLOCK' "contract-gate exited $($cgRes.Code): $(Format-SanitizedReleaseText $cgRes.Text)" }
        }
    }

    # 6. GitHub CLI auth + Actions enabled
    $ghOk = $false
    if ($needsGh) {
        if (-not (Test-AccessToolPresent -ToolKey 'Gh' -DefaultExe 'gh' -ToolOverrides $ToolOverrides)) {
            Add-CheckResult 'gh-cli' 'BLOCK' 'gh CLI not found on PATH'
        } else {
            $authRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('auth', 'status') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
            if ($authRes.Code -ne 0) {
                Add-CheckResult 'gh-auth' 'BLOCK' "gh is not signed in ($(Format-SanitizedReleaseText $authRes.Text)); run gh auth login"
            } else {
                Add-CheckResult 'gh-auth' 'PASS' 'authenticated'
                $ghOk = $true
                if ($needsTag) {
                    $actRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('api', 'repos/SerZhyAle/doc-html-translate/actions/permissions', '--jq', '.enabled') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                    if ($actRes.Code -ne 0) {
                        Add-CheckResult 'gh-actions' 'BLOCK' "could not check GitHub Actions state (exit $($actRes.Code)): $(Format-SanitizedReleaseText $actRes.Text)"
                    } elseif ($actRes.Text.Trim() -ne 'true') {
                        Add-CheckResult 'gh-actions' 'BLOCK' "GitHub Actions is disabled on repository (enabled=$($actRes.Text.Trim()))"
                    } else {
                        Add-CheckResult 'gh-actions' 'PASS' 'GitHub Actions enabled'
                    }
                }
            }
        }
    }

    # 7. Inno Setup compiler for installer
    if ($needsInstaller) {
        $iscc = Find-ReleaseIsccPath -ToolOverrides $ToolOverrides
        if (-not $iscc) {
            Add-CheckResult 'iscc' 'BLOCK' 'ISCC.exe (Inno Setup 6) not found (install JRSoftware.InnoSetup or set DOCHT_ISCC)'
        } else {
            Add-CheckResult 'iscc' 'PASS' $iscc
        }
    }

    # 8. winget + wingetcreate + LocalManifestFiles + open PR check
    if ($needsWinget) {
        $wgPresent = Test-AccessToolPresent -ToolKey 'Winget' -DefaultExe 'winget' -ToolOverrides $ToolOverrides
        $wgcPresent = Test-AccessToolPresent -ToolKey 'WingetCreate' -DefaultExe 'wingetcreate' -ToolOverrides $ToolOverrides
        if (-not $wgPresent) { Add-CheckResult 'winget-cli' 'BLOCK' 'winget not found on PATH' }
        else { Add-CheckResult 'winget-cli' 'PASS' 'present' }
        if (-not $wgcPresent) { Add-CheckResult 'wingetcreate-cli' 'BLOCK' 'wingetcreate not found on PATH' }
        else { Add-CheckResult 'wingetcreate-cli' 'PASS' 'present' }

        $wingetDir = Join-Path $RepoRoot 'publishing/winget'
        $yamlFiles = if (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) {
            @(Get-FileDoFiles -Path $wingetDir -Name '*.yaml' -Depth 1)
        } else {
            @(Get-ChildItem -LiteralPath $wingetDir -Filter '*.yaml' -File -ErrorAction SilentlyContinue)
        }
        if ($yamlFiles.Count -ne 15) {
            Add-CheckResult 'winget-manifests' 'BLOCK' "expected 15 flat YAML manifests in publishing/winget/, found $($yamlFiles.Count)"
        } else {
            Add-CheckResult 'winget-manifests' 'PASS' '15 flat YAML manifests present'
        }

        if ($wgPresent) {
            $setRes = Invoke-AccessTool -ToolKey 'Winget' -DefaultExe 'winget' -Arguments @('settings', 'export') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
            if ($setRes.Code -eq 0 -and $setRes.Text) {
                try {
                    $sObj = $setRes.Text | ConvertFrom-Json
                    $localEnabled = [bool]$sObj.adminSettings.LocalManifestFiles
                    if (-not $localEnabled) {
                        Add-CheckResult 'winget-local-manifests' 'WARN' 'winget LocalManifestFiles is disabled; run: winget settings --enable LocalManifestFiles'
                    } else {
                        Add-CheckResult 'winget-local-manifests' 'PASS' 'LocalManifestFiles enabled'
                    }
                } catch {
                    Add-CheckResult 'winget-local-manifests' 'WARN' 'could not parse winget settings export'
                }
            }
        }

        if ($ghOk) {
            $prRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('pr', 'list', '--repo', 'microsoft/winget-pkgs', '--state', 'open', '--search', 'SerZhyAle.DocHtmlTranslate in:title', '--json', 'number,title,url,labels,author', '--limit', '20') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
            if ($prRes.Code -eq 0 -and $prRes.Text) {
                try {
                    $parsedPrs = @($prRes.Text | ConvertFrom-Json | Where-Object { $_.title -match '^(?:(?:New version|Update):\s*)?SerZhyAle\.DocHtmlTranslate\b' })
                    $openWingetPrs = $parsedPrs
                    $foreignPrs = @($parsedPrs | Where-Object { $_.author.login -ne 'SerZhyAle' })
                    if ($foreignPrs.Count -gt 0) {
                        $nums = ($foreignPrs | ForEach-Object { "#$($_.number) ($($_.author.login))" }) -join ', '
                        Add-CheckResult 'winget-open-prs' 'WARN' "open winget-pkgs PR(s) by another author: $nums"
                    } else {
                        Add-CheckResult 'winget-open-prs' 'PASS' "$($parsedPrs.Count) open PR(s) by SerZhyAle"
                    }
                } catch {
                    Add-CheckResult 'winget-open-prs' 'WARN' 'could not parse open winget-pkgs PR list'
                }
            }
        }
    }

    # 9. Microsoft Store (identity, 13 listing decks, msstore CLI, Store-Preflight)
    if ($needsStore) {
        $idFile = if ($ToolOverrides -and $ToolOverrides.ContainsKey('IdentityFile')) { [string]$ToolOverrides['IdentityFile'] } else { Join-Path $RepoRoot 'publishing/msix/identity.json' }
        $listingDir = if ($ToolOverrides -and $ToolOverrides.ContainsKey('ListingDir')) { [string]$ToolOverrides['ListingDir'] } else { Join-Path $RepoRoot 'publishing/store/listing' }
        $verdictsDir = if ($ToolOverrides -and $ToolOverrides.ContainsKey('VerdictsDir')) { [string]$ToolOverrides['VerdictsDir'] } else { Join-Path $RepoRoot 'dev/release-verdicts' }

        if (-not (Test-ReleaseAccessPath -Path $idFile -Type Leaf)) {
            Add-CheckResult 'store-identity' 'BLOCK' "identity file missing: $idFile"
        } else {
            try {
                $idObj = Read-ReleaseAccessText $idFile | ConvertFrom-Json
                if (-not $idObj.StoreId -or ([string]$idObj.StoreId) -notmatch '^[A-Za-z0-9]{12}$') {
                    Add-CheckResult 'store-identity' 'BLOCK' 'identity.json has no valid 12-char StoreId'
                } else {
                    Add-CheckResult 'store-identity' 'PASS' "StoreId $($idObj.StoreId)"
                }
            } catch {
                Add-CheckResult 'store-identity' 'BLOCK' "identity.json unreadable: $($_.Exception.Message)"
            }
        }

        $deckLangs = @('en', 'ru', 'uk', 'de', 'it', 'es', 'fr', 'pt', 'ar', 'hi', 'bn', 'ur', 'zh')
        $deckIssues = [System.Collections.Generic.List[string]]::new()
        $rnCap = if (Get-Command Get-ListingCap -ErrorAction SilentlyContinue) { Get-ListingCap 'ReleaseNotes' } else { 1500 }
        $deckPresent = $null
        if (Get-Command Test-FileDoPaths -ErrorAction SilentlyContinue) {
            try { $deckPresent = Test-FileDoPaths -Path @($deckLangs | ForEach-Object { Join-Path $listingDir "$_.txt" }) -PathType Leaf } catch { }
        }
        foreach ($lang in $deckLangs) {
            $deckPath = Join-Path $listingDir "$lang.txt"
            $hasDeck = if ($deckPresent) { $deckPresent[$deckPath] } else { Test-Path -LiteralPath $deckPath -PathType Leaf } # native-guard: fallback when the library is absent or filedo exists failed
            if (-not $hasDeck) {
                $deckIssues.Add("missing $lang.txt")
                continue
            }
            $fields = Read-ReleaseListingDeck $deckPath
            if (-not $fields.Contains('ReleaseNotes') -or [string]::IsNullOrWhiteSpace([string]$fields['ReleaseNotes'])) {
                $deckIssues.Add("empty @@ReleaseNotes in $lang.txt")
                continue
            }
            $val = [string]$fields['ReleaseNotes']
            $len = if (Get-Command Get-CellLength -ErrorAction SilentlyContinue) { Get-CellLength $val } else { ([regex]::Replace($val, '\r\n|\r|\n', "`r`n")).Length }
            if ($len -gt $rnCap) {
                $deckIssues.Add("$lang.txt ReleaseNotes is $len chars (cap $rnCap)")
            }
        }
        if ($deckIssues.Count -gt 0) {
            Add-CheckResult 'store-decks' 'BLOCK' ($deckIssues -join '; ')
        } else {
            Add-CheckResult 'store-decks' 'PASS' 'all 13 listing decks have ReleaseNotes within 1500-char cap'
        }

        # Check if Store submission already committed for this version
        $alreadyCommitted = $false
        if (Test-ReleaseVersionStamp $Version) {
            $msixVer = ConvertTo-MsixVersionStamp $Version
            $vFile = Join-Path $verdictsDir "$msixVer.store-submission.jsonl"
            if (Test-ReleaseAccessPath -Path $vFile -Type Leaf) {
                foreach ($line in ((Read-ReleaseAccessText $vFile) -split "`r?`n")) {
                    if (-not $line.Trim()) { continue }
                    try {
                        $row = $line | ConvertFrom-Json
                        if ($row.mode -eq 'committed') { $alreadyCommitted = $true; break }
                    } catch { }
                }
            }
        }

        if ($alreadyCommitted) {
            Add-CheckResult 'store-preflight' 'PASS' "Store submission for $msixVer already recorded as committed"
        } elseif (-not $manualStoreUnavailable) {
            $msstoreOk = Test-AccessToolPresent -ToolKey 'Msstore' -DefaultExe 'msstore' -ToolOverrides $ToolOverrides
            $pfTool = Find-CanonStorePreflight -ToolOverrides $ToolOverrides
            if (-not $msstoreOk -or -not $pfTool) {
                $manualStoreUnavailable = $true
                $whyMissing = if (-not $msstoreOk) { 'msstore CLI not on PATH' } else { 'Store-Preflight.ps1 not found' }
                if ($AllowManualStore) { Add-CheckResult 'store-preflight' 'WARN' "$whyMissing; -AllowManualStore uses manual fallback" }
                else { Add-CheckResult 'store-preflight' 'BLOCK' "$whyMissing (configure msstore or pass -AllowManualStore)" }
            } elseif (Test-ReleaseVersionStamp $Version) {
                $msixVer = ConvertTo-MsixVersionStamp $Version
                $pfArgs = @('-ProductName', 'Doc-HTML-Translate', '-IdentityFile', $idFile, '-PackageVersion', $msixVer, '-Json')
                $effectiveExpiry = ($expiries | Where-Object { $_.Name -eq 'MSSTORE_CREDENTIAL' } | Select-Object -First 1).Expires
                if ($effectiveExpiry -and $effectiveExpiry -ne 'INVALID') {
                    $pfArgs += @('-CredentialExpiry', $effectiveExpiry)
                }
                $pfRes = if ($pfTool -is [scriptblock]) {
                    Invoke-AccessTool -ToolKey 'PreflightScript' -DefaultExe 'pwsh' -Arguments $pfArgs -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                } else {
                    Invoke-AccessTool -ToolKey '_PreflightScript' -DefaultExe 'pwsh' -Arguments $pfArgs -WorkingDir $RepoRoot -ToolOverrides @{ _PreflightScript = [string]$pfTool }
                }
                $pfJsonLine = @($pfRes.Text -split "`r?`n" | Where-Object { $_ -match '^\{.*\}$' }) | Select-Object -Last 1
                $pfJson = $null
                if ($pfJsonLine) { try { $pfJson = $pfJsonLine | ConvertFrom-Json } catch { } }

                if ($pfRes.Code -eq 0) {
                    Add-CheckResult 'store-preflight' 'PASS' "PASS for $msixVer"
                } elseif ($pfRes.Code -eq 2) {
                    $manualStoreUnavailable = $true
                    if ($AllowManualStore) { Add-CheckResult 'store-preflight' 'WARN' 'Store channel unavailable/token refused; -AllowManualStore uses manual fallback' }
                    else { Add-CheckResult 'store-preflight' 'BLOCK' 'Store channel unavailable (msstore unconfigured, expired, or token refused); re-auth msstore or pass -AllowManualStore' }
                } else {
                    $refusal = if ($pfJson -and $pfJson.refusal) {
                        [string]$pfJson.refusal
                    } else {
                        $lastLine = @($pfRes.Text -split "`r?`n" | Where-Object { $_.Trim() }) | Select-Object -Last 1
                        $safeDiag = if ($lastLine) { Format-SanitizedReleaseText $lastLine } else { '' }
                        if ($safeDiag) { "exit $($pfRes.Code): $safeDiag" } else { "exit $($pfRes.Code)" }
                    }
                    $subId = if ($pfJson -and $pfJson.submissionId) { [string]$pfJson.submissionId } else { '' }
                    if ($refusal -eq 'pending-submission' -or $refusal -eq 'mixed-edit') {
                        $knownIds = @()
                        if (Test-ReleaseAccessPath -Path $verdictsDir -Type Container) {
                            $verdictFiles = if (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) {
                                @(Get-FileDoFiles -Path $verdictsDir -Name '*.store-submission.jsonl' -Depth 1)
                            } else {
                                @(Get-ChildItem -LiteralPath $verdictsDir -Filter '*.store-submission.jsonl' -File -ErrorAction SilentlyContinue)
                            }
                            foreach ($vf in $verdictFiles) {
                                foreach ($line in ((Read-ReleaseAccessText $vf.FullName) -split "`r?`n")) {
                                    if (-not $line.Trim()) { continue }
                                    try {
                                        $r = $line | ConvertFrom-Json
                                        if ($r.submissionId) { $knownIds += [string]$r.submissionId }
                                    } catch { }
                                }
                            }
                        }
                        if (-not $subId -and $knownIds.Count -gt 0 -and $idObj -and $idObj.StoreId) {
                            $getRes = Invoke-AccessTool -ToolKey 'Msstore' -DefaultExe 'msstore' -Arguments @('submission', 'get', [string]$idObj.StoreId) -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                            if ($getRes.Code -eq 0 -and $getRes.Text) {
                                $sIdx = $getRes.Text.IndexOf('{')
                                $eIdx = $getRes.Text.LastIndexOf('}')
                                if ($sIdx -ge 0 -and $eIdx -gt $sIdx) {
                                    try {
                                        $liveObj = ([regex]::Replace($getRes.Text.Substring($sIdx, $eIdx - $sIdx + 1), '\r|\n', '')) | ConvertFrom-Json
                                        $idProp = $liveObj.PSObject.Properties | Where-Object { $_.Name -ieq 'Id' } | Select-Object -First 1
                                        if ($idProp -and $idProp.Value) { $subId = [string]$idProp.Value }
                                    } catch { }
                                }
                            }
                        }
                        if ($subId -and ($knownIds -contains $subId)) {
                            Add-CheckResult 'store-preflight' 'PASS' "resumable own Store draft $subId"
                        } else {
                            $who = if ($subId) { " $subId" } else { '' }
                            Add-CheckResult 'store-preflight' 'BLOCK' "pending Store submission$who is not in dev/release-verdicts/; clear it in Partner Center"
                        }
                    } else {
                        Add-CheckResult 'store-preflight' 'BLOCK' "Store preflight refused: $refusal"
                    }
                }
            }
        }
    }

    $exitCode = 0
    if ($blockers.Count -gt 0) {
        $onlyManualBlock = $manualStoreUnavailable -and ($blockers.Count -eq @($checks | Where-Object { $_.Status -eq 'BLOCK' -and $_.Name -in @('msstore-expiry', 'store-preflight') }).Count)
        $exitCode = if ($onlyManualBlock) { 2 } else { 1 }
    } elseif ($warnings.Count -gt 0) {
        $exitCode = 3
    }

    return [pscustomobject]@{
        Ok            = ($blockers.Count -eq 0)
        HasWarnings   = ($warnings.Count -gt 0)
        ExitCode      = $exitCode
        Checks        = $checks.ToArray()
        Blockers      = $blockers.ToArray()
        Warnings      = $warnings.ToArray()
        Expiries      = $expiries
        OpenWingetPrs = $openWingetPrs
    }
}
