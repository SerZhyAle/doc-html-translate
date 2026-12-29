# Shared input-hashing helpers for scripts/check.ps1 (partial reruns) and scripts/release.ps1
# (independent verification of combined gate evidence). Ticket D2HTML-0279.
#
# Every gate child declares the conservative set of repository paths and external state it reads.
# Any child not explicitly listed defaults to the whole working tree, so a new check can never be
# skipped by accident. dev/COMMIT_LOG.md is excluded from whole-tree hashes because build-local.ps1
# appends to it after committing (the same post-gate exception scripts/release.ps1 holds).

$script:GateInputToolCache = @{}

function ConvertTo-NormalizedGatePath([string]$Path) {
    return (($Path -replace '\\', '/') -replace '^\./', '')
}

function Test-GateInputPath([string]$Path, [string]$Type = 'Any') {
    if (Get-Command Test-FileDoPath -ErrorAction SilentlyContinue) { return Test-FileDoPath -Path $Path -PathType $Type }
    return Test-Path -LiteralPath $Path -PathType $Type # native-guard: fallback when the library is absent
}

function Get-Sha256Hex([string]$Text) {
    $sha = [System.Security.Cryptography.SHA256]::Create()
    try {
        $bytes = [System.Text.Encoding]::UTF8.GetBytes($Text)
        $hash = $sha.ComputeHash($bytes)
        return ([System.BitConverter]::ToString($hash)).Replace('-', '').ToLowerInvariant()
    } finally {
        $sha.Dispose()
    }
}

# Returns the git tree hash of the current working tree (tracked + untracked, honoring .gitignore),
# using a scratch copy of the index so the real index is never touched.
function Get-WorkingTreeHash {
    $prevEap = $ErrorActionPreference
    $ErrorActionPreference = 'SilentlyContinue'
    try {
        $indexPath = (& git rev-parse --git-path index 2>$null)
        if ($LASTEXITCODE -ne 0 -or -not $indexPath) { return $null }
        $scratch = Join-Path ([System.IO.Path]::GetTempPath()) ("check-index-" + [System.IO.Path]::GetRandomFileName())
        try {
            if (Test-GateInputPath $indexPath.Trim()) {
                if (Get-Command Copy-FileDoItem -ErrorAction SilentlyContinue) {
                    Copy-FileDoItem -Source $indexPath.Trim() -Destination $scratch -Replace -Permanent
                } else {
                    Copy-Item -LiteralPath $indexPath.Trim() -Destination $scratch
                }
            }
            $env:GIT_INDEX_FILE = $scratch
            & git add -A 2>$null | Out-Null
            if ($LASTEXITCODE -ne 0) { return $null }
            $tree = (& git write-tree 2>$null)
            if ($LASTEXITCODE -ne 0) { return $null }
            return $tree.Trim()
        } finally {
            Remove-Item Env:GIT_INDEX_FILE -ErrorAction SilentlyContinue
            if (Get-Command Remove-FileDoItem -ErrorAction SilentlyContinue) {
                Remove-FileDoItem -Path $scratch -Permanent -IgnoreErrors
            } else {
                Remove-Item -LiteralPath $scratch -ErrorAction SilentlyContinue
            }
        }
    } finally {
        $ErrorActionPreference = $prevEap
    }
}

