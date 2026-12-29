<#
.SYNOPSIS
  Resumable desktop release-publish chain orchestrator (D2HTML-0280).

.DESCRIPTION
  Executes (or dry-runs) the approved desktop release chain from tag push through GitHub Release,
  executable/zip verification, universal installer, Microsoft Store submission, winget PR, and
  release ledger probe. Defaults to dry-run unless -Publish is given. Saves per-step state in
  temp/release-chain/<version>.json and skips already completed steps on rerun.
#>

$script:ChainAccessLib = Join-Path $PSScriptRoot 'release-access.ps1'
# native-guard: loads helper library before the FileDO wrapper is loaded
if ((Test-Path -LiteralPath $script:ChainAccessLib) -and -not (Get-Command Invoke-ReleaseAccessCheck -ErrorAction SilentlyContinue)) {
    . $script:ChainAccessLib
}
$script:ChainFileDoLib = Join-Path $PSScriptRoot 'filedo-cli.ps1'
# native-guard: loads the FileDO wrapper library itself
if ((Test-Path -LiteralPath $script:ChainFileDoLib) -and -not (Get-Command Get-FileDoSha256 -ErrorAction SilentlyContinue)) {
    . $script:ChainFileDoLib
}

function Test-ChainPath([string]$Path, [string]$Type = 'Any') {
    if (Get-Command Test-FileDoPath -ErrorAction SilentlyContinue) {
        try { return Test-FileDoPath -Path $Path -PathType $Type } catch { }
    }
    return Test-Path -LiteralPath $Path -PathType $Type # native-guard: fallback when the library is absent or filedo exists failed
}

function Read-ChainText {
    param([Parameter(Mandatory)][string]$Path, [Text.Encoding]$Encoding = [Text.Encoding]::UTF8)
    if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) { return (Read-FileDoText -Path $Path) }
    return [IO.File]::ReadAllText($Path, $Encoding)
}

function Write-ChainText {
    param([Parameter(Mandatory)][string]$Path, [Parameter(Mandatory)][AllowEmptyString()][string]$Content, [Text.Encoding]$Encoding = ([System.Text.UTF8Encoding]::new($false)))
    if (Get-Command Write-FileDoText -ErrorAction SilentlyContinue) { Write-FileDoText -Path $Path -Content $Content -Replace; return }
    [IO.File]::WriteAllText($Path, $Content, $Encoding)
}

function Get-ReleaseChainStatePath {
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
        [Parameter(Mandatory)][string]$Version,
        [string]$StateDir
    )
    $dir = if ($StateDir) { $StateDir } else { Join-Path $RepoRoot 'temp/release-chain' }
    return (Join-Path $dir "$Version.json")
}

function Read-ReleaseChainState {
    param([Parameter(Mandatory)][string]$Path)
    if (-not (Test-ChainPath -Path $Path -Type Leaf)) { return $null }
    $raw = Read-ChainText -Path $Path
    $obj = $raw | ConvertFrom-Json
    $ht = @{
        version       = [string]$obj.version
        tag           = [string]$obj.tag
        channels      = @($obj.channels)
        status        = [string]$obj.status
        failedStep    = [string]$obj.failedStep
        failureReason = [string]$obj.failureReason
        updatedAt     = [string]$obj.updatedAt
        artifacts     = @{}
        steps         = @{}
    }
    if ($obj.artifacts) {
        foreach ($p in $obj.artifacts.PSObject.Properties) { $ht.artifacts[$p.Name] = $p.Value }
    }
    if ($obj.steps) {
        foreach ($p in $obj.steps.PSObject.Properties) {
            $stepInfo = @{}
            if ($p.Value) {
                foreach ($sp in $p.Value.PSObject.Properties) { $stepInfo[$sp.Name] = $sp.Value }
            }
            $ht.steps[$p.Name] = $stepInfo
        }
    }
    return $ht
}

function Write-ReleaseChainState {
    param(
        [Parameter(Mandatory)][string]$Path,
        [Parameter(Mandatory)][hashtable]$State
    )
    $dir = Split-Path -Parent $Path
    if (-not (Test-ChainPath -Path $dir -Type Container)) {
        if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) { New-FileDoDirectory -Path $dir }
        else { [void][IO.Directory]::CreateDirectory($dir) }
    }
    $State.updatedAt = (Get-Date).ToUniversalTime().ToString('o')
    $json = ($State | ConvertTo-Json -Depth 10) -replace '\r\n', "`n"
    Write-ChainText -Path $Path -Content ($json + "`n")
}

function Find-LatestUnfinishedReleaseState {
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
        [string]$StateDir
    )
    $dir = if ($StateDir) { $StateDir } else { Join-Path $RepoRoot 'temp/release-chain' }
    if (-not (Test-ChainPath -Path $dir -Type Container)) { return $null }
    $useFileDoList = (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) -and
        (Get-Command Test-FileDoCliOperation -ErrorAction SilentlyContinue) -and
        (Get-Command Test-FileDoCliOption -ErrorAction SilentlyContinue) -and
        (Test-FileDoCliOperation 'exists') -and
        (Test-FileDoCliOption 'wait' '--for')
    $files = if ($useFileDoList) {
        @(Get-FileDoFiles -Path $dir -Name '*.json' -Depth 1 -Sort mtime -Descending | Sort-Object LastWriteTimeUtc -Descending)
    } else {
        @(Get-ChildItem -LiteralPath $dir -Filter '*.json' -File -ErrorAction SilentlyContinue | Sort-Object LastWriteTimeUtc -Descending)
    }
    foreach ($f in $files) {
        try {
            $st = Read-ReleaseChainState $f.FullName
            if ($st -and $st.status -ne 'done' -and $st.version) { return $st.version }
        } catch { }
    }
    return $null
}

function Resolve-TargetReleaseVersion {
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
        [string]$ExplicitVersion,
        [switch]$Resume,
        [string]$StateDir
    )
    if ($ExplicitVersion) { return $ExplicitVersion }
    if ($Resume) {
        $unfinished = Find-LatestUnfinishedReleaseState -RepoRoot $RepoRoot -StateDir $StateDir
        if ($unfinished) { return $unfinished }
    }
    $rnPath = Join-Path $RepoRoot 'docs/release-notes.json'
    if (Test-ChainPath -Path $rnPath -Type Leaf) {
        try {
            $rn = Read-ChainText -Path $rnPath | ConvertFrom-Json
            if ($rn.releases -and $rn.releases.Count -gt 0) {
                $cand = [string]$rn.releases[0].version
                & git -C $RepoRoot rev-parse --verify --quiet "refs/tags/v$cand^{commit}" 2>$null | Out-Null
                if ($LASTEXITCODE -ne 0) { return $cand }
            }
        } catch { }
    }
    $now = Get-Date
    return ('{0}.{1:D2}{2:D2}.{3:D4}' -f [int]$now.ToString('yy'), [int]$now.ToString('MM'), [int]$now.ToString('dd'), [int]$now.ToString('HHmm'))
}

