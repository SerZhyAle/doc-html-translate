<#
.SYNOPSIS
  Stub-driven self-test for scripts/check-release-access.ps1 and scripts/publish-release.ps1 (D2HTML-0280).

.DESCRIPTION
  Exercises all upfront access/key-expiry/sign-in blockers, dry-run safety default, full publish
  chain order, failure stop + resumable rerun idempotency, winget CRLF manifest stamping, Store
  manual fallback, and CLI entrypoint smoke checks in a scratch directory. Never calls real
  msstore, gh, wingetcreate, or git push.

  Exit codes: 0 every case passed; 1 a case failed. Last line: "test-publish-release: PASS|FAIL (run=N failed=M)".
  -Only <regex> runs just the cases whose name matches; a filter matching nothing is a FAIL.
#>
param([string]$Work, [string]$Only)

$ErrorActionPreference = 'Stop'
$RepoRoot = Split-Path -Parent $PSScriptRoot
. (Join-Path $PSScriptRoot 'lib/release-chain.ps1')

$ownsWork = -not $Work
if ($ownsWork) {
    $Work = Join-Path ([IO.Path]::GetTempPath()) ('publish-release-test-' + [guid]::NewGuid().ToString('N').Substring(0, 8))
}
[void][IO.Directory]::CreateDirectory($Work)

$script:Total = 0
$script:Failed = 0

function Assert-True([bool]$Condition, [string]$Message) {
    if (-not $Condition) { throw $Message }
}

function Run-Case {
    param([string]$Name, [scriptblock]$Body)
    if ($Only -and $Name -notmatch $Only) { return }
    $script:Total++
    try {
        & $Body
        Write-Host "  [PASS] $Name" -ForegroundColor Green
    } catch {
        $script:Failed++
        Write-Host "  [FAIL] $Name : $($_.Exception.Message)" -ForegroundColor Red
    }
}

$sharedListingDir = Join-Path $Work '_shared_listing'
[void][IO.Directory]::CreateDirectory($sharedListingDir)
$utf8NoBomGlobal = [System.Text.UTF8Encoding]::new($false)
foreach ($lang in @('en', 'ru', 'uk', 'de', 'it', 'es', 'fr', 'pt', 'ar', 'hi', 'bn', 'ur', 'zh')) {
    [IO.File]::WriteAllText((Join-Path $sharedListingDir "$lang.txt"), "@@ReleaseNotes`nNew release 26.1216.1800`n", $utf8NoBomGlobal) # native-guard: test oracle and sandbox fixture
}