# Returns sorted { Path; Blob } entries for every blob in a git tree object.
function Get-TreeFileEntries([string]$TreeHash) {
    if (-not $TreeHash) { return @() }
    $prevEap = $ErrorActionPreference
    $ErrorActionPreference = 'SilentlyContinue'
    try {
        $lines = @(& git -c core.quotepath=false ls-tree -r $TreeHash 2>$null)
        if ($LASTEXITCODE -ne 0) { return $null }
    } finally {
        $ErrorActionPreference = $prevEap
    }
    $entries = [System.Collections.Generic.List[object]]::new()
    foreach ($line in $lines) {
        if (-not $line) { continue }
        $tab = $line.IndexOf("`t")
        if ($tab -lt 0) { continue }
        $meta = $line.Substring(0, $tab).Split(' ', [System.StringSplitOptions]::RemoveEmptyEntries)
        if ($meta.Count -lt 3) { continue }
        $entries.Add([pscustomobject]@{
            Path = ($line.Substring($tab + 1)).Replace('\', '/')
            Blob = $meta[2]
        })
    }
    return @($entries | Sort-Object -Property Path)
}

function Get-CachedToolString([string]$Key, [scriptblock]$Probe) {
    if (-not $script:GateInputToolCache.ContainsKey($Key)) {
        $prevEap = $ErrorActionPreference
        $ErrorActionPreference = 'SilentlyContinue'
        try {
            $val = & $Probe
            $script:GateInputToolCache[$Key] = if ($null -eq $val) { '' } else { ([string]$val).Trim() }
        } catch {
            $script:GateInputToolCache[$Key] = ''
        } finally {
            $ErrorActionPreference = $prevEap
        }
    }
    return $script:GateInputToolCache[$Key]
}

# Fingerprint of the local gitignored test_doc/ sample folder and corpus env overrides.
function Get-TestDocFingerprint([string]$RepoRoot) {
    $docDir = if ($env:DOC_HTML_TEST_DOC) { $env:DOC_HTML_TEST_DOC } else { Join-Path $RepoRoot 'test_doc' }
    $sb = [System.Text.StringBuilder]::new()
    [void]$sb.AppendLine("comicPages=$($env:DOC_HTML_TEST_COMIC_PAGES)")
    [void]$sb.AppendLine("maxMB=$($env:DOC_HTML_TEST_MAX_MB)")
    if (-not (Test-GateInputPath $docDir 'Container')) {
        [void]$sb.AppendLine('test_doc=absent')
        return $sb.ToString()
    }
    $useFileDoList = (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) -and
        (Get-Command Test-FileDoCliOperation -ErrorAction SilentlyContinue) -and
        (Get-Command Test-FileDoCliOption -ErrorAction SilentlyContinue) -and
        (Test-FileDoCliOperation 'exists') -and
        (Test-FileDoCliOption 'wait' '--for')
    if ($useFileDoList) {
        # Sub-second LastWriteTimeUtc.Ticks parity requires FileDO 2612242211+ (FILEDO-1106);
        # re-sort with Sort-Object Name so culture-aware ordering matches native Get-ChildItem.
        $items = @(Get-FileDoFiles -Path $docDir -Depth 1 -Sort name | Sort-Object -Property Name)
        [void]$sb.AppendLine("test_doc_count=$($items.Count)")
        foreach ($f in $items) {
            [void]$sb.AppendLine("$($f.Name)|$($f.SizeBytes)|$($f.LastWriteTimeUtc.Ticks)")
        }
    } else {
        $items = @(Get-ChildItem -LiteralPath $docDir -File -ErrorAction SilentlyContinue | Sort-Object -Property Name)
        [void]$sb.AppendLine("test_doc_count=$($items.Count)")
        foreach ($f in $items) {
            [void]$sb.AppendLine("$($f.Name)|$($f.Length)|$($f.LastWriteTimeUtc.Ticks)")
        }
    }
    return $sb.ToString()
}

function Test-PathMatchesRule([string]$Path, [string]$Rule) {
    if ($Rule -eq '*') { return $Path -ne 'dev/COMMIT_LOG.md' }
    if ($Rule.EndsWith('/**')) {
        $prefix = $Rule.Substring(0, $Rule.Length - 2)
        return $Path.StartsWith($prefix, [System.StringComparison]::Ordinal)
    }
    if ($Rule.StartsWith('*.')) {
        $ext = $Rule.Substring(1)
        return $Path.EndsWith($ext, [System.StringComparison]::OrdinalIgnoreCase)
    }
    if ($Rule.Contains('*')) {
        $rx = '^' + ([regex]::Escape($Rule) -replace '\\\*', '[^/]*') + '$'
        return $Path -match $rx
    }
    return $Path -eq $Rule
}

function Test-PathInRules([string]$Path, [string[]]$Rules) {
    foreach ($r in $Rules) {
        if (Test-PathMatchesRule $Path $r) { return $true }
    }
    return $false
}

# parity-check inspects the live working-tree/staged diff (which clears on commit), and takes <1 s,
# so it always re-runs instead of being carried across a commit boundary.
function Test-GateChildReusable([string]$ScriptPath) {
    $norm = ConvertTo-NormalizedGatePath $ScriptPath
    return ($norm -ne 'scripts/parity-check.ps1')
}

# Input hash for the slow corpus pass (TestConvertTestDoc) inside scripts/test.ps1.
# TestConvertTestDoc imports only internal/{comic,config,pipeline} and reads test_doc/.
function Get-CorpusInputHash([object[]]$TreeEntries, [string]$RepoRoot) {
    if ($null -eq $TreeEntries) { return $null }
    $rules = @(
        'internal/**',
        'tests/testdoc_test.go',
        'go.mod',
        'go.sum',
        'scripts/test.ps1',
        'scripts/lib/gobuildtags.ps1',
        'scripts/lib/verdict.ps1'
    )
    $sb = [System.Text.StringBuilder]::new()
    [void]$sb.AppendLine('corpus-v1')
    $goVer = Get-CachedToolString 'go-env-goversion' { (& go env GOVERSION 2>$null) -join '' }
    [void]$sb.AppendLine("go=$goVer")
    [void]$sb.AppendLine("goflags=$($env:GOFLAGS)")
    [void]$sb.AppendLine((Get-TestDocFingerprint $RepoRoot))
    foreach ($e in $TreeEntries) {
        if (Test-PathInRules $e.Path $rules) {
            [void]$sb.AppendLine("$($e.Path)=$($e.Blob)")
        }
    }
    return Get-Sha256Hex $sb.ToString()
}

# Conservative per-child input hash over TreeEntries plus any non-tree state the child reads.
function Get-GateChildInputHash([string]$ScriptPath, [object[]]$TreeEntries, [string]$RepoRoot) {
    if ($null -eq $TreeEntries) { return $null }
    $norm = ConvertTo-NormalizedGatePath $ScriptPath

    $rulesMap = @{
        'scripts/test-extension.ps1'     = @(
            'extension/**', 'scripts/test-extension.ps1', 'scripts/lib/verdict.ps1', 'scripts/lib/filedo-cli.ps1'
        )
        'scripts/test.ps1'               = @('*')
        'scripts/lint.ps1'               = @(
            '*.go', 'go.mod', 'go.sum', 'configs/.golangci.yml',
            'scripts/lint.ps1', 'scripts/lib/verdict.ps1', 'scripts/lib/gobuildtags.ps1', 'scripts/lib/filedo-cli.ps1'
        )
        'scripts/typo.ps1'               = @('*')
        'scripts/parity-check.ps1'       = @(
            'configs/parity-map.json', 'docs/PARITY.md', 'scripts/parity-check.ps1', 'scripts/lib/verdict.ps1', 'scripts/lib/filedo-cli.ps1'
        )
        'scripts/doc-registry.ps1'       = @(
            '*.md', '*.html', '*.htm', 'dev/DOCUMENT_REGISTRY.jsonl', 'configs/doc-registry-exclusions.jsonl',
            '.sza-canon.json', 'site/robots.txt', 'site/sitemap.xml',
            'scripts/doc-registry.ps1', 'scripts/lib/docregistry.ps1', 'scripts/lib/verdict.ps1', 'scripts/lib/filedo-cli.ps1'
        )
        'scripts/site-addresses.ps1'     = @('*')
        'scripts/release-notes.ps1'      = @(
            'docs/release-notes.json', 'site/**', '.sza-canon.json',
            'scripts/release-notes.ps1', 'scripts/lib/verdict.ps1', 'scripts/lib/filedo-cli.ps1'
        )
        'scripts/capability-matrix.ps1'  = @(
            'docs/capabilities.json', 'README.md', 'docs/security-posture.json',
            'site/capability-matrix*.html', 'internal/jxl/**',
            'scripts/capability-matrix.ps1', 'scripts/lib/verdict.ps1', 'scripts/lib/filedo-cli.ps1'
        )
        'scripts/security-posture.ps1'   = @(
            'docs/security-posture.json', 'docs/SECURITY_POSTURE.md',
            'extension/manifest.json', 'extension/package-lock.json', 'extension/src/**', 'extension/store/**',
            'publishing/msix/AppxManifest.xml', 'publishing/msix/README.md',
            'go.mod', 'go.sum', 'cmd/**', 'internal/**', 'site/**', 'README*.md',
            'scripts/security-posture.ps1', 'scripts/lib/docregistry.ps1', 'scripts/lib/verdict.ps1', 'scripts/lib/filedo-cli.ps1'
        )
        'scripts/help-check.ps1'         = @(
            'cmd/doc-html-ui/**', 'site/help/**', 'tools/helpgen/**', 'tools/helpcheck/**',
            'internal/helpcheck/**', 'configs/help-baseline.txt', 'go.mod', 'go.sum',
            'scripts/help-check.ps1', 'scripts/lib/verdict.ps1'
        )
        'scripts/settings-inventory.ps1' = @(
            'cmd/doc-html-ui/ui.html', 'cmd/doc-html-ui/i18n.js', 'cmd/doc-html-ui/help/help-map.json',
            'docs/settings-inventory.json', 'tools/helpgen/copy/**', 'tools/settingsinv/**',
            'internal/settingsinv/**', 'README*.md', 'go.mod', 'go.sum',
            'scripts/settings-inventory.ps1', 'scripts/lib/verdict.ps1'
        )
        'scripts/cli-doc.ps1'            = @(
            'docs/cli-commands.json', 'docs/CLI.md', 'cmd/doc-html-translate/**', 'cmd/doc-html-ui/**',
            'tools/clidoc/**', 'internal/config/**', 'go.mod', 'go.sum',
            'scripts/cli-doc.ps1', 'scripts/lib/verdict.ps1'
        )
    }

    $rules = if ($rulesMap.ContainsKey($norm)) { $rulesMap[$norm] } else { @('*') }
    $sb = [System.Text.StringBuilder]::new()
    [void]$sb.AppendLine("child-v1:$norm")

    switch ($norm) {
        'scripts/test-extension.ps1' {
            $nodeVer = Get-CachedToolString 'node-version' { (& node --version 2>$null) -join '' }
            [void]$sb.AppendLine("node=$nodeVer")
        }
        'scripts/test.ps1' {
            $goVer = Get-CachedToolString 'go-env-goversion' { (& go env GOVERSION 2>$null) -join '' }
            [void]$sb.AppendLine("go=$goVer")
            [void]$sb.AppendLine("goflags=$($env:GOFLAGS)")
            [void]$sb.AppendLine((Get-TestDocFingerprint $RepoRoot))
            $contracts = if ($env:SZA_CONTRACTS_ROOT) { $env:SZA_CONTRACTS_ROOT } elseif ($env:SZA_CONTRACTS_CATALOG) { $env:SZA_CONTRACTS_CATALOG } else { '' }
            [void]$sb.AppendLine("contracts=$(if ($contracts -and (Test-GateInputPath $contracts 'Container')) { 'present' } else { 'absent' })")
        }
        'scripts/lint.ps1' {
            $goVer = Get-CachedToolString 'go-version' { (& go version 2>$null) -join '' }
            $lintVer = Get-CachedToolString 'golangci-lint-version' { (& golangci-lint version 2>$null) -join '' }
            [void]$sb.AppendLine("go=$goVer")
            [void]$sb.AppendLine("lint=$lintVer")
        }
        'scripts/release-notes.ps1' {
            $prevEap = $ErrorActionPreference
            $ErrorActionPreference = 'SilentlyContinue'
            try {
                $tags = @(& git tag --list 'v[0-9]*' 'ext-*' 2>$null | ForEach-Object { "$_".Trim() } | Where-Object { $_ } | Sort-Object)
            } finally {
                $ErrorActionPreference = $prevEap
            }
            [void]$sb.AppendLine("tags=$($tags -join ',')")
        }
        'scripts/help-check.ps1' {
            $prevEap = $ErrorActionPreference
            $ErrorActionPreference = 'SilentlyContinue'
            try {
                $headBase = (& git rev-parse --verify -q 'HEAD:configs/help-baseline.txt' 2>$null)
            } finally {
                $ErrorActionPreference = $prevEap
            }
            [void]$sb.AppendLine("headBaseline=$(if ($headBase) { $headBase.Trim() } else { 'none' })")
        }
    }

    foreach ($e in $TreeEntries) {
        if (Test-PathInRules $e.Path $rules) {
            [void]$sb.AppendLine("$($e.Path)=$($e.Blob)")
        }
    }
    return Get-Sha256Hex $sb.ToString()
}