function Update-WingetManifests {
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
        [Parameter(Mandatory)][string]$Version,
        [Parameter(Mandatory)][string]$InstallerUrl,
        [Parameter(Mandatory)][string]$InstallerSha256,
        [Parameter(Mandatory)][string]$StagingDir
    )

    $wingetDir = Join-Path $RepoRoot 'publishing/winget'
    $yamlFiles = if (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) {
        @(Get-FileDoFiles -Path $wingetDir -Name '*.yaml' -Depth 1 -Sort name)
    } else {
        @(Get-ChildItem -LiteralPath $wingetDir -Filter '*.yaml' -File | Sort-Object Name)
    }
    if ($yamlFiles.Count -ne 15) {
        throw "Expected 15 flat YAML manifests in $wingetDir, found $($yamlFiles.Count)"
    }

    $m = [regex]::Match($Version, '^(\d{2})\.(\d{2})(\d{2})\.\d{4}$')
    if (-not $m.Success) { throw "Invalid version stamp '$Version' for winget ReleaseDate" }
    $releaseDate = "20$($m.Groups[1].Value)-$($m.Groups[2].Value)-$($m.Groups[3].Value)"
    $releaseNotesUrl = "https://github.com/SerZhyAle/doc-html-translate/releases/tag/v$Version"
    $utf8NoBom = [System.Text.UTF8Encoding]::new($false)

    $prevVersion = ''
    $verFile = Join-Path $wingetDir 'SerZhyAle.DocHtmlTranslate.yaml'
    if (Test-ChainPath -Path $verFile -Type Leaf) {
        $verContent = Read-ChainText -Path $verFile -Encoding $utf8NoBom
        $vm = [regex]::Match($verContent, '(?m)^PackageVersion:\s*"?([^"\r\n]+)"?\s*$')
        if ($vm.Success) { $prevVersion = $vm.Groups[1].Value.Trim() }
    }

    if (Test-ChainPath -Path $StagingDir) {
        if (Get-Command Remove-FileDoItem -ErrorAction SilentlyContinue) { Remove-FileDoItem -Path $StagingDir -Permanent -IgnoreErrors }
        else { Remove-Item -LiteralPath $StagingDir -Recurse -Force -ErrorAction SilentlyContinue }
    }
    if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) { New-FileDoDirectory -Path $StagingDir }
    else { [void][IO.Directory]::CreateDirectory($StagingDir) }

    foreach ($yf in $yamlFiles) {
        $text = Read-ChainText -Path $yf.FullName -Encoding $utf8NoBom
        $text = [regex]::Replace($text, '(?m)^PackageVersion:\s*.*$', "PackageVersion: `"$Version`"")
        if ($yf.Name -eq 'SerZhyAle.DocHtmlTranslate.installer.yaml') {
            $text = [regex]::Replace($text, '(?m)^(\s*InstallerUrl:\s*).*$', "`${1}$InstallerUrl")
            $text = [regex]::Replace($text, '(?m)^(\s*InstallerSha256:\s*).*$', "`${1}$($InstallerSha256.ToUpperInvariant())")
            $text = [regex]::Replace($text, '(?m)^(\s*ReleaseDate:\s*).*$', "`${1}$releaseDate")
        } elseif ($yf.Name -eq 'SerZhyAle.DocHtmlTranslate.locale.en-US.yaml') {
            $text = [regex]::Replace($text, '(?m)^(\s*ReleaseNotesUrl:\s*).*$', "`${1}$releaseNotesUrl")
        }
        $crlf = [regex]::Replace($text, '\r\n|\n|\r', "`r`n")
        Write-ChainText -Path $yf.FullName -Content $crlf -Encoding $utf8NoBom
        Write-ChainText -Path (Join-Path $StagingDir $yf.Name) -Content $crlf -Encoding $utf8NoBom
    }

    $stagedNonYaml = if (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) {
        @(Get-FileDoFiles -Path $StagingDir -Depth 1 | Where-Object { [IO.Path]::GetExtension($_.Name) -ne '.yaml' })
    } else {
        @(Get-ChildItem -LiteralPath $StagingDir -File | Where-Object { $_.Extension -ne '.yaml' })
    }
    $stagedDirs = if (Get-Command Get-FileDoDirs -ErrorAction SilentlyContinue) {
        @(Get-FileDoDirs -Path $StagingDir -Depth 1)
    } else {
        @(Get-ChildItem -LiteralPath $StagingDir -Directory)
    }
    if ($stagedNonYaml.Count -gt 0 -or $stagedDirs.Count -gt 0) {
        throw "Winget staging folder $StagingDir must contain only flat .yaml files"
    }

    return [pscustomobject]@{
        PreviousVersion = $prevVersion
        Count           = $yamlFiles.Count
        StagingDir      = $StagingDir
    }
}

function New-WingetPrBody {
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
        [Parameter(Mandatory)][string]$Version,
        [string]$PreviousVersion,
        [string]$UpstreamUrl,
        [hashtable]$ToolOverrides = @{}
    )

    $bullets = @()
    $rnPath = Join-Path $RepoRoot 'docs/release-notes.json'
    if (Test-ChainPath -Path $rnPath -Type Leaf) {
        try {
            $rn = Read-ChainText -Path $rnPath | ConvertFrom-Json
            $rec = @($rn.releases | Where-Object { $_.version -eq $Version } | Select-Object -First 1)
            if ($rec -and $rec.notes -and $rec.notes.en) {
                $bullets = @($rec.notes.en | ForEach-Object { "- $_" })
            }
        } catch { }
    }
    $notesBlock = if ($bullets.Count -gt 0) { $bullets -join "`n" } else { "- Release $Version" }
    $verSummary = if ($PreviousVersion -and $PreviousVersion -ne $Version) { "$PreviousVersion -> $Version" } else { $Version }

    $summaryHeader = @(
        "Update ``SerZhyAle.DocHtmlTranslate`` ($verSummary).",
        "",
        "- **Upstream release:** $UpstreamUrl",
        "- **Verification:** ``winget validate --manifest`` passed; SHA256 verified via local ``winget install --manifest``.",
        "",
        "### What's new",
        $notesBlock,
        ""
    ) -join "`n"

    $tplRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('api', 'repos/microsoft/winget-pkgs/contents/.github/PULL_REQUEST_TEMPLATE.md', '--jq', '.content') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
    $templateText = ''
    if ($tplRes.Code -eq 0 -and -not [string]::IsNullOrWhiteSpace($tplRes.Text)) {
        try {
            $b64 = ($tplRes.Text -replace '\s+', '')
            $bytes = [Convert]::FromBase64String($b64)
            $templateText = [Text.Encoding]::UTF8.GetString($bytes)
        } catch {
            $templateText = ''
        }
    }

    if ($templateText) {
        $body = $templateText
        $body = [regex]::Replace($body, '\[\s\]\s*Have you signed the.*?Contributor License Agreement.*?\?', '[x] Have you signed the [Contributor License Agreement](https://cla.opensource.microsoft.com/)?')
        $body = [regex]::Replace($body, '\[\s\]\s*Have you checked that there aren''t other open.*?pull requests.*?\?', '[x] Have you checked that there aren''t other open [pull requests](https://github.com/microsoft/winget-pkgs/pulls) for the same update/change?')
        $body = [regex]::Replace($body, '\[\s\]\s*This PR only modifies one.*?manifest.*?', '[x] This PR only modifies one (1) manifest.')
        $body = [regex]::Replace($body, '\[\s\]\s*Have you validated your manifest locally with.*?winget validate.*?\?', '[x] Have you validated your manifest locally with `winget validate --manifest <path>`?')
        $body = [regex]::Replace($body, '\[\s\]\s*Have you tested your manifest locally with.*?winget install.*?\?', '[x] Have you tested your manifest locally with `winget install --manifest <path>`?')
        $body = [regex]::Replace($body, '\[\s\]\s*Does your manifest conform to all.*?1\.12.*?schemas.*?\?', '[x] Does your manifest conform to all the [1.12 schema](https://github.com/microsoft/winget-pkgs/tree/master/doc/manifest/schema/1.12.0) requirements?')
        $body = [regex]::Replace($body, '(?i)###### Description of changes', "###### Description of changes`n`n$summaryHeader")
        if ($body -notmatch [regex]::Escape($UpstreamUrl)) {
            $body = "$summaryHeader`n$body"
        }
        $body = [regex]::Replace($body, '(?m)^Resolves\s+#.*$', 'N/A (routine release update)')
        return $body
    }

    return @(
        $summaryHeader,
        "### Checklist",
        "- [x] Signed Microsoft CLA",
        "- [x] Checked there are no other open pull requests for SerZhyAle.DocHtmlTranslate",
        "- [x] Modifies only one (1) manifest",
        "- [x] Validated locally with ``winget validate --manifest``",
        "- [x] Installed and verified SHA256 locally with ``winget install --manifest``",
        "- Linked issue: N/A"
    ) -join "`n"
}