function New-TestSandbox {
    param(
        [string]$Version = '26.1216.1800',
        [string]$EdgeExpiry = '2027-02-23',
        [switch]$WithBadGate,
        [switch]$NoReleaseNote,
        [switch]$WithRealWinget,
        [switch]$WithLocalDecks
    )
    $dir = Join-Path $Work ('case-' + [guid]::NewGuid().ToString('N').Substring(0, 8))
    foreach ($sub in @(
        'configs', 'docs', 'extension', 'temp/logs', 'temp/release-chain',
        'publishing/winget', 'publishing/msix',
        'dev/release-verdicts', 'dist'
    )) {
        [void][IO.Directory]::CreateDirectory((Join-Path $dir $sub))
    }

    $utf8NoBom = $utf8NoBomGlobal
    # native-guard: test oracle and sandbox fixture
    [IO.File]::WriteAllText((Join-Path $dir 'configs/check-placement.jsonl'),
        '{"check":"scripts/lint.ps1","class":"gate","runner":"scripts/check.ps1","decided":"2026-12-16","ticket":"t","basis":"judged","reason":"r","tier":"fast","seconds":1,"timed":"t"}' + "`n",
        $utf8NoBom)

    $evCode = if ($WithBadGate) { 1 } else { 0 }
    $evVerdict = if ($WithBadGate) { 'check: FAIL (1: lint)' } else { 'check: PASS' }
    $ev = @{
        code = $evCode; verdict = $evVerdict; time = '2026-12-16 18:00'
        tree = 'tree-head-1'; treeBefore = 'tree-head-1'; treeAfter = 'tree-head-1'
        plan = @('scripts/lint.ps1')
        children = @(@{ name = 'lint'; code = $evCode; verdict = 'lint: PASS'; notApplicable = $false })
    } | ConvertTo-Json -Depth 5
    [IO.File]::WriteAllText((Join-Path $dir 'temp/logs/gate-evidence.json'), $ev, $utf8NoBom) # native-guard: test oracle and sandbox fixture

    $rn = if ($NoReleaseNote) {
        @{ schema = 1; releases = @(@{ version = '26.1212.0218'; date = '2026-12-12'; notes = @{ en = @('Old') } }) }
    } else {
        @{ schema = 1; releases = @(@{ version = $Version; date = '2026-12-16'; notes = @{ en = @('One-command publish'); ru = @('Один шаг'); uk = @('Один крок') } }) }
    }
    [IO.File]::WriteAllText((Join-Path $dir 'docs/release-notes.json'), ($rn | ConvertTo-Json -Depth 6), $utf8NoBom) # native-guard: test oracle and sandbox fixture
    [IO.File]::WriteAllText((Join-Path $dir 'extension/PUBLISHING.md'), "Current ``EDGE_API_KEY`` rotation: created ``2026-12-13``, expires ``$EdgeExpiry`` (72 days).`n", $utf8NoBom) # native-guard: test oracle and sandbox fixture
    [IO.File]::WriteAllText((Join-Path $dir 'publishing/msix/identity.json'), '{"IdentityName":"SZA.Doc-HTML-Translate","StoreId":"9PMHSWQPR6V1"}' + "`n", $utf8NoBom) # native-guard: test oracle and sandbox fixture

    if ($WithLocalDecks) {
        $ld = Join-Path $dir 'publishing/store/listing'
        [void][IO.Directory]::CreateDirectory($ld)
        foreach ($lang in @('en', 'ru', 'uk', 'de', 'it', 'es', 'fr', 'pt', 'ar', 'hi', 'bn', 'ur', 'zh')) {
            [IO.File]::WriteAllText((Join-Path $ld "$lang.txt"), "@@ReleaseNotes`nNew release $Version`n", $utf8NoBom) # native-guard: test oracle and sandbox fixture
        }
    }

    if ($WithRealWinget) {
        foreach ($wf in (Get-ChildItem -LiteralPath (Join-Path $RepoRoot 'publishing/winget') -Filter '*.yaml' -File)) { # native-guard: test oracle and sandbox fixture
            Copy-Item -LiteralPath $wf.FullName -Destination (Join-Path $dir "publishing/winget/$($wf.Name)") -Force # native-guard: test oracle and sandbox fixture
        }
    } else {
        for ($i = 1; $i -le 15; $i++) {
            [IO.File]::WriteAllText((Join-Path $dir "publishing/winget/m$i.yaml"), "PackageVersion: `"26.1212.0218`"`r`n", $utf8NoBom) # native-guard: test oracle and sandbox fixture
        }
    }

    return $dir
}

function New-StubState {
    param([string]$SandboxDir, [string]$Version = '26.1216.1800')
    return @{
        Version = $Version
        SandboxDir = $SandboxDir
        Now = [datetime]'2026-12-16'
        Dirty = ''
        Branch = 'main'
        HeadSha = 'aaaa1111aaaa1111'
        HeadTree = 'tree-head-1'
        LocalTagExists = $false
        RemoteTagExists = $false
        ReleaseExists = $false
        InstallerAttached = $false
        GhAuthCode = 0
        ActionsEnabled = 'true'
        ContractGateCode = 0
        PreflightCode = 0
        PreflightJson = '{"checkedAt":"2026-12-16T18:00:00Z","mode":"ready","submission":"published","pricing":"Free"}'
        LiveSubmissionId = '111111111111'
        OpenPrs = @(@{ number = 499999; title = 'Update: SerZhyAle.DocHtmlTranslate to 26.1212.0218'; url = 'https://github.com/microsoft/winget-pkgs/pull/499999'; author = @{ login = 'SerZhyAle' }; labels = @() })
        WingetPrNumber = 505555
        FailStep = ''
        StoreExitCode = 0
        ForkSyncRefused = $false
        ForkAhead = '0'
        ForkBranchExists = $false
        ForkPosts = @{}
        Calls = [System.Collections.Generic.List[string]]::new()
        Counts = @{}
        PrBodyEdited = ''
        ClosedPrs = [System.Collections.Generic.List[string]]::new()
        LedgerEvents = [System.Collections.Generic.List[string]]::new()
    }
}

function Count-StubCall([hashtable]$S, [string]$Key) {
    if (-not $S.Counts.ContainsKey($Key)) { $S.Counts[$Key] = 0 }
    $S.Counts[$Key]++
}

function Get-StubCount([hashtable]$S, [string]$Key) {
    if ($S.Counts.ContainsKey($Key)) { return [int]$S.Counts[$Key] }
    return 0
}

function New-ToolOverrides([hashtable]$S) {
    $ver = $S.Version
    $tag = "v$ver"
    return @{
        IdentityFile = (Join-Path $S.SandboxDir 'publishing/msix/identity.json')
        ListingDir   = $sharedListingDir
        VerdictsDir  = (Join-Path $S.SandboxDir 'dev/release-verdicts')
        Git = {
            param([string[]]$ToolArgs)
            $cmd = $ToolArgs -join ' '
            $S.Calls.Add("git $cmd")
            if ($ToolArgs[0] -eq 'branch') { return @{ Code = 0; Text = $S.Branch } }
            if ($ToolArgs[0] -eq 'rev-parse' -and $ToolArgs[1] -eq 'HEAD') { return @{ Code = 0; Text = $S.HeadSha } }
            if ($ToolArgs[0] -eq 'rev-parse' -and $ToolArgs[1] -eq 'HEAD^{tree}') { return @{ Code = 0; Text = $S.HeadTree } }
            if ($ToolArgs[0] -eq 'status') { return @{ Code = 0; Text = $S.Dirty } }
            if ($ToolArgs[0] -eq 'rev-parse' -and $ToolArgs[1] -eq '--verify') {
                if ($S.LocalTagExists) { return @{ Code = 0; Text = $S.HeadSha } }
                return @{ Code = 1; Text = '' }
            }
            if ($ToolArgs[0] -eq 'ls-remote') {
                if ($S.RemoteTagExists) { return @{ Code = 0; Text = "$($S.HeadSha)`trefs/tags/$tag" } }
                return @{ Code = 0; Text = '' }
            }
            if ($ToolArgs[0] -eq 'rev-list') { return @{ Code = 0; Text = '0' } }
            if ($ToolArgs[0] -eq 'tag') { Count-StubCall $S 'git-tag'; $S.LocalTagExists = $true; return @{ Code = 0; Text = '' } }
            if ($ToolArgs[0] -eq 'push') { Count-StubCall $S 'git-push'; $S.RemoteTagExists = $true; return @{ Code = 0; Text = '' } }
            if ($ToolArgs[0] -eq 'describe') { return @{ Code = 0; Text = 'v26.1212.0218' } }
            return @{ Code = 0; Text = '' }
        }.GetNewClosure()
        Gh = {
            param([string[]]$ToolArgs, [string]$StdinText)
            $cmd = $ToolArgs -join ' '
            $S.Calls.Add("gh $cmd")
            if ($ToolArgs[0] -eq 'api' -and $ToolArgs[1] -match '/compare/') { return @{ Code = 0; Text = $S.ForkAhead } }
            if ($ToolArgs[0] -eq 'api' -and $ToolArgs[1] -match '/git/ref/heads/master$') { return @{ Code = 0; Text = 'basecommit' } }
            if ($ToolArgs[0] -eq 'api' -and $ToolArgs[1] -match '/git/commits/basecommit$') { return @{ Code = 0; Text = 'basetree' } }
            if ($ToolArgs[0] -eq 'api' -and $ToolArgs[1] -match '/git/trees$') { $S.ForkPosts['tree'] = $StdinText; return @{ Code = 0; Text = 'newtree' } }
            if ($ToolArgs[0] -eq 'api' -and $ToolArgs[1] -match '/git/commits$') { $S.ForkPosts['commit'] = $StdinText; return @{ Code = 0; Text = 'newcommit' } }
            if ($ToolArgs[0] -eq 'api' -and $ToolArgs[1] -match '/git/refs$') {
                Count-StubCall $S 'gh-ref-create'
                if ($S.ForkBranchExists) { return @{ Code = 1; Text = 'gh: Reference already exists (HTTP 422)' } }
                return @{ Code = 0; Text = '{}' }
            }
            if ($ToolArgs[0] -eq 'api' -and $ToolArgs[1] -match '/git/refs/heads/') { Count-StubCall $S 'gh-ref-update'; return @{ Code = 0; Text = '{}' } }
            if ($ToolArgs[0] -eq 'pr' -and $ToolArgs[1] -eq 'create') {
                Count-StubCall $S 'gh-pr-create'
                $url = "https://github.com/microsoft/winget-pkgs/pull/$($S.WingetPrNumber)"
                $S.OpenPrs += @{ number = $S.WingetPrNumber; title = "New version: SerZhyAle.DocHtmlTranslate version $ver"; url = $url; author = @{ login = 'SerZhyAle' }; labels = @() }
                return @{ Code = 0; Text = $url }
            }
            if ($ToolArgs[0] -eq 'auth') { return @{ Code = $S.GhAuthCode; Text = $(if ($S.GhAuthCode -eq 0) { 'Logged in' } else { 'not logged in' }) } }
            if ($ToolArgs[0] -eq 'api' -and $ToolArgs[1] -match 'actions/permissions') { return @{ Code = 0; Text = $S.ActionsEnabled } }
            if ($ToolArgs[0] -eq 'api' -and $ToolArgs[1] -match 'PULL_REQUEST_TEMPLATE') {
                $tpl = "###### Description of changes`n`n- [ ] Have you signed the [Contributor License Agreement](https://cla.opensource.microsoft.com/)?`n- [ ] Have you checked that there aren't other open [pull requests](https://github.com/microsoft/winget-pkgs/pulls) for the same update/change?`n- [ ] This PR only modifies one (1) manifest.`n- [ ] Have you validated your manifest locally with ``winget validate --manifest <path>``?`n- [ ] Have you tested your manifest locally with ``winget install --manifest <path>``?`n"
                return @{ Code = 0; Text = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($tpl)) }
            }
            if ($ToolArgs[0] -eq 'run' -and $ToolArgs[1] -eq 'list') { Count-StubCall $S 'gh-run-list'; return @{ Code = 0; Text = '[{"databaseId":98765,"status":"completed","conclusion":"success","headBranch":"' + $tag + '"}]' } }
            if ($ToolArgs[0] -eq 'run' -and $ToolArgs[1] -eq 'watch') { Count-StubCall $S 'gh-run-watch'; $S.ReleaseExists = $true; return @{ Code = 0; Text = 'ok' } }
            if ($ToolArgs[0] -eq 'release' -and $ToolArgs[1] -eq 'view') {
                if (-not $S.ReleaseExists) { return @{ Code = 1; Text = 'release not found' } }
                $assets = @(
                    @{ name = "doc-html-translate-$ver-windows-x64.exe" },
                    @{ name = "doc-html-translate-$ver-windows-x64.exe.sha256" },
                    @{ name = "doc-html-ui-$ver-windows-x64.exe" },
                    @{ name = "doc-html-ui-$ver-windows-x64.exe.sha256" },
                    @{ name = "doc-html-translate-$ver-windows-x64.zip" },
                    @{ name = "doc-html-translate-$ver-windows-x64.zip.sha256" },
                    @{ name = 'THIRD-PARTY-NOTICES.txt' },
                    @{ name = 'THIRD-PARTY-NOTICES.txt.sha256' }
                )
                if ($S.InstallerAttached) {
                    $assets += @{ name = "doc-html-translate-setup-$ver.exe" }
                    $assets += @{ name = "doc-html-translate-setup-$ver.exe.sha256" }
                }
                return @{ Code = 0; Text = (@{ tagName = $tag; assets = $assets } | ConvertTo-Json -Depth 4) }
            }
            if ($ToolArgs[0] -eq 'release' -and $ToolArgs[1] -eq 'download') {
                Count-StubCall $S 'gh-download'
                $dest = $ToolArgs[([array]::IndexOf($ToolArgs, '-D')) + 1]
                [void][IO.Directory]::CreateDirectory($dest)
                [IO.File]::WriteAllText((Join-Path $dest "doc-html-translate-$ver-windows-x64.exe"), 'cli-exe') # native-guard: test oracle and sandbox fixture
                [IO.File]::WriteAllText((Join-Path $dest "doc-html-ui-$ver-windows-x64.exe"), 'ui-exe') # native-guard: test oracle and sandbox fixture
                $zipPath = Join-Path $dest "doc-html-translate-$ver-windows-x64.zip"
                [IO.File]::WriteAllText($zipPath, 'zip-payload') # native-guard: test oracle and sandbox fixture
                $sha = (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToUpperInvariant()
                [IO.File]::WriteAllText((Join-Path $dest "doc-html-translate-$ver-windows-x64.zip.sha256"), "$sha  doc-html-translate-$ver-windows-x64.zip`n") # native-guard: test oracle and sandbox fixture
                return @{ Code = 0; Text = 'downloaded' }
            }
            if ($ToolArgs[0] -eq 'release' -and $ToolArgs[1] -eq 'upload') { Count-StubCall $S 'gh-upload'; $S.InstallerAttached = $true; return @{ Code = 0; Text = 'uploaded' } }
            if ($ToolArgs[0] -eq 'pr' -and $ToolArgs[1] -eq 'list') { return @{ Code = 0; Text = (ConvertTo-Json @($S.OpenPrs) -Depth 5) } }
            if ($ToolArgs[0] -eq 'pr' -and $ToolArgs[1] -eq 'close') { Count-StubCall $S 'gh-pr-close'; $S.ClosedPrs.Add($ToolArgs[2]); return @{ Code = 0; Text = 'closed' } }
            if ($ToolArgs[0] -eq 'pr' -and $ToolArgs[1] -eq 'edit') {
                Count-StubCall $S 'gh-pr-edit'
                $bfIdx = [array]::IndexOf($ToolArgs, '--body-file')
                if ($bfIdx -ge 0) { $S.PrBodyEdited = [IO.File]::ReadAllText($ToolArgs[$bfIdx + 1], [Text.Encoding]::UTF8) } # native-guard: test oracle and sandbox fixture
                return @{ Code = 0; Text = 'edited' }
            }
            if ($ToolArgs[0] -eq 'pr' -and $ToolArgs[1] -eq 'view') { return @{ Code = 0; Text = (@{ body = $S.PrBodyEdited; url = "https://github.com/microsoft/winget-pkgs/pull/$($S.WingetPrNumber)" } | ConvertTo-Json) } }
            return @{ Code = 0; Text = '' }
        }.GetNewClosure()
        Iscc = { return @{ Code = 0; Text = 'ISCC' } }
        Winget = {
            param([string[]]$ToolArgs)
            if ($ToolArgs[0] -eq 'settings') { return @{ Code = 0; Text = '{"adminSettings":{"LocalManifestFiles":true}}' } }
            if ($ToolArgs[0] -eq 'validate') { Count-StubCall $S 'winget-validate'; return @{ Code = 0; Text = 'Manifest validation succeeded.' } }
            if ($ToolArgs[0] -eq 'install') { Count-StubCall $S 'winget-install'; return @{ Code = 0; Text = 'Successfully installed' } }
            return @{ Code = 0; Text = '' }
        }.GetNewClosure()
        WingetCreate = {
            param([string[]]$ToolArgs)
            Count-StubCall $S 'wingetcreate'
            if ($S.FailStep -eq 'winget-submit') { return @{ Code = 1; Text = 'wingetcreate submit failed intentionally' } }
            if ($S.ForkSyncRefused) { return @{ Code = 1; Text = "Manifest validation succeeded: True`nSubmitting pull request for manifest...`nThe forked repository could not be synced with the upstream commits. Sync your fork manually and try again." } }
            $url = "https://github.com/microsoft/winget-pkgs/pull/$($S.WingetPrNumber)"
            $S.OpenPrs += @{ number = $S.WingetPrNumber; title = "SerZhyAle.DocHtmlTranslate version $ver"; url = $url; author = @{ login = 'SerZhyAle' }; labels = @() }
            return @{ Code = 0; Text = "Pull request created: $url" }
        }.GetNewClosure()
        Msstore = {
            param([string[]]$ToolArgs)
            if ($ToolArgs[0] -eq 'submission' -and $ToolArgs[1] -eq 'get') {
                return @{ Code = 0; Text = "{`"Id`":`"$($S.LiveSubmissionId)`",`"Status`":`"PendingCommit`"}" }
            }
            return @{ Code = 0; Text = '' }
        }.GetNewClosure()
        ContractGateScript = { return @{ Code = $S.ContractGateCode; Text = 'contract-gate: PASS' } }.GetNewClosure()
        PreflightScript = { return @{ Code = $S.PreflightCode; Text = $S.PreflightJson } }.GetNewClosure()
        VerifyExeScript = { Count-StubCall $S 'verify-exe'; return @{ Code = 0; Text = 'verify-exe-version: PASS' } }.GetNewClosure()
        BuildInstallerScript = {
            Count-StubCall $S 'build-installer'
            if ($S.FailStep -eq 'installer') { return @{ Code = 1; Text = 'ISCC failed intentionally' } }
            [IO.File]::WriteAllText((Join-Path $S.SandboxDir "dist/doc-html-translate-setup-$ver.exe"), 'setup-bytes') # native-guard: test oracle and sandbox fixture
            return @{ Code = 0; Text = 'Installer built' }
        }.GetNewClosure()
        StoreSubmitScript = {
            Count-StubCall $S 'store-submit'
            if ($S.FailStep -eq 'store-submit') {
                return @{ Code = $S.StoreExitCode; Text = 'upload failed https://foo.blob.core.windows.net/pkg?sig=SECRETVALUE Bearer abc123secret' }
            }
            $msixV = ConvertTo-MsixVersionStamp $ver
            $vf = Join-Path $S.SandboxDir "dev/release-verdicts/$msixV.store-submission.jsonl"
            [IO.File]::AppendAllText($vf, "{`"mode`":`"committed`",`"submissionId`":`"999888777666`"}`n") # native-guard: test oracle and sandbox fixture
            return @{ Code = 0; Text = 'store-submission: COMMITTED' }
        }.GetNewClosure()
        ReleaseLedgerScript = {
            param([string[]]$ToolArgs)
            Count-StubCall $S 'ledger'
            $S.LedgerEvents.Add(($ToolArgs -join ' '))
            return @{ Code = 0; Text = 'ledger ok' }
        }.GetNewClosure()
    }
}

$oldFileDoDisable = $env:FILEDO_CLI_DISABLE
$env:FILEDO_CLI_DISABLE = '1'
try {

Run-Case "1. Dry-run healthy access exits 0 and mutates nothing" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $ov = New-ToolOverrides $st
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -DryRun -Now $st.Now -ToolOverrides $ov
    Assert-True ($res.ExitCode -eq 0 -and $res.Mode -eq 'dry-run') "expected dry-run exit 0, got $($res.ExitCode)"
    Assert-True ((Get-StubCount $st 'git-tag') -eq 0 -and (Get-StubCount $st 'git-push') -eq 0) "dry-run must not tag or push"
    Assert-True (-not (Test-Path -LiteralPath $res.StatePath)) "dry-run must not write state file" # native-guard: test oracle and sandbox fixture
}

Run-Case "2. Bare invocation without -Publish defaults to dry-run" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $ov = New-ToolOverrides $st
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Now $st.Now -ToolOverrides $ov
    Assert-True ($res.ExitCode -eq 0 -and $res.Mode -eq 'dry-run') "expected bare call to default to dry-run"
    Assert-True ((Get-StubCount $st 'store-submit') -eq 0 -and (Get-StubCount $st 'wingetcreate') -eq 0) "bare call must not submit"
}

Run-Case "3. Expired EDGE_API_KEY warns on desktop, blocks with -IncludeExtensionKeys" {
    $sb = New-TestSandbox -EdgeExpiry '2026-12-01'
    $st = New-StubState $sb
    $ov = New-ToolOverrides $st
    $accDesk = Invoke-ReleaseAccessCheck -RepoRoot $sb -Version $st.Version -Now $st.Now -ToolOverrides $ov
    Assert-True ($accDesk.ExitCode -eq 3 -and $accDesk.Ok) "expected exit 3 WARN on desktop, got $($accDesk.ExitCode)"
    Assert-True (@($accDesk.Warnings | Where-Object { $_ -match 'EDGE_API_KEY' }).Count -eq 1) "expected EDGE_API_KEY warning"

    $accExt = Invoke-ReleaseAccessCheck -RepoRoot $sb -Version $st.Version -IncludeExtensionKeys -Now $st.Now -ToolOverrides $ov
    Assert-True ($accExt.ExitCode -eq 1 -and -not $accExt.Ok) "expected exit 1 BLOCK with -IncludeExtensionKeys"
    Assert-True (@($accExt.Blockers | Where-Object { $_ -match 'EDGE_API_KEY' }).Count -eq 1) "expected EDGE_API_KEY blocker"
}

Run-Case "4. Expired Store credential blocks before step 1; -AllowManualStore turns to warning" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $ov = New-ToolOverrides $st
    $resBlock = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -StoreCredentialExpiry '2026-12-10' -Now $st.Now -ToolOverrides $ov
    Assert-True ($resBlock.ExitCode -eq 2 -and $resBlock.FailedStep -eq 'access-check') "expected access-check exit 2, got $($resBlock.ExitCode) / $($resBlock.FailedStep)"
    Assert-True ((Get-StubCount $st 'git-tag') -eq 0) "must stop before tag-push"

    $resAllow = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -DryRun -StoreCredentialExpiry '2026-12-10' -AllowManualStore -Now $st.Now -ToolOverrides $ov
    Assert-True ($resAllow.ExitCode -eq 0 -and $resAllow.Access.HasWarnings) "expected dry-run pass with warning under -AllowManualStore"
}

Run-Case "5. Unauthenticated gh auth status blocks before step 1" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $st.GhAuthCode = 1
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides (New-ToolOverrides $st)
    Assert-True ($res.ExitCode -eq 1 -and $res.FailedStep -eq 'access-check' -and $res.Reason -match 'gh-auth') "expected gh-auth block"
    Assert-True ((Get-StubCount $st 'git-tag') -eq 0) "must not tag when gh auth fails"
}

Run-Case "6. Disabled GitHub Actions blocks before step 1" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $st.ActionsEnabled = 'false'
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides (New-ToolOverrides $st)
    Assert-True ($res.ExitCode -eq 1 -and $res.FailedStep -eq 'access-check' -and $res.Reason -match 'gh-actions') "expected gh-actions block"
    Assert-True ((Get-StubCount $st 'git-tag') -eq 0) "must not tag when Actions disabled"
}

Run-Case "7. Bad gate evidence or failed contract gate blocks before step 1" {
    $sb = New-TestSandbox -WithBadGate
    $st = New-StubState $sb
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides (New-ToolOverrides $st)
    Assert-True ($res.ExitCode -eq 1 -and $res.FailedStep -eq 'access-check' -and $res.Reason -match 'gate-evidence') "expected gate-evidence block"

    $sb2 = New-TestSandbox
    $st2 = New-StubState $sb2
    $st2.ContractGateCode = 1
    $res2 = Invoke-ReleasePublishChain -RepoRoot $sb2 -Version $st2.Version -Publish -Now $st2.Now -ToolOverrides (New-ToolOverrides $st2)
    Assert-True ($res2.ExitCode -eq 1 -and $res2.FailedStep -eq 'access-check' -and $res2.Reason -match 'contract-gate') "expected contract-gate block"
}

Run-Case "8. Foreign pending Store submission blocks before step 1" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $st.PreflightCode = 1
    $st.PreflightJson = '{"checkedAt":"2026-12-16T18:00:00Z","mode":"refused","refusal":"pending-submission"}'
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides (New-ToolOverrides $st)
    Assert-True ($res.ExitCode -eq 1 -and $res.FailedStep -eq 'access-check' -and $res.Reason -match 'store-preflight') "expected store-preflight block"
    Assert-True ((Get-StubCount $st 'git-tag') -eq 0) "must not tag on foreign pending submission"
}

Run-Case "9. Full -Publish happy path executes all 8 steps, stamps CRLF winget manifests, updates PR body, closes old PR" {
    $sb = New-TestSandbox -WithRealWinget
    $st = New-StubState $sb
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides (New-ToolOverrides $st)
    Assert-True ($res.ExitCode -eq 0 -and $res.Ok) "expected full publish exit 0, got $($res.ExitCode): $($res.Reason)"
    Assert-True (($res.ExecutedSteps -join ',') -eq 'tag-push,github-wait,verify-assets,installer,store-submit,winget-submit,release-record') "unexpected step sequence: $($res.ExecutedSteps -join ',')"

    $yamlFiles = @(Get-ChildItem -LiteralPath (Join-Path $sb 'publishing/winget') -Filter '*.yaml' -File) # native-guard: test oracle and sandbox fixture
    Assert-True ($yamlFiles.Count -eq 15) "expected 15 winget yaml files"
    foreach ($yf in $yamlFiles) {
        $bytes = [IO.File]::ReadAllBytes($yf.FullName) # native-guard: test oracle and sandbox fixture
        Assert-True (-not ($bytes.Length -ge 3 -and $bytes[0] -eq 0xEF -and $bytes[1] -eq 0xBB -and $bytes[2] -eq 0xBF)) "$($yf.Name) must have no UTF-8 BOM"
        $txt = [Text.Encoding]::UTF8.GetString($bytes)
        Assert-True ($txt -match 'PackageVersion:\s*"26\.1216\.1800"') "$($yf.Name) missing updated PackageVersion"
        Assert-True ($txt -notmatch '(?<!\r)\n') "$($yf.Name) contains bare LF (must be CRLF)"
    }
    Assert-True ($st.ClosedPrs -contains '499999') "expected superseded PR #499999 closed"
    Assert-True ($st.PrBodyEdited -match '26\.1216\.1800' -and $st.PrBodyEdited -match '\[x\]') "expected populated PR body"
    Assert-True ($st.LedgerEvents.Count -ge 4) "expected ledger events for github, installer, winget, probe"
    $saved = Read-ReleaseChainState $res.StatePath
    Assert-True ($saved.status -eq 'done') "expected saved state status done"
}

Run-Case "10. Failure at installer stops chain immediately before store-submit and winget-submit" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $st.FailStep = 'installer'
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides (New-ToolOverrides $st)
    Assert-True ($res.ExitCode -eq 1 -and $res.FailedStep -eq 'installer') "expected failure at installer"
    Assert-True ((Get-StubCount $st 'store-submit') -eq 0 -and (Get-StubCount $st 'wingetcreate') -eq 0) "downstream steps must not run"
}

Run-Case "11. Rerun after installer failure skips tag-push, github-wait, verify-assets and completes" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $st.FailStep = 'installer'
    $ov = New-ToolOverrides $st
    $r1 = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides $ov
    Assert-True ($r1.FailedStep -eq 'installer') "first run should fail at installer"

    $st.FailStep = ''
    $st.Counts.Clear()
    $r2 = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides $ov
    Assert-True ($r2.ExitCode -eq 0 -and $r2.Ok) "rerun failed: $($r2.Reason)"
    Assert-True ((Get-StubCount $st 'git-tag') -eq 0 -and (Get-StubCount $st 'git-push') -eq 0 -and (Get-StubCount $st 'gh-run-watch') -eq 0 -and (Get-StubCount $st 'verify-exe') -eq 0) "already completed steps must not re-run"
    Assert-True (($r2.ExecutedSteps -join ',') -eq 'installer,store-submit,winget-submit,release-record') "unexpected resumed steps: $($r2.ExecutedSteps -join ',')"
}

Run-Case "12. Failure at store-submit sanitizes SAS/Bearer output and rerun resumes at store-submit" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $st.FailStep = 'store-submit'
    $st.StoreExitCode = 1
    $ov = New-ToolOverrides $st
    $r1 = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides $ov
    Assert-True ($r1.ExitCode -eq 1 -and $r1.FailedStep -eq 'store-submit') "expected failure at store-submit"
    Assert-True ($r1.Reason -notmatch 'SECRETVALUE' -and $r1.Reason -notmatch 'abc123secret') "secrets/SAS must be redacted from failure reason"
    Assert-True ($r1.Reason -match '<redacted-upload-url>' -and $r1.Reason -match 'Bearer <redacted>') "expected redaction markers"

    $st.FailStep = ''
    $st.Counts.Clear()
    $r2 = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides $ov
    Assert-True ($r2.ExitCode -eq 0) "store-submit resume failed: $($r2.Reason)"
    Assert-True ((Get-StubCount $st 'build-installer') -eq 0) "installer must not rebuild on store resume"
    Assert-True (($r2.ExecutedSteps -join ',') -eq 'store-submit,winget-submit,release-record') "unexpected resumed steps: $($r2.ExecutedSteps -join ',')"
}

Run-Case "13. Failure at winget-submit permits modified winget YAMLs on rerun and reuses existing open PR" {
    $sb = New-TestSandbox -WithRealWinget
    $st = New-StubState $sb
    $st.FailStep = 'winget-submit'
    $ov = New-ToolOverrides $st
    $r1 = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides $ov
    Assert-True ($r1.ExitCode -eq 1 -and $r1.FailedStep -eq 'winget-submit') "expected failure at winget-submit"

    # Simulate dirty publishing/winget YAML and an open PR already created for this version
    $st.Dirty = ' M publishing/winget/SerZhyAle.DocHtmlTranslate.yaml'
    $st.OpenPrs += @{ number = 505555; title = "New version: SerZhyAle.DocHtmlTranslate version $($st.Version)"; url = 'https://github.com/microsoft/winget-pkgs/pull/505555'; author = @{ login = 'SerZhyAle' }; labels = @() }
    $st.FailStep = ''
    $st.Counts.Clear()
    $r2 = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides $ov
    Assert-True ($r2.ExitCode -eq 0) "winget resume failed: $($r2.Reason)"
    Assert-True ((Get-StubCount $st 'wingetcreate') -eq 0) "must reuse existing open PR instead of calling wingetcreate again"
    Assert-True ((Get-StubCount $st 'store-submit') -eq 0) "must not re-run store-submit"
}

Run-Case "14. Manual Store exit 2 stops by default and continues with -AllowManualStore" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $st.FailStep = 'store-submit'
    $st.StoreExitCode = 2
    $ov = New-ToolOverrides $st
    $rStop = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides $ov
    Assert-True ($rStop.ExitCode -eq 2 -and $rStop.FailedStep -eq 'store-submit') "expected exit 2 stop at store-submit"

    $rCont = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -AllowManualStore -Now $st.Now -ToolOverrides $ov
    Assert-True ($rCont.ExitCode -eq 0) "expected continuation under -AllowManualStore, got $($rCont.ExitCode): $($rCont.Reason)"
    $saved = Read-ReleaseChainState $rCont.StatePath
    Assert-True ($saved.steps['store-submit'].status -eq 'manual') "expected store-submit marked manual"
}

Run-Case "15. Already committed Store verdict skips submit-submission.ps1 even on fresh state" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $msixV = ConvertTo-MsixVersionStamp $st.Version
    [IO.File]::WriteAllText((Join-Path $sb "dev/release-verdicts/$msixV.store-submission.jsonl"), "{`"mode`":`"committed`",`"submissionId`":`"999888777666`"}`n") # native-guard: test oracle and sandbox fixture
    $ov = New-ToolOverrides $st
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides $ov
    Assert-True ($res.ExitCode -eq 0) "expected exit 0, got $($res.ExitCode): $($res.Reason)"
    Assert-True ((Get-StubCount $st 'store-submit') -eq 0) "store-submit script must be skipped when verdict already committed"
}

Run-Case "16. CLI entrypoint smoke test (check-release-access.ps1 and publish-release.ps1 -DryRun)" {
    $cliDir = New-TestSandbox -WithLocalDecks
    $cliScripts = Join-Path $cliDir 'scripts'
    $cliLib = Join-Path $cliScripts 'lib'
    [void][IO.Directory]::CreateDirectory($cliLib)
    foreach ($f in @('check-release-access.ps1', 'publish-release.ps1')) {
        Copy-Item -LiteralPath (Join-Path $RepoRoot "scripts/$f") -Destination (Join-Path $cliScripts $f) -Force # native-guard: test oracle and sandbox fixture
    }
    foreach ($f in @('verdict.ps1', 'gate-inputs.ps1', 'release-access.ps1', 'release-chain.ps1')) {
        Copy-Item -LiteralPath (Join-Path $RepoRoot "scripts/lib/$f") -Destination (Join-Path $cliLib $f) -Force # native-guard: test oracle and sandbox fixture
    }
    [IO.File]::WriteAllText((Join-Path $cliScripts 'contract-gate.ps1'), "Write-Host 'contract-gate: PASS'`nexit 0`n") # native-guard: test oracle and sandbox fixture

    $oldPlugin = $env:CLAUDE_PLUGIN_ROOT
    try {
        $env:CLAUDE_PLUGIN_ROOT = $cliDir
        function global:git {
            param([Parameter(ValueFromRemainingArguments=$true)][string[]]$a)
            if ($a[0] -eq 'branch') { $global:LASTEXITCODE = 0; return 'main' }
            if ($a[0] -eq 'status') { $global:LASTEXITCODE = 0; return '' }
            if ($a[0] -eq 'ls-remote') { $global:LASTEXITCODE = 0; return '' }
            if ($a[0] -eq 'rev-parse' -and $a[1] -eq '--verify') { $global:LASTEXITCODE = 1; return '' }
            if ($a[0] -eq 'rev-parse' -and $a[1] -eq 'HEAD') { $global:LASTEXITCODE = 0; return 'aaaa1111aaaa1111' }
            if ($a[0] -eq 'rev-parse') { $global:LASTEXITCODE = 0; return 'tree-head-1' }
            $global:LASTEXITCODE = 0
        }
        function global:gh {
            param([Parameter(ValueFromRemainingArguments=$true)][string[]]$a)
            if ($a[0] -eq 'auth') { $global:LASTEXITCODE = 0; return 'Logged in' }
            if ($a[0] -eq 'api') { $global:LASTEXITCODE = 0; return 'true' }
            $global:LASTEXITCODE = 0
        }

        $accCmd = Join-Path $cliScripts 'check-release-access.ps1'
        $pubCmd = Join-Path $cliScripts 'publish-release.ps1'
        $accOut = @(& $accCmd -Version '26.1216.1800' -Channels 'github' *>&1 | ForEach-Object { "$_" })
        $c1 = $LASTEXITCODE
        $accText = $accOut -join "`n"
        $accLast = [string](@($accOut | Where-Object { $_.Trim() }) | Select-Object -Last 1)
        Assert-True ($c1 -eq 0 -and $accLast.Trim() -match '^check-release-access: PASS') "check-release-access CLI failed: exit=$c1 last='$accLast'`n$accText"

        $pubOut = @(& $pubCmd -Version '26.1216.1800' -Channels 'github' -DryRun *>&1 | ForEach-Object { "$_" })
        $c2 = $LASTEXITCODE
        $pubText = $pubOut -join "`n"
        Assert-True ($c2 -eq 0 -and $pubText -match 'Dry-run complete') "publish-release CLI dry-run failed: exit=$c2`n$pubText"
    } finally {
        Remove-Item Function:\global:git -ErrorAction SilentlyContinue
        Remove-Item Function:\global:gh -ErrorAction SilentlyContinue
        $env:CLAUDE_PLUGIN_ROOT = $oldPlugin
    }
}

Run-Case "17. Real .ps1 Store-Preflight stub receives named args via pwsh -File and surfaces non-JSON refusal" {
    $sb = New-TestSandbox
    $st = New-StubState $sb
    $expectedId = Join-Path $sb 'publishing/msix/identity.json'
    $pfPs1 = Join-Path $sb 'stub-store-preflight.ps1'
    @'
[CmdletBinding()]
param(
    [string]$StoreId,
    [Parameter(Mandatory)][string]$ProductName,
    [string]$PackageVersion,
    [string]$Package,
    [string]$IdentityFile,
    [string[]]$ChannelSubmissionIds = @(),
    [string]$CredentialExpiry,
    [string]$ListingPath,
    [switch]$Json
)
if ($StoreId) { Write-Output "BAD_STORE_ID=$StoreId"; exit 1 }
if ($ProductName -cne 'Doc-HTML-Translate') { Write-Output "BAD_PRODUCT=$ProductName"; exit 1 }
if ($PackageVersion -cne '26.1216.1800.0') { Write-Output "BAD_VERSION=$PackageVersion"; exit 1 }
if ($IdentityFile -cne $env:TEST_EXPECT_IDFILE) { Write-Output "BAD_IDFILE=$IdentityFile"; exit 1 }
if (-not $Json.IsPresent) { Write-Output "MISSING_JSON_SWITCH"; exit 1 }
if ($CredentialExpiry -cne '2027-01-15') { Write-Output "BAD_EXPIRY=$CredentialExpiry"; exit 1 }
if ($env:TEST_PF_FAIL_NONJSON -eq '1') {
    Write-Output 'Store preflight raw diagnostic Bearer secretTok123'
    exit 1
}
Write-Output '{"checkedAt":"2026-12-16T18:00:00Z","mode":"ready","submission":"published","pricing":"Free"}'
exit 0
'@ | Set-Content -LiteralPath $pfPs1 -Encoding utf8 # native-guard: test oracle and sandbox fixture

    $oldExpect = $env:TEST_EXPECT_IDFILE
    $oldFail = $env:TEST_PF_FAIL_NONJSON
    try {
        $env:TEST_EXPECT_IDFILE = $expectedId
        $env:TEST_PF_FAIL_NONJSON = '0'
        $ov = New-ToolOverrides $st
        $ov['PreflightScript'] = $pfPs1
        $accOk = Invoke-ReleaseAccessCheck -RepoRoot $sb -Version $st.Version -Channels 'msstore' -StoreCredentialExpiry '2027-01-15' -Now $st.Now -ToolOverrides $ov
        $pfChk = $accOk.Checks | Where-Object { $_.Name -eq 'store-preflight' } | Select-Object -First 1
        Assert-True ($accOk.ExitCode -eq 0 -and $pfChk -and $pfChk.Status -eq 'PASS') "expected PASS with real .ps1 stub, got exit=$($accOk.ExitCode) msg='$($pfChk.Message)'"

        $env:TEST_PF_FAIL_NONJSON = '1'
        $accFail = Invoke-ReleaseAccessCheck -RepoRoot $sb -Version $st.Version -Channels 'msstore' -StoreCredentialExpiry '2027-01-15' -Now $st.Now -ToolOverrides $ov
        $pfFailChk = $accFail.Checks | Where-Object { $_.Name -eq 'store-preflight' } | Select-Object -First 1
        Assert-True ($accFail.ExitCode -eq 1 -and $pfFailChk.Status -eq 'BLOCK') "expected BLOCK on non-JSON exit 1"
        Assert-True ($pfFailChk.Message -match 'Store preflight raw diagnostic' -and $pfFailChk.Message -match 'Bearer <redacted>' -and $pfFailChk.Message -notmatch 'secretTok123') "expected sanitized diagnostic in blocker, got '$($pfFailChk.Message)'"
    } finally {
        if ($null -eq $oldExpect) { Remove-Item Env:TEST_EXPECT_IDFILE -ErrorAction SilentlyContinue } else { $env:TEST_EXPECT_IDFILE = $oldExpect }
        if ($null -eq $oldFail) { Remove-Item Env:TEST_PF_FAIL_NONJSON -ErrorAction SilentlyContinue } else { $env:TEST_PF_FAIL_NONJSON = $oldFail }
    }
}

Run-Case "18. winget: refused fork sync opens the PR from a fork-head branch with all 15 manifests" {
    $sb = New-TestSandbox -WithRealWinget
    $st = New-StubState $sb
    $st.ForkSyncRefused = $true
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides (New-ToolOverrides $st)
    Assert-True ($res.ExitCode -eq 0 -and $res.Ok) "expected fallback to finish the chain, got $($res.ExitCode): $($res.Reason)"
    $tree = $st.ForkPosts['tree'] | ConvertFrom-Json
    $entries = @($tree.tree)
    Assert-True ($tree.base_tree -eq 'basetree' -and $entries.Count -eq 15) "expected 15 entries on the fork head tree, got $($entries.Count)"
    Assert-True (@($entries | Where-Object { $_.path -notmatch '^manifests/s/SerZhyAle/DocHtmlTranslate/26\.1216\.1800/[^/]+\.yaml$' }).Count -eq 0) "unexpected path in the tree"
    Assert-True (@($entries | Where-Object { $_.content -match '(?<!\r)\n' -or $_.content -notmatch '26\.1216\.1800' }).Count -eq 0) "manifest content must be the stamped CRLF text"
    $commit = $st.ForkPosts['commit'] | ConvertFrom-Json
    Assert-True ($commit.tree -eq 'newtree' -and $st.ForkPosts['commit'] -match '"parents":\["basecommit"\]') "commit must sit on the fork head, got: $($st.ForkPosts['commit'])"
    Assert-True ((Get-StubCount $st 'gh-ref-create') -eq 1 -and (Get-StubCount $st 'gh-pr-create') -eq 1) "expected one branch and one PR"
    Assert-True ($st.PrBodyEdited -match '26\.1216\.1800' -and $st.ClosedPrs -contains '499999') "fallback must continue into body and superseded PR handling"
    Assert-True ((Read-ReleaseChainState $res.StatePath).artifacts['wingetPrNumber'] -eq '505555') "expected PR number in state"
}

Run-Case "19. winget: fork-head fallback reuses a leftover branch and refuses a diverged fork" {
    $sb = New-TestSandbox -WithRealWinget
    $st = New-StubState $sb
    $st.ForkSyncRefused = $true
    $st.ForkBranchExists = $true
    $res = Invoke-ReleasePublishChain -RepoRoot $sb -Version $st.Version -Publish -Now $st.Now -ToolOverrides (New-ToolOverrides $st)
    Assert-True ($res.ExitCode -eq 0) "expected leftover branch to be moved, got: $($res.Reason)"
    Assert-True ((Get-StubCount $st 'gh-ref-update') -eq 1 -and (Get-StubCount $st 'gh-pr-create') -eq 1) "expected branch update and one PR"

    $sb2 = New-TestSandbox -WithRealWinget
    $st2 = New-StubState $sb2
    $st2.ForkSyncRefused = $true
    $st2.ForkAhead = '2'
    $res2 = Invoke-ReleasePublishChain -RepoRoot $sb2 -Version $st2.Version -Publish -Now $st2.Now -ToolOverrides (New-ToolOverrides $st2)
    Assert-True ($res2.ExitCode -eq 1 -and $res2.FailedStep -eq 'winget-submit' -and $res2.Reason -match 'fork-branch route') "expected refusal on a diverged fork, got: $($res2.Reason)"
    Assert-True ((Get-StubCount $st2 'gh-pr-create') -eq 0 -and $st2.ForkPosts.Count -eq 0) "diverged fork must write nothing"
}

if ($ownsWork -and (Test-Path -LiteralPath $Work)) { # native-guard: test oracle and sandbox fixture
    Remove-Item -LiteralPath $Work -Recurse -Force -ErrorAction SilentlyContinue # native-guard: test oracle and sandbox fixture
}
} finally {
    if ($null -eq $oldFileDoDisable) { Remove-Item Env:FILEDO_CLI_DISABLE -ErrorAction SilentlyContinue }
    else { $env:FILEDO_CLI_DISABLE = $oldFileDoDisable }
}

Write-Host ""
if ($script:Total -eq 0) {
    Write-Host "test-publish-release: FAIL (run=0, no case matches -Only '$Only')" -ForegroundColor Red
    exit 1
}
if ($script:Failed -gt 0) {
    Write-Host "test-publish-release: FAIL (run=$($script:Total) failed=$($script:Failed))" -ForegroundColor Red
    exit 1
}
Write-Host "test-publish-release: PASS (run=$($script:Total) failed=0)" -ForegroundColor Green
exit 0