function Submit-WingetForkBranchPr {
    <#
      Opens the winget PR without syncing the fork (D2HTML-0493). wingetcreate syncs the fork first, and GitHub refuses
      that sync when upstream commits touch workflow files and the token lacks the 'workflow' scope. A branch on the
      fork's own (old) head that only adds the manifests needs neither the sync nor the scope.
    #>
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
        [Parameter(Mandatory)][string]$Version,
        [Parameter(Mandatory)][string]$ManifestDir,
        [hashtable]$ToolOverrides = @{}
    )

    $fork = 'SerZhyAle/winget-pkgs'
    $branch = "SerZhyAle.DocHtmlTranslate-$Version"
    $title = "New version: SerZhyAle.DocHtmlTranslate version $Version"

    function Invoke-ForkGh([string[]]$GhArgs, $Body) {
        $call = @{ ToolKey = 'Gh'; DefaultExe = 'gh'; Arguments = $GhArgs; WorkingDir = $RepoRoot; ToolOverrides = $ToolOverrides }
        if ($null -ne $Body) {
            $call['Arguments'] = $GhArgs + @('--input', '-')
            $call['StdinText'] = ConvertTo-Json -InputObject $Body -Depth 6 -Compress
        }
        $res = Invoke-AccessTool @call
        if ($res.Code -ne 0) { throw "gh $($GhArgs -join ' ') failed (exit $($res.Code)): $($res.Text)" }
        return ([string]$res.Text).Trim()
    }

    try {
        # A PR built on the fork head carries every commit the fork has and upstream does not
        $ahead = Invoke-ForkGh @('api', 'repos/microsoft/winget-pkgs/compare/master...SerZhyAle:master', '--jq', '.ahead_by')
        if ($ahead -ne '0') { throw "$fork master is not a plain ancestor of upstream (ahead_by='$ahead'); a PR built on it would carry those commits" }
        $base = Invoke-ForkGh @('api', "repos/$fork/git/ref/heads/master", '--jq', '.object.sha')
        $baseTree = Invoke-ForkGh @('api', "repos/$fork/git/commits/$base", '--jq', '.tree.sha')

        $files = if (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) {
            @(Get-FileDoFiles -Path $ManifestDir -Name '*.yaml' -Depth 1 -Sort name)
        } else {
            @(Get-ChildItem -LiteralPath $ManifestDir -Filter '*.yaml' -File | Sort-Object Name)
        }
        if ($files.Count -ne 15) { throw "expected 15 manifests in $ManifestDir, found $($files.Count)" }
        $tree = @(foreach ($f in $files) {
                @{
                    path    = "manifests/s/SerZhyAle/DocHtmlTranslate/$Version/$($f.Name)"
                    mode    = '100644'
                    type    = 'blob'
                    content = [Text.Encoding]::UTF8.GetString([IO.File]::ReadAllBytes($f.FullName)) # native-guard: exact bytes (CRLF kept) for the GitHub API upload
                }
            })

        $newTree = Invoke-ForkGh @('api', "repos/$fork/git/trees", '--method', 'POST', '--jq', '.sha') @{ base_tree = $baseTree; tree = $tree }
        $commit = Invoke-ForkGh @('api', "repos/$fork/git/commits", '--method', 'POST', '--jq', '.sha') @{ message = $title; tree = $newTree; parents = @($base) }
        try {
            $null = Invoke-ForkGh @('api', "repos/$fork/git/refs", '--method', 'POST') @{ ref = "refs/heads/$branch"; sha = $commit }
        } catch {
            if ($_.Exception.Message -notmatch 'Reference already exists') { throw }
            # Left by an earlier run of this step for the same version
            $null = Invoke-ForkGh @('api', "repos/$fork/git/refs/heads/$branch", '--method', 'PATCH') @{ sha = $commit; force = $true }
        }

        # The caller replaces this body with the filled-in template
        $out = Invoke-ForkGh @('pr', 'create', '--repo', 'microsoft/winget-pkgs', '--head', "SerZhyAle:$branch", '--base', 'master', '--title', $title, '--body', $title)
        return @{ Code = 0; Text = $out }
    } catch {
        return @{ Code = 1; Text = "fork-branch route: $($_.Exception.Message)" }
    }
}

function Invoke-ChainRepoScript {
    param(
        [Parameter(Mandatory)][object]$Target,
        [hashtable]$Arguments = @{},
        [string]$WorkingDir
    )
    $pushed = $false
    if ($WorkingDir) {
        Push-Location $WorkingDir
        $pushed = $true
    }
    $prevEap = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $global:LASTEXITCODE = 0
        if ($Target -is [scriptblock]) {
            $res = & $Target $Arguments
            if ($res -is [hashtable] -and $res.ContainsKey('Code')) {
                return @{ Code = [int]$res.Code; Text = ([string]$res.Text).Trim() }
            }
            $code = if ($null -ne $LASTEXITCODE) { [int]$LASTEXITCODE } elseif ($?) { 0 } else { 1 }
            $txt = (@($res) | ForEach-Object { "$_" }) -join "`n"
            return @{ Code = $code; Text = $txt.Trim() }
        }
        $out = @(& ([string]$Target) @Arguments *>&1 | ForEach-Object { "$_" })
        $code = if ($LASTEXITCODE -gt 0) { $LASTEXITCODE } elseif ($?) { 0 } elseif ($LASTEXITCODE -lt 0) { -$LASTEXITCODE } else { 1 }
        return @{ Code = $code; Text = ($out -join "`n").Trim() }
    } catch {
        return @{ Code = 1; Text = $_.Exception.Message }
    } finally {
        $ErrorActionPreference = $prevEap
        if ($pushed) { Pop-Location }
    }
}

function Invoke-ChainLedger {
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
        [Parameter(Mandatory)][string[]]$Arguments,
        [hashtable]$ToolOverrides = @{}
    )
    $target = if ($ToolOverrides -and $ToolOverrides.ContainsKey('ReleaseLedgerScript')) {
        $ToolOverrides['ReleaseLedgerScript']
    } else {
        Join-Path $RepoRoot 'scripts/release-ledger.ps1'
    }
    if (-not $target) { return @{ Code = 0; Text = '' } }
    if ($target -is [scriptblock]) {
        return (Invoke-AccessTool -ToolKey 'ReleaseLedgerScript' -DefaultExe 'pwsh' -Arguments $Arguments -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides)
    }
    $pwshPath = if (Get-Command Get-FileDoProcessPath -ErrorAction SilentlyContinue) { Get-FileDoProcessPath -ProcessId $PID } else { (Get-Process -Id $PID).Path }
    if (-not $pwshPath) { $pwshPath = 'pwsh' }
    return (Invoke-AccessTool -ToolKey '_LedgerPwsh' -DefaultExe $pwshPath -Arguments (@('-NoProfile', '-File', [string]$target) + $Arguments) -WorkingDir $RepoRoot -ToolOverrides @{})
}

function Test-ReleaseAssetsComplete {
    param(
        [string[]]$AssetNames,
        [string]$Version
    )
    $expected = @(
        "doc-html-translate-$Version-windows-x64.exe",
        "doc-html-translate-$Version-windows-x64.exe.sha256",
        "doc-html-ui-$Version-windows-x64.exe",
        "doc-html-ui-$Version-windows-x64.exe.sha256",
        "doc-html-translate-$Version-windows-x64.zip",
        "doc-html-translate-$Version-windows-x64.zip.sha256",
        "THIRD-PARTY-NOTICES.txt",
        "THIRD-PARTY-NOTICES.txt.sha256"
    )
    foreach ($e in $expected) {
        if ($AssetNames -notcontains $e) { return $false }
    }
    return $true
}

function Test-StoreVerdictCommitted {
    param(
        [Parameter(Mandatory)][string]$VerdictsDir,
        [Parameter(Mandatory)][string]$Version
    )
    $msixVer = ConvertTo-MsixVersionStamp $Version
    $vFile = Join-Path $VerdictsDir "$msixVer.store-submission.jsonl"
    if (-not (Test-ChainPath -Path $vFile -Type Leaf)) { return $false }
    foreach ($line in ((Read-ChainText -Path $vFile) -split '\r?\n')) {
        if (-not $line.Trim()) { continue }
        try {
            $r = $line | ConvertFrom-Json
            if ($r.mode -eq 'committed') { return $true }
        } catch { }
    }
    return $false
}

function Invoke-ReleasePublishChain {
    param(
        [Parameter(Mandatory)][string]$RepoRoot,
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
        [int]$WarnDays = 14,
        [int]$WaitSeconds = 900,
        [Nullable[datetime]]$Now,
        [hashtable]$ToolOverrides = @{}
    )

    $validChannels = @('github', 'installer', 'winget', 'msstore')
    foreach ($ch in $Channels) {
        if ($validChannels -notcontains $ch) {
            Write-Host "Unknown channel '$ch'. Valid: $($validChannels -join ', ')" -ForegroundColor Red
            return [pscustomobject]@{ ExitCode = 2; Ok = $false; Mode = 'invalid'; FailedStep = 'args'; Reason = "unknown channel $ch"; ExecutedSteps = @(); SkippedSteps = @() }
        }
    }

    $isDryRun = [bool]$DryRun -or (-not [bool]$Publish)
    $Version = Resolve-TargetReleaseVersion -RepoRoot $RepoRoot -ExplicitVersion $Version -Resume:$Resume -StateDir $StateDir
    $tag = "v$Version"
    $releaseUrl = "https://github.com/SerZhyAle/doc-html-translate/releases/tag/$tag"
    $statePath = Get-ReleaseChainStatePath -RepoRoot $RepoRoot -Version $Version -StateDir $StateDir
    $existingState = Read-ReleaseChainState $statePath

    if (-not $existingState) {
        $existingState = @{
            version       = $Version
            tag           = $tag
            channels      = @($Channels)
            status        = 'in-progress'
            failedStep    = ''
            failureReason = ''
            updatedAt     = ''
            artifacts     = @{}
            steps         = @{}
        }
    } else {
        $existingState.channels = @($Channels)
    }

    $orderedSteps = [System.Collections.Generic.List[string]]::new()
    $orderedSteps.Add('access-check')
    $orderedSteps.Add('tag-push')
    $orderedSteps.Add('github-wait')
    $orderedSteps.Add('verify-assets')
    if ($Channels -contains 'installer') { $orderedSteps.Add('installer') }
    if ($Channels -contains 'msstore')   { $orderedSteps.Add('store-submit') }
    if ($Channels -contains 'winget')    { $orderedSteps.Add('winget-submit') }
    $orderedSteps.Add('release-record')

    if (($Channels -contains 'installer' -or $Channels -contains 'winget') -and ($Channels -notcontains 'github')) {
        $ghDone = $existingState.steps.ContainsKey('github-wait') -and $existingState.steps['github-wait'].status -eq 'done'
        if (-not $ghDone) {
            $relProbe = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('release', 'view', $tag, '--json', 'tagName') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
            if ($relProbe.Code -ne 0) {
                $msg = 'installer and winget require github in -Channels unless GitHub Release is already live'
                Write-Host "refused: $msg" -ForegroundColor Red
                return [pscustomobject]@{ ExitCode = 1; Ok = $false; Mode = $(if ($isDryRun) { 'dry-run' } else { 'publish' }); Version = $Version; FailedStep = 'args'; Reason = $msg; ExecutedSteps = @(); SkippedSteps = @() }
            }
        }
    }

    $isStepDone = {
        param([string]$StepName)
        if (-not $existingState.steps.ContainsKey($StepName)) { return $false }
        $st = [string]$existingState.steps[$StepName].status
        if ($st -eq 'done') { return $true }
        if ($StepName -eq 'store-submit' -and $st -eq 'manual' -and $AllowManualStore) { return $true }
        return $false
    }

    $remainingSteps = @($orderedSteps | Where-Object { $_ -ne 'access-check' -and -not (& $isStepDone $_) })
    $skippedSteps = @($orderedSteps | Where-Object { $_ -ne 'access-check' -and (& $isStepDone $_) })

    Write-Host ""
    Write-Host ("=== DESKTOP RELEASE CHAIN ({0}) - {1} ({2}) ===" -f $(if ($isDryRun) { 'DRY-RUN' } else { 'PUBLISH' }), $Version, $tag) -ForegroundColor Cyan
    Write-Host ("  channels : {0}" -f ($Channels -join ', '))
    Write-Host ("  state    : {0}" -f $statePath)
    Write-Host ""

    # Step 1: Upfront read-only access check (scoped to remaining steps)
    $access = Invoke-ReleaseAccessCheck -RepoRoot $RepoRoot -Version $Version -Channels $Channels `
        -RemainingSteps $remainingSteps -StoreCredentialExpiry $StoreCredentialExpiry `
        -AllowManualStore:$AllowManualStore -IncludeExtensionKeys:$IncludeExtensionKeys `
        -WarnDays $WarnDays -Now $Now -ToolOverrides $ToolOverrides

    foreach ($c in $access.Checks) {
        $col = switch ($c.Status) { 'PASS' { 'Green' } 'WARN' { 'Yellow' } 'BLOCK' { 'Red' } default { 'Gray' } }
        Write-Host ("  [{0,-5}] {1,-24} {2}" -f $c.Status, $c.Name, $c.Message) -ForegroundColor $col
    }
    Write-Host ""

    if (-not $access.Ok) {
        $reason = ($access.Blockers -join '; ')
        Write-Host "STOPPED at access-check before any publishing mutation: $reason" -ForegroundColor Red
        return [pscustomobject]@{
            ExitCode      = $access.ExitCode
            Ok            = $false
            Mode          = $(if ($isDryRun) { 'dry-run' } else { 'publish' })
            Version       = $Version
            FailedStep    = 'access-check'
            Reason        = $reason
            ExecutedSteps = @()
            SkippedSteps  = $skippedSteps
            Access        = $access
            StatePath     = $statePath
        }
    }

    $stepDescriptions = @{
        'access-check'   = 'Verify keys, expiries, sign-ins, gate evidence, contract gate, and Store preflight'
        'tag-push'       = "Push main if ahead, create annotated tag $tag, push origin $tag"
        'github-wait'    = "Wait for release.yml on $tag, verify 8 CI assets, record github live"
        'verify-assets'  = "Download exes/zip to temp/release-$Version, verify-exe-version, verify zip SHA256"
        'installer'      = "Build setup-$Version.exe via build-installer.ps1 -Tag $tag, upload with .sha256, record installer live"
        'store-submit'   = "Run scripts/store/submit-submission.ps1 -Tag $tag -Commit (13-language notes)"
        'winget-submit'  = "Re-stamp 15 winget YAMLs (CRLF), validate + local install test, submit/update winget PR + body"
        'release-record' = 'Run scripts/release-ledger.ps1 probe and print release summary'
    }

    if ($isDryRun) {
        foreach ($s in $orderedSteps) {
            if ($s -ne 'access-check' -and (& $isStepDone $s)) {
                Write-Host ("  [SKIP already done] {0,-15} {1}" -f $s, $stepDescriptions[$s]) -ForegroundColor DarkGray
            } else {
                Write-Host ("  [WOULD RUN]         {0,-15} {1}" -f $s, $stepDescriptions[$s]) -ForegroundColor Gray
            }
        }
        Write-Host ""
        Write-Host "Dry-run complete: nothing was pushed, built, uploaded, or recorded. Pass -Publish to run." -ForegroundColor Green
        return [pscustomobject]@{
            ExitCode      = 0
            Ok            = $true
            Mode          = 'dry-run'
            Version       = $Version
            FailedStep    = ''
            Reason        = ''
            ExecutedSteps = @()
            SkippedSteps  = $skippedSteps
            Access        = $access
            StatePath     = $statePath
        }
    }

    $executed = [System.Collections.Generic.List[string]]::new()
    $existingState.steps['access-check'] = @{ status = 'done'; at = (Get-Date).ToUniversalTime().ToString('o'); note = 'passed' }
    $existingState.status = 'in-progress'
    $existingState.failedStep = ''
    $existingState.failureReason = ''
    Write-ReleaseChainState -Path $statePath -State $existingState

    $workDir = Join-Path $RepoRoot "temp/release-$Version"
    if (-not (Test-ChainPath -Path $workDir -Type Container)) {
        if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) { New-FileDoDirectory -Path $workDir }
        else { [void][IO.Directory]::CreateDirectory($workDir) }
    }
    $verdictsDir = if ($ToolOverrides -and $ToolOverrides.ContainsKey('VerdictsDir')) { [string]$ToolOverrides['VerdictsDir'] } else { Join-Path $RepoRoot 'dev/release-verdicts' }

    function Fail-ChainStep([string]$StepName, [int]$Code, [string]$RawMessage) {
        $safeMsg = Format-SanitizedReleaseText $RawMessage
        $existingState.status = 'failed'
        $existingState.failedStep = $StepName
        $existingState.failureReason = $safeMsg
        $existingState.steps[$StepName] = @{ status = 'failed'; at = (Get-Date).ToUniversalTime().ToString('o'); note = $safeMsg }
        Write-ReleaseChainState -Path $statePath -State $existingState
        Write-Host ""
        Write-Host "FAILED at step '$StepName' (exit $Code): $safeMsg" -ForegroundColor Red
        Write-Host "Rerun from this step with:" -ForegroundColor Yellow
        Write-Host "  ./scripts/publish-release.ps1 -Version $Version -Publish" -ForegroundColor Gray
        return [pscustomobject]@{
            ExitCode      = $Code
            Ok            = $false
            Mode          = 'publish'
            Version       = $Version
            FailedStep    = $StepName
            Reason        = $safeMsg
            ExecutedSteps = $executed.ToArray()
            SkippedSteps  = $skippedSteps
            Access        = $access
            StatePath     = $statePath
        }
    }

    foreach ($step in $remainingSteps) {
        Write-Host "--> [$step] $($stepDescriptions[$step])" -ForegroundColor Yellow

        switch ($step) {
            'tag-push' {
                $executed.Add($step)
                $aheadRes = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('rev-list', '--count', 'origin/main..main') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                if ($aheadRes.Code -eq 0 -and $aheadRes.Text -match '^\d+$' -and [int]$aheadRes.Text -gt 0) {
                    $pushMain = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('push', 'origin', 'main') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                    if ($pushMain.Code -ne 0) { return (Fail-ChainStep $step $pushMain.Code "git push origin main failed: $($pushMain.Text)") }
                }

                $headSha = (Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('rev-parse', 'HEAD') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides).Text.Trim()
                $localTag = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('rev-parse', '--verify', '--quiet', "refs/tags/$tag^{commit}") -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                if ($localTag.Code -ne 0 -or -not $localTag.Text.Trim()) {
                    $tagCmd = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('tag', '-a', $tag, '-m', "Release $tag") -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                    if ($tagCmd.Code -ne 0) { return (Fail-ChainStep $step $tagCmd.Code "git tag failed: $($tagCmd.Text)") }
                } elseif ($localTag.Text.Trim() -ne $headSha) {
                    return (Fail-ChainStep $step 1 "local tag $tag points to $($localTag.Text.Trim()), not HEAD $headSha")
                }

                $remoteTag = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('ls-remote', '--tags', 'origin', "refs/tags/$tag") -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                if ($remoteTag.Code -ne 0 -or -not $remoteTag.Text.Trim()) {
                    $pushTag = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('push', 'origin', $tag) -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                    if ($pushTag.Code -ne 0) { return (Fail-ChainStep $step $pushTag.Code "git push origin $tag failed: $($pushTag.Text)") }
                }
                $existingState.steps[$step] = @{ status = 'done'; at = (Get-Date).ToUniversalTime().ToString('o'); note = "pushed $tag" }
                Write-ReleaseChainState -Path $statePath -State $existingState
            }

            'github-wait' {
                $executed.Add($step)
                $assetsOk = $false
                $relCheck = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('release', 'view', $tag, '--json', 'assets') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                if ($relCheck.Code -eq 0 -and $relCheck.Text) {
                    try {
                        $relObj = $relCheck.Text | ConvertFrom-Json
                        $names = @($relObj.assets | ForEach-Object { [string]$_.name })
                        if (Test-ReleaseAssetsComplete $names $Version) { $assetsOk = $true }
                    } catch { }
                }

                if (-not $assetsOk) {
                    $runId = $null
                    $deadline = (Get-Date).AddSeconds([Math]::Max(5, $WaitSeconds))
                    do {
                        $runRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('run', 'list', '--workflow', 'release.yml', '--branch', $tag, '--json', 'databaseId,status,conclusion,headBranch', '--limit', '5') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                        if ($runRes.Code -eq 0 -and $runRes.Text) {
                            try {
                                $runs = @($runRes.Text | ConvertFrom-Json)
                                $match = @($runs | Where-Object { $_.headBranch -eq $tag -or -not $_.headBranch } | Select-Object -First 1)
                                if ($match) { $runId = [string]$match.databaseId; break }
                            } catch { }
                        }
                        if (-not ($ToolOverrides.ContainsKey('Gh'))) {
                            if (Get-Command Wait-FileDoDuration -ErrorAction SilentlyContinue) { Wait-FileDoDuration -Duration '5s' }
                            else { Start-Sleep -Seconds 5 }
                        } else { break }
                    } while ((Get-Date) -lt $deadline)

                    if (-not $runId) {
                        return (Fail-ChainStep $step 1 "no GitHub Actions release.yml run found for tag $tag")
                    }
                    $watchRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('run', 'watch', $runId, '--exit-status') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                    if ($watchRes.Code -ne 0) {
                        return (Fail-ChainStep $step $watchRes.Code "gh run watch $runId failed: $($watchRes.Text)")
                    }
                    $relAfter = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('release', 'view', $tag, '--json', 'assets') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                    if ($relAfter.Code -ne 0 -or -not $relAfter.Text) {
                        return (Fail-ChainStep $step 1 "GitHub Release $tag not found after workflow completion")
                    }
                    try {
                        $relObjAfter = $relAfter.Text | ConvertFrom-Json
                        $namesAfter = @($relObjAfter.assets | ForEach-Object { [string]$_.name })
                        if (-not (Test-ReleaseAssetsComplete $namesAfter $Version)) {
                            return (Fail-ChainStep $step 1 "GitHub Release $tag is missing expected CI assets (found: $($namesAfter -join ', '))")
                        }
                    } catch {
                        return (Fail-ChainStep $step 1 "could not parse gh release view assets JSON: $($_.Exception.Message)")
                    }
                }

                $null = Invoke-ChainLedger -RepoRoot $RepoRoot -Arguments @('publish', '-Key', 'github', '-Version', $Version, '-State', 'live', '-Ref', $tag, '-Url', $releaseUrl) -ToolOverrides $ToolOverrides
                $existingState.steps[$step] = @{ status = 'done'; at = (Get-Date).ToUniversalTime().ToString('o'); note = "release $tag verified (8 CI assets)" }
                Write-ReleaseChainState -Path $statePath -State $existingState
            }

            'verify-assets' {
                $executed.Add($step)
                $dlExe = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('release', 'download', $tag, '-p', '*.exe', '-D', $workDir, '--clobber') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                if ($dlExe.Code -ne 0) { return (Fail-ChainStep $step $dlExe.Code "gh release download *.exe failed: $($dlExe.Text)") }

                $zipName = "doc-html-translate-$Version-windows-x64.zip"
                $dlZip = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('release', 'download', $tag, '-p', $zipName, '-p', "$zipName.sha256", '-D', $workDir, '--clobber') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                if ($dlZip.Code -ne 0) { return (Fail-ChainStep $step $dlZip.Code "gh release download zip failed: $($dlZip.Text)") }

                $exePaths = if (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) {
                    @(Get-FileDoFiles -Path $workDir -Name '*.exe' -Depth 1 -Sort name | Where-Object { $_.Name -notlike '*setup*' } | Sort-Object Name | ForEach-Object { $_.FullName })
                } else {
                    @(Get-ChildItem -LiteralPath $workDir -Filter '*.exe' -File | Where-Object { $_.Name -notlike '*setup*' } | Sort-Object Name | ForEach-Object { $_.FullName })
                }
                if ($exePaths.Count -lt 2) {
                    return (Fail-ChainStep $step 1 "expected at least 2 downloaded executables in $workDir, found $($exePaths.Count)")
                }

                $vScript = if ($ToolOverrides.ContainsKey('VerifyExeScript')) { $ToolOverrides['VerifyExeScript'] } else { Join-Path $RepoRoot 'scripts/verify-exe-version.ps1' }
                $vRes = Invoke-ChainRepoScript -Target $vScript -Arguments @{ Path = $exePaths; Expect = $Version } -WorkingDir $RepoRoot
                if ($vRes.Code -ne 0) { return (Fail-ChainStep $step $vRes.Code "verify-exe-version failed: $($vRes.Text)") }

                $zipPath = Join-Path $workDir $zipName
                $zipShaPath = Join-Path $workDir "$zipName.sha256"
                if (-not (Test-ChainPath -Path $zipPath -Type Leaf) -or -not (Test-ChainPath -Path $zipShaPath -Type Leaf)) {
                    return (Fail-ChainStep $step 1 "downloaded zip or .sha256 missing in $workDir")
                }
                $actualZipSha = if (Get-Command Get-FileDoSha256 -ErrorAction SilentlyContinue) { Get-FileDoSha256 -Path $zipPath -Upper } else { (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToUpperInvariant() }
                $sidecarText = (Read-ChainText -Path $zipShaPath -Encoding ([Text.Encoding]::ASCII)).Trim()
                $expectedZipSha = ($sidecarText -split '\s+')[0].ToUpperInvariant()
                if ($actualZipSha -ne $expectedZipSha) {
                    return (Fail-ChainStep $step 1 "zip SHA256 mismatch: computed $actualZipSha != sidecar $expectedZipSha")
                }

                $existingState.artifacts['zipSha256'] = $actualZipSha
                $existingState.artifacts['zipUrl'] = "https://github.com/SerZhyAle/doc-html-translate/releases/download/$tag/$zipName"
                $existingState.steps[$step] = @{ status = 'done'; at = (Get-Date).ToUniversalTime().ToString('o'); note = "exes and zip SHA256 verified ($actualZipSha)" }
                Write-ReleaseChainState -Path $statePath -State $existingState
            }

            'installer' {
                $executed.Add($step)
                $setupName = "doc-html-translate-setup-$Version.exe"
                $setupShaName = "$setupName.sha256"
                $alreadyAttached = $false
                $relInst = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('release', 'view', $tag, '--json', 'assets') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                if ($relInst.Code -eq 0 -and $relInst.Text) {
                    try {
                        $names = @(($relInst.Text | ConvertFrom-Json).assets | ForEach-Object { [string]$_.name })
                        if (($names -contains $setupName) -and ($names -contains $setupShaName)) { $alreadyAttached = $true }
                    } catch { }
                }

                if (-not $alreadyAttached) {
                    $instScript = if ($ToolOverrides.ContainsKey('BuildInstallerScript')) { $ToolOverrides['BuildInstallerScript'] } else { Join-Path $RepoRoot 'scripts/build-installer.ps1' }
                    $instRes = Invoke-ChainRepoScript -Target $instScript -Arguments @{ Tag = $tag } -WorkingDir $RepoRoot
                    if ($instRes.Code -ne 0) { return (Fail-ChainStep $step $instRes.Code "build-installer.ps1 failed: $($instRes.Text)") }

                    $setupExe = Join-Path $RepoRoot "dist/$setupName"
                    if (-not (Test-ChainPath -Path $setupExe -Type Leaf)) {
                        return (Fail-ChainStep $step 1 "installer executable missing after build: $setupExe")
                    }
                    $setupSha = if (Get-Command Get-FileDoSha256 -ErrorAction SilentlyContinue) { Get-FileDoSha256 -Path $setupExe -Upper } else { (Get-FileHash -LiteralPath $setupExe -Algorithm SHA256).Hash.ToUpperInvariant() }
                    # Keep .sha256 in gitignored temp/release-<ver>/ so dist/ never leaves an untracked file before Store build-msix.ps1 -Tag
                    $setupShaPath = Join-Path $workDir $setupShaName
                    Write-ChainText -Path $setupShaPath -Content "$setupSha  $setupName`n" -Encoding ([Text.Encoding]::ASCII)

                    $upRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('release', 'upload', $tag, $setupExe, $setupShaPath, '--clobber') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                    if ($upRes.Code -ne 0) { return (Fail-ChainStep $step $upRes.Code "gh release upload installer failed: $($upRes.Text)") }
                }

                $null = Invoke-ChainLedger -RepoRoot $RepoRoot -Arguments @('confirm', '-Key', 'installer', '-Version', $Version, '-State', 'live', '-Ref', $tag, '-Url', $releaseUrl) -ToolOverrides $ToolOverrides
                $existingState.artifacts['installerPath'] = "dist/$setupName"
                $existingState.steps[$step] = @{ status = 'done'; at = (Get-Date).ToUniversalTime().ToString('o'); note = "$setupName attached" }
                Write-ReleaseChainState -Path $statePath -State $existingState
            }

            'store-submit' {
                $executed.Add($step)
                if (Test-StoreVerdictCommitted -VerdictsDir $verdictsDir -Version $Version) {
                    $existingState.steps[$step] = @{ status = 'done'; at = (Get-Date).ToUniversalTime().ToString('o'); note = 'already committed in dev/release-verdicts/' }
                    Write-ReleaseChainState -Path $statePath -State $existingState
                    continue
                }

                $subScript = if ($ToolOverrides.ContainsKey('StoreSubmitScript')) { $ToolOverrides['StoreSubmitScript'] } else { Join-Path $RepoRoot 'scripts/store/submit-submission.ps1' }
                $subArgs = @{ Tag = $tag; Commit = $true }
                $expRec = ($access.Expiries | Where-Object { $_.Name -eq 'MSSTORE_CREDENTIAL' } | Select-Object -First 1)
                if ($expRec -and $expRec.Expires -and $expRec.Expires -ne 'INVALID') {
                    $subArgs['CredentialExpiry'] = $expRec.Expires
                }
                if ($ToolOverrides.ContainsKey('VerdictsDir')) { $subArgs['VerdictsDir'] = $ToolOverrides['VerdictsDir'] }
                if ($ToolOverrides.ContainsKey('IdentityFile')) { $subArgs['IdentityFile'] = $ToolOverrides['IdentityFile'] }
                if ($ToolOverrides.ContainsKey('ListingDir')) { $subArgs['ListingDir'] = $ToolOverrides['ListingDir'] }

                $subRes = Invoke-ChainRepoScript -Target $subScript -Arguments $subArgs -WorkingDir $RepoRoot
                if ($subRes.Code -eq 0) {
                    $existingState.steps[$step] = @{ status = 'done'; at = (Get-Date).ToUniversalTime().ToString('o'); note = 'Store submission committed' }
                    Write-ReleaseChainState -Path $statePath -State $existingState
                } elseif ($subRes.Code -eq 2 -and $AllowManualStore) {
                    Write-Host "Store channel unavailable (exit 2); continuing under -AllowManualStore" -ForegroundColor Yellow
                    $existingState.steps[$step] = @{ status = 'manual'; at = (Get-Date).ToUniversalTime().ToString('o'); note = 'manual fallback under -AllowManualStore' }
                    Write-ReleaseChainState -Path $statePath -State $existingState
                } else {
                    return (Fail-ChainStep $step $subRes.Code "Store submission failed (exit $($subRes.Code)): $($subRes.Text)")
                }
            }

            'winget-submit' {
                $executed.Add($step)
                $zipName = "doc-html-translate-$Version-windows-x64.zip"
                $zipUrl = if ($existingState.artifacts.ContainsKey('zipUrl') -and $existingState.artifacts['zipUrl']) {
                    [string]$existingState.artifacts['zipUrl']
                } else {
                    "https://github.com/SerZhyAle/doc-html-translate/releases/download/$tag/$zipName"
                }
                $zipSha = if ($existingState.artifacts.ContainsKey('zipSha256') -and $existingState.artifacts['zipSha256']) {
                    [string]$existingState.artifacts['zipSha256']
                } else { '' }
                if (-not $zipSha) {
                    $zipLocal = Join-Path $workDir $zipName
                    if (-not (Test-ChainPath -Path $zipLocal -Type Leaf)) {
                        $dlZ = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('release', 'download', $tag, '-p', $zipName, '-D', $workDir, '--clobber') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                        if ($dlZ.Code -ne 0) { return (Fail-ChainStep $step $dlZ.Code "could not download $zipName for SHA256: $($dlZ.Text)") }
                    }
                    $zipSha = if (Get-Command Get-FileDoSha256 -ErrorAction SilentlyContinue) { Get-FileDoSha256 -Path $zipLocal -Upper } else { (Get-FileHash -LiteralPath $zipLocal -Algorithm SHA256).Hash.ToUpperInvariant() }
                }

                # Check open PRs first: reuse existing open PR for this version, never open a duplicate
                $openPrs = @()
                $prListRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('pr', 'list', '--repo', 'microsoft/winget-pkgs', '--state', 'open', '--search', 'SerZhyAle.DocHtmlTranslate in:title', '--json', 'number,title,url,labels,author', '--limit', '20') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                if ($prListRes.Code -eq 0 -and $prListRes.Text) {
                    try { $openPrs = @($prListRes.Text | ConvertFrom-Json | Where-Object { $_.title -match '^(?:(?:New version|Update):\s*)?SerZhyAle\.DocHtmlTranslate\b' }) } catch { }
                }

                $sameVerPr = @($openPrs | Where-Object { $_.author.login -eq 'SerZhyAle' -and $_.title -match [regex]::Escape($Version) } | Select-Object -First 1)
                $prNumber = ''
                $prUrl = ''
                $prevVersion = ''

                if ($sameVerPr) {
                    $prNumber = [string]$sameVerPr.number
                    $prUrl = [string]$sameVerPr.url
                    Write-Host "Reusing existing open winget-pkgs PR #$prNumber for $Version" -ForegroundColor Yellow
                } else {
                    $stagingManifestDir = Join-Path $workDir 'winget-manifest'
                    $stampRes = Update-WingetManifests -RepoRoot $RepoRoot -Version $Version -InstallerUrl $zipUrl -InstallerSha256 $zipSha -StagingDir $stagingManifestDir
                    $prevVersion = $stampRes.PreviousVersion
                    if (-not $prevVersion -or $prevVersion -eq $Version) {
                        $prevTagRes = Invoke-AccessTool -ToolKey 'Git' -DefaultExe 'git' -Arguments @('describe', '--tags', '--abbrev=0', '--match', 'v*', "$tag^") -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                        if ($prevTagRes.Code -eq 0 -and $prevTagRes.Text) { $prevVersion = $prevTagRes.Text.Trim().TrimStart('v') }
                    }

                    $valRes = Invoke-AccessTool -ToolKey 'Winget' -DefaultExe 'winget' -Arguments @('validate', '--manifest', $stagingManifestDir) -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                    if ($valRes.Code -ne 0) { return (Fail-ChainStep $step $valRes.Code "winget validate failed: $($valRes.Text)") }

                    $instWgRes = Invoke-AccessTool -ToolKey 'Winget' -DefaultExe 'winget' -Arguments @('install', '--manifest', $stagingManifestDir, '--accept-package-agreements', '--accept-source-agreements') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                    if ($instWgRes.Code -ne 0) { return (Fail-ChainStep $step $instWgRes.Code "local winget install test failed: $($instWgRes.Text)") }

                    $wgcArgs = if ($WingetUseUpdate) {
                        @('update', 'SerZhyAle.DocHtmlTranslate', '--version', $Version, '--urls', $zipUrl, '--out', (Join-Path $RepoRoot 'dev/winget-history'), '--submit')
                    } else {
                        @('submit', $stagingManifestDir)
                    }
                    $subWgRes = Invoke-AccessTool -ToolKey 'WingetCreate' -DefaultExe 'wingetcreate' -Arguments $wgcArgs -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                    if ($subWgRes.Code -ne 0 -and $subWgRes.Text -match '(?i)forked repository could not be synced') {
                        Write-Host 'wingetcreate could not sync the fork; opening the PR from a branch on the fork head instead' -ForegroundColor Yellow
                        $subWgRes = Submit-WingetForkBranchPr -RepoRoot $RepoRoot -Version $Version -ManifestDir $stagingManifestDir -ToolOverrides $ToolOverrides
                    }
                    if ($subWgRes.Code -ne 0) { return (Fail-ChainStep $step $subWgRes.Code "wingetcreate failed: $($subWgRes.Text)") }

                    $prMatch = [regex]::Match($subWgRes.Text, 'https://github\.com/microsoft/winget-pkgs/pull/(\d+)')
                    if ($prMatch.Success) {
                        $prUrl = $prMatch.Value
                        $prNumber = $prMatch.Groups[1].Value
                    } else {
                        $reList = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('pr', 'list', '--repo', 'microsoft/winget-pkgs', '--state', 'open', '--search', 'SerZhyAle.DocHtmlTranslate in:title', '--json', 'number,title,url,author', '--limit', '10') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                        if ($reList.Code -eq 0 -and $reList.Text) {
                            try {
                                $hit = @($reList.Text | ConvertFrom-Json | Where-Object { $_.author.login -eq 'SerZhyAle' -and $_.title -match [regex]::Escape($Version) } | Select-Object -First 1)
                                if ($hit) { $prNumber = [string]$hit.number; $prUrl = [string]$hit.url }
                            } catch { }
                        }
                    }
                    if (-not $prNumber) {
                        return (Fail-ChainStep $step 1 "wingetcreate succeeded but PR number could not be read from output")
                    }
                }

                # Close strictly older open PRs authored by SerZhyAle
                foreach ($oldPr in @($openPrs | Where-Object { $_.author.login -eq 'SerZhyAle' -and ([string]$_.number) -ne $prNumber })) {
                    $verMatch = [regex]::Match([string]$oldPr.title, '(\d{2}\.\d{4}\.\d{4})')
                    if ($verMatch.Success -and [string]::CompareOrdinal($verMatch.Groups[1].Value, $Version) -lt 0) {
                        $closeRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('pr', 'close', [string]$oldPr.number, '--repo', 'microsoft/winget-pkgs', '--comment', "Superseded by #$prNumber ($Version).") -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                        if ($closeRes.Code -ne 0) {
                            return (Fail-ChainStep $step $closeRes.Code "failed closing superseded PR #$($oldPr.number): $($closeRes.Text)")
                        }
                    }
                }

                # Populate PR body from live template and verify read-back
                $prBody = New-WingetPrBody -RepoRoot $RepoRoot -Version $Version -PreviousVersion $prevVersion -UpstreamUrl $releaseUrl -ToolOverrides $ToolOverrides
                $prBodyPath = Join-Path $workDir 'winget-pr-body.md'
                Write-ChainText -Path $prBodyPath -Content ($prBody -replace '\r\n', "`n")
                $editRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('pr', 'edit', $prNumber, '--repo', 'microsoft/winget-pkgs', '--body-file', $prBodyPath) -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                if ($editRes.Code -ne 0) { return (Fail-ChainStep $step $editRes.Code "gh pr edit #$prNumber failed: $($editRes.Text)") }

                $viewRes = Invoke-AccessTool -ToolKey 'Gh' -DefaultExe 'gh' -Arguments @('pr', 'view', $prNumber, '--repo', 'microsoft/winget-pkgs', '--json', 'body,url') -WorkingDir $RepoRoot -ToolOverrides $ToolOverrides
                if ($viewRes.Code -ne 0 -or $viewRes.Text -notmatch [regex]::Escape($Version)) {
                    return (Fail-ChainStep $step 1 "PR #$prNumber body read-back failed to confirm $Version")
                }

                if (-not $prUrl) { $prUrl = "https://github.com/microsoft/winget-pkgs/pull/$prNumber" }
                $null = Invoke-ChainLedger -RepoRoot $RepoRoot -Arguments @('publish', '-Key', 'winget', '-Version', $Version, '-State', 'submitted', '-Ref', "PR#$prNumber", '-Url', $prUrl) -ToolOverrides $ToolOverrides
                $existingState.artifacts['wingetPrNumber'] = $prNumber
                $existingState.artifacts['wingetPrUrl'] = $prUrl
                $existingState.steps[$step] = @{ status = 'done'; at = (Get-Date).ToUniversalTime().ToString('o'); note = "PR#$prNumber submitted" }
                Write-ReleaseChainState -Path $statePath -State $existingState
            }

            'release-record' {
                $executed.Add($step)
                $probeRes = Invoke-ChainLedger -RepoRoot $RepoRoot -Arguments @('probe') -ToolOverrides $ToolOverrides
                if ($probeRes.Code -ne 0) {
                    return (Fail-ChainStep $step $probeRes.Code "release-ledger probe failed: $($probeRes.Text)")
                }
                $existingState.steps[$step] = @{ status = 'done'; at = (Get-Date).ToUniversalTime().ToString('o'); note = 'release ledger probed' }
                $existingState.status = 'done'
                Write-ReleaseChainState -Path $statePath -State $existingState
            }
        }
    }

    if ($existingState.status -ne 'done') {
        $existingState.status = 'done'
        Write-ReleaseChainState -Path $statePath -State $existingState
    }

    Write-Host ""
    Write-Host "DESKTOP RELEASE CHAIN COMPLETE: $Version ($tag)" -ForegroundColor Green
    if ($existingState.artifacts.ContainsKey('wingetPrUrl')) {
        Write-Host "  winget PR : $($existingState.artifacts['wingetPrUrl'])" -ForegroundColor Gray
    }
    return [pscustomobject]@{
        ExitCode      = 0
        Ok            = $true
        Mode          = 'publish'
        Version       = $Version
        FailedStep    = ''
        Reason        = ''
        ExecutedSteps = $executed.ToArray()
        SkippedSteps  = $skippedSteps
        Access        = $access
        StatePath     = $statePath
    }
}
