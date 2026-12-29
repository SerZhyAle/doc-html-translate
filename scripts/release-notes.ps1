<#
.SYNOPSIS
  The release-notes check (SITE-STRUCTURE rules 2 and 14): docs/release-notes.json against the release
  tags, and release-notes.html against docs/release-notes.json. Ends in one CHECK-VERDICT line.

.DESCRIPTION
  The notes page is assembled at the release from one source, never edited per ticket. The source is
  docs/release-notes.json: one record per app release tag, newest first, each with the same list of
  bullets in en, ru and uk. The marked block of release-notes.html is rendered from it.

  The source
    - parses, declares schema 1, and holds at least one record;
    - every record has a version of the shape YY.MMDD.HHmm, a date that agrees with the version's
      year, month and day, and bullets in en, ru and uk - the same number in each, none empty, none
      with a long dash, an ellipsis or a three-dot run (the house text style);
    - versions are strictly descending, so a record can be neither duplicated nor misplaced.

  The source against the tags (rule 14: the notes are drawn from the releases, none left out)
    - every `v<version>` tag of the app (the extension's ext-* tags are not releases of the app) has a
      record, and every record has its tag - except the newest record, which may be the release in
      preparation and not yet tagged (the release flow writes the notes before it pushes the tag).

  The page against the source
    - release-notes.html carries exactly one marked block and it equals the render, byte for byte, so a
      hand-edited block, or a record added without rendering, fails here.
    - a site page that carries the marked 'whatsnew' block (the landing) holds the newest record's items, the same way.

  The release facts of the site pages (DOCUMENTATION_CONCEPT section 4: build-time facts)
    - on every page of .sza-canon.json site.pages, the version beside the download link
      (<span id="releaseTag">), the app's JSON-LD "softwareVersion" and the asset names
      (<code data-rf="setup|cli|gui|zip">) equal the newest record, so a release that renders its notes
      renders them too, and a version typed by hand fails here;
    - the version beside the extension's store buttons (<span data-rf="extension">) equals the latest
      tagged extension release (both ext-cws-v<version> and ext-edge-v<version> exist in git);
      extension.version has the stores' integer shape YY.MDD.Hmm and is written by
      `node extension/build.mjs record-version` before those tags are pushed. When a newer
      extension.version is not yet tagged on both stores and a prior tagged release exists, it is
      read as the extension release in preparation (not rendered to pages; keeping the prior tagged
      version) until both store tags exist and `scripts/release-notes.ps1 -Render` updates the site.

  Exit codes follow CHECK-VERDICT (scripts/lib/verdict.ps1): 0 PASS, 1 FAIL, 2 COULD NOT VERIFY
  (no git checkout, no source, no page, a clone with no release tags at all).

.PARAMETER Render
  Rewrite the marked block of release-notes.html and the release facts of the site pages from
  docs/release-notes.json first, then run the check.

.PARAMETER AllowTaggedHead
  CI push tolerance for the release commit itself before the post-tag render commit lands: when the
  newest app record's tag `v<version>` (or the newest dual-tagged extension version's
  `ext-cws-v<version>` / `ext-edge-v<version>` tag) points directly at HEAD and a prior published
  release exists, validate the site pages against that prior published release instead of failing.
  Refused together with -Render. Any stale or hand-edited page, any untagged older record, or any
  commit after the tag still fails.

.EXAMPLE
  ./scripts/release-notes.ps1            # the check, as scripts/check.ps1 runs it
.EXAMPLE
  ./scripts/release-notes.ps1 -Render    # after adding a record to docs/release-notes.json
#>
param(
    [switch]$Render,
    [switch]$AllowTaggedHead
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot/lib/verdict.ps1"
if ($Render -and $AllowTaggedHead) {
    Write-Host "release-notes: -Render and -AllowTaggedHead cannot be combined." -ForegroundColor Red
    Exit-Verdict 'release-notes' 2 'conflicting flags'
}
$script:ReleaseNotesFileDoHelper = Join-Path $PSScriptRoot 'lib/filedo-cli.ps1'
if (Test-Path -LiteralPath $script:ReleaseNotesFileDoHelper) { . $script:ReleaseNotesFileDoHelper } # native-guard: loads the library itself
$script:HasFileDo = [bool](Get-Command Test-FileDoPaths -ErrorAction SilentlyContinue)
function Read-ReleaseNotesText([string]$Path) {
    if ($script:HasFileDo) { return Read-FileDoText -Path $Path }
    return [IO.File]::ReadAllText([IO.Path]::Combine((Get-Location).Path, $Path), [Text.Encoding]::UTF8) # native-guard: fallback when the library is absent
}
function Test-ReleaseNotesPaths([string[]]$Paths) {
    if ($script:HasFileDo) { return Test-FileDoPaths -Path $Paths }
    $map = @{}
    foreach ($p in $Paths) { $map[$p] = Test-Path -LiteralPath $p } # native-guard: fallback when the library is absent
    return $map
}
function Write-ReleaseNotesText([string]$Path, [string]$Content) {
    if ($script:HasFileDo) { Write-FileDoText -Path $Path -Content $Content -Replace }
    else { [IO.File]::WriteAllText([IO.Path]::Combine((Get-Location).Path, $Path), $Content, [Text.UTF8Encoding]::new($false)) } # native-guard: fallback when the library is absent
}

$SourcePath = 'docs/release-notes.json'
$PagePath = 'site/release-notes.html'
$Block = 'releases'
$ReleasesUrl = 'https://github.com/SerZhyAle/doc-html-translate/releases/tag/'
# The page keys Ukrainian as `ua` (the site's language value space); the source and the sitemap say `uk`.
# English first in source order, so the page read without JavaScript opens in English (ticket E0111, F9).
$Langs = @(@{ source = 'en'; page = 'en' }, @{ source = 'ru'; page = 'ru' }, @{ source = 'uk'; page = 'ua' })

$root = (& git rev-parse --show-toplevel 2>$null)
if ($LASTEXITCODE -ne 0 -or -not $root) {
    Write-Host "release-notes: not inside a git checkout - the tags cannot be listed."
    Exit-Verdict 'release-notes' 2 'no git checkout'
}
$root = $root.Trim()
Set-Location $root
Write-Subject 'release-notes' "$SourcePath and $PagePath against the release tags of $(Get-TreeLabel)"

$present = Test-ReleaseNotesPaths @($SourcePath, $PagePath)
foreach ($f in @($SourcePath, $PagePath)) {
    if (-not $present[$f]) {
        Write-Host "release-notes: $f is missing."
        Exit-Verdict 'release-notes' 2 "no $f"
    }
}

$errors = [System.Collections.Generic.List[string]]::new()
function Add-Finding([string]$Message) { $script:errors.Add($Message) }

# ── the source ────────────────────────────────────────────────
try { $data = Read-ReleaseNotesText $SourcePath | ConvertFrom-Json }
catch {
    Write-Host "release-notes: $SourcePath is not valid JSON: $($_.Exception.Message)" -ForegroundColor Red
    Exit-Verdict 'release-notes' 1 'source is not JSON'
}
if ($data.schema -ne 1) { Add-Finding "${SourcePath}: schema must be 1" }
foreach ($l in $Langs) { if ([string]::IsNullOrWhiteSpace([string]$data.link.($l.source))) { Add-Finding "${SourcePath}: link.$($l.source) (the label of the GitHub release link) is missing" } }
$records = @($data.releases)
if (-not $records.Count) { Add-Finding "${SourcePath}: no release records" }

$versionRx = '^(\d{2})\.(\d{2})(\d{2})\.(\d{4})$'
$dateRx = '^(\d{4})-(\d{2})-(\d{2})$'
$styleRx = "$([char]0x2014)|$([char]0x2026)|\.\.\."
$previous = $null
foreach ($r in $records) {
    $at = "${SourcePath} $($r.version)"
    $vm = [regex]::Match([string]$r.version, $versionRx)
    if (-not $vm.Success) { Add-Finding "${at}: the version is not of the shape YY.MMDD.HHmm"; continue }
    $dm = [regex]::Match([string]$r.date, $dateRx)
    if (-not $dm.Success) { Add-Finding "${at}: the date is not YYYY-MM-DD" }
    elseif ($dm.Groups[1].Value.Substring(2) -ne $vm.Groups[1].Value -or $dm.Groups[2].Value -ne $vm.Groups[2].Value -or $dm.Groups[3].Value -ne $vm.Groups[3].Value) {
        Add-Finding "${at}: the date $($r.date) disagrees with the version's year, month and day"
    }
    if ($null -ne $previous -and [string]::CompareOrdinal($previous, [string]$r.version) -le 0) {
        Add-Finding "${at}: not strictly descending (after $previous)"
    }
    $previous = [string]$r.version

    $counts = @{}
    foreach ($l in $Langs) {
        $bullets = @($r.notes.($l.source))
        $counts[$l.source] = $bullets.Count
        if (-not $bullets.Count) { Add-Finding "${at}: no $($l.source) notes"; continue }
        foreach ($b in $bullets) {
            if ([string]::IsNullOrWhiteSpace([string]$b)) { Add-Finding "${at}: an empty $($l.source) bullet"; continue }
            if ($b -match $styleRx) { Add-Finding "${at}: a $($l.source) bullet carries a long dash, an ellipsis or three dots (house style: plain hyphen, '..'): $($b.Substring(0, [Math]::Min(60, $b.Length)))" }
        }
    }
    if (($counts.Values | Sort-Object -Unique).Count -gt 1) {
        Add-Finding "${at}: the languages are not mirrored (en $($counts['en']), ru $($counts['ru']), uk $($counts['uk']) bullets)"
    }
}

# ── the tags ──────────────────────────────────────────────────
$tagLines = @(& git tag --list 'v[0-9]*' 'ext-*' 2>$null)
if ($LASTEXITCODE -ne 0) { Exit-Verdict 'release-notes' 2 'git tag failed' }
$allTags = @($tagLines | ForEach-Object { "$_".Trim() } | Where-Object { $_ })
$tags = @($allTags | Where-Object { $_ -match '^v\d{2}\.\d{4}\.\d{4}$' })
if (-not $tags.Count) {
    Write-Host "release-notes: this clone has no app release tags (v<version>); the notes cannot be held against them. Fetch the tags and run again."
    Exit-Verdict 'release-notes' 2 'no release tags in this clone'
}
$recordVersions = @($records | ForEach-Object { [string]$_.version })
foreach ($t in $tags) {
    if ($t.Substring(1) -notin $recordVersions) { Add-Finding "tag ${t} has no record in $SourcePath (a release must have notes)" }
}
foreach ($i in 0..([Math]::Max($records.Count, 1) - 1)) {
    if ($i -ge $records.Count) { break }
    $v = [string]$records[$i].version
    if ("v$v" -in $tags) { continue }
    if ($i -eq 0) { Write-Host "  $v is the newest record and has no tag yet: read as the release in preparation (not rendered to pages)." -ForegroundColor Yellow }
    else { Add-Finding "$SourcePath $v has no tag v$v and is not the newest record" }
}
$publishedRecords = @($records | Where-Object { "v$($_.version)" -in $tags })
if (-not $publishedRecords.Count) {
    Add-Finding "${SourcePath}: no tagged release record exists to render"
}
$headCommit = ''
function Get-GitTagCommit([string]$TagName) {
    $out = & git rev-parse --verify --quiet "refs/tags/${TagName}^{commit}" 2>$null
    if ($LASTEXITCODE -ne 0 -or -not $out) { return '' }
    return ([string]($out | Select-Object -First 1)).Trim()
}
if ($AllowTaggedHead) {
    $hOut = & git rev-parse --verify HEAD 2>$null
    if ($LASTEXITCODE -eq 0 -and $hOut) { $headCommit = ([string]($hOut | Select-Object -First 1)).Trim() }
}
if ($AllowTaggedHead -and $headCommit -and $publishedRecords.Count -gt 1 -and ([string]$publishedRecords[0].version -eq [string]$records[0].version)) {
    $newestVer = [string]$records[0].version
    $newestTagCommit = Get-GitTagCommit "v$newestVer"
    if ($newestTagCommit -and $newestTagCommit -eq $headCommit) {
        Write-Host "  $newestVer is tagged on HEAD and is the newest record: allowed as the release commit before post-tag render (checking against v$($publishedRecords[1].version))." -ForegroundColor Yellow
        $publishedRecords = @($publishedRecords | Select-Object -Skip 1)
    }
}

# ── the render ────────────────────────────────────────────────
function ConvertTo-HtmlText([string]$s) { return $s.Replace('&', '&amp;').Replace('<', '&lt;').Replace('>', '&gt;').Replace('"', '&quot;') }

function Get-Render {
    $sb = [System.Text.StringBuilder]::new()
    $null = $sb.Append("    <!-- release-notes:begin $Block (rendered from $SourcePath by scripts/release-notes.ps1 -Render; edit the records there) -->`n")
    foreach ($r in $publishedRecords) {
        $v = [string]$r.version
        $id = 'v' + $v.Replace('.', '-')
        $null = $sb.Append("    <section class=`"release`" id=`"$id`">`n")
        $null = $sb.Append("      <h2>$v <time datetime=`"$($r.date)`">$($r.date)</time></h2>`n")
        foreach ($l in $Langs) {
            $null = $sb.Append("      <ul data-l=`"$($l.page)`">`n")
            foreach ($b in @($r.notes.($l.source))) { $null = $sb.Append("        <li>$(ConvertTo-HtmlText ([string]$b))</li>`n") }
            $null = $sb.Append("      </ul>`n")
        }
        $link = "$ReleasesUrl" + "v$v"
        $null = $sb.Append("      <p class=`"meta`"><a href=`"$link`">" + (($Langs | ForEach-Object { "<span data-l=`"$($_.page)`">$(ConvertTo-HtmlText (([string]$data.link.($_.source)).Replace('{version}', $v)))</span>" }) -join '') + "</a></p>`n")
        $null = $sb.Append("    </section>`n")
    }
    $null = $sb.Append("    <!-- release-notes:end $Block -->`n")
    return $sb.ToString()
}

# The items of the newest published record, as the landing shows them below #get (ticket E0111, F6 and F67).
function Get-WhatsNewRender {
    if (-not $publishedRecords.Count) { return '' }
    $r = $publishedRecords[0]
    $v = [string]$r.version
    $sb = [System.Text.StringBuilder]::new()
    $null = $sb.Append("    <!-- release-notes:begin whatsnew (rendered from $SourcePath by scripts/release-notes.ps1 -Render; edit the records there) -->`n")
    $null = $sb.Append("    <section class=`"section`" id=`"whats-new`">`n")
    $null = $sb.Append("      <h2 class=`"section-title`"><span class=`"h`">#</span> " + (($Langs | ForEach-Object { "<span data-l=`"$($_.page)`">$(ConvertTo-HtmlText (([string]$data.whatsNew.($_.source)).Replace('{version}', $v)))</span>" }) -join '') + "</h2>`n")
    foreach ($l in $Langs) {
        $null = $sb.Append("      <ul data-l=`"$($l.page)`">`n")
        foreach ($b in @($r.notes.($l.source))) { $null = $sb.Append("        <li>$(ConvertTo-HtmlText ([string]$b))</li>`n") }
        $null = $sb.Append("      </ul>`n")
    }
    $null = $sb.Append("    </section>`n")
    $null = $sb.Append("    <!-- release-notes:end whatsnew -->`n")
    return $sb.ToString()
}

# Git may check out HTML with CRLF on Windows. Compare the generated block in its
# canonical LF form, so line endings cannot hide either marker or a real content edit.
$pageText = (Read-ReleaseNotesText $PagePath).Replace("`r`n", "`n")
$begins = [regex]::Matches($pageText, "(?m)^[ \t]*<!-- release-notes:begin $Block\b[^\n]*-->[ \t]*\n")
$ends = [regex]::Matches($pageText, "(?m)^[ \t]*<!-- release-notes:end $Block -->[ \t]*\n")
if ($begins.Count -ne 1 -or $ends.Count -ne 1 -or $ends[0].Index -lt $begins[0].Index) {
    Add-Finding "${PagePath}: must carry exactly one '<!-- release-notes:begin $Block -->' and one matching end marker, in that order"
} elseif ($records.Count) {
    $start = $begins[0].Index
    $stop = $ends[0].Index + $ends[0].Length
    $expected = Get-Render
    $current = $pageText.Substring($start, $stop - $start)
    if ($current -ne $expected) {
        if ($Render) {
            $new = $pageText.Substring(0, $start) + $expected + $pageText.Substring($stop)
            Write-ReleaseNotesText $PagePath $new
            Write-Host "release-notes: rewrote the $Block block of $PagePath from $SourcePath." -ForegroundColor Cyan
        } else {
            Add-Finding "${PagePath}: the '$Block' block is not the render of $SourcePath (run scripts/release-notes.ps1 -Render; never edit the block by hand)"
        }
    }
}

# ── the release facts of the other pages ──────────────────────
# DOCUMENTATION_CONCEPT section 4: the version a page shows, the JSON-LD softwareVersion of the app and the asset
# names are build-time facts, rendered here from the newest record by the release flow - never typed by hand and
# never fetched by the visitor's browser. A page carries a fact by its marker: <span id="releaseTag">, a
# "softwareVersion" member (the app's landings only; the extension page carries none), <code data-rf="setup|cli|gui|zip">,
# <span data-rf="extension"> beside a store button of the extension.
function Get-ReleaseFacts([string]$Text, [string]$V, [string]$Ext) {
    $names = @{ setup = "doc-html-translate-setup-$V.exe"; cli = "doc-html-translate-$V-windows-x64.exe"; gui = "doc-html-ui-$V-windows-x64.exe"; zip = "doc-html-translate-$V-windows-x64.zip" }
    $t = [regex]::Replace($Text, '<span id="releaseTag">[^<]*</span>', "<span id=`"releaseTag`"> v$V</span>")
    $t = [regex]::Replace($t, '"softwareVersion": "[^"]*"', "`"softwareVersion`": `"$V`"")
    if ($Ext) { $t = [regex]::Replace($t, '<span data-rf="extension">[^<]*</span>', "<span data-rf=`"extension`"> v$Ext</span>") }
    return [regex]::Replace($t, '<code data-rf="(setup|cli|gui|zip)">[^<]*</code>', { param($m) "<code data-rf=`"$($m.Groups[1].Value)`">$($names[$m.Groups[1].Value])</code>" })
}
$sitePages = @()
$stampPath = Join-Path $root '.sza-canon.json'
if ((Test-ReleaseNotesPaths @($stampPath))[$stampPath]) {
    try {
        $stamp = Read-ReleaseNotesText $stampPath | ConvertFrom-Json
        $siteRootPrefix = if ($stamp.site.root -and $stamp.site.root -ne '.') { "$($stamp.site.root.TrimEnd('/'))/" } else { '' }
        $sitePages = @($stamp.site.pages | Where-Object { $_ } | ForEach-Object { "$siteRootPrefix$_" })
    } catch { }
    if (-not $sitePages.Count) { Add-Finding ".sza-canon.json: no site.pages, so the release facts of the pages cannot be held" }
} else {
    $trackedHtml = @(& git ls-files 'site/*.html' 'site/*/*.html' 2>$null | ForEach-Object { ([string]$_).Trim().Replace('\', '/') })
    $sitePages = @($trackedHtml | Where-Object {
        ($_ -match '^site/[^/]+\.html$' -and $_ -ne 'site/404.html' -and $_ -notmatch '^site/google[0-9a-f]+\.html$') -or
        ($_ -match '^site/[a-z]{2}/index\.html$')
    })
    if (-not $sitePages.Count) { Add-Finding "no tracked site HTML pages found (and .sza-canon.json absent)" }
}
$factPages = 0
function Compare-ExtVersion([string]$A, [string]$B) {
    $pa = $A.Split('.')
    $pb = $B.Split('.')
    for ($i = 0; $i -lt 3; $i++) {
        $d = [int]$pa[$i] - [int]$pb[$i]
        if ($d -ne 0) { return $d }
    }
    return 0
}
function Get-MaxExtVersion([string[]]$Versions) {
    $best = ''
    foreach ($ver in $Versions) {
        if (-not $ver) { continue }
        if (-not $best -or (Compare-ExtVersion $ver $best) -gt 0) { $best = $ver }
    }
    return $best
}
$extVersionRx = '^\d{2}\.[1-9]\d{2,3}\.(0|[1-9]\d{0,3})$'
$cwsExtVersions = [System.Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
$edgeExtVersions = [System.Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
foreach ($t in $allTags) {
    if ($t -match '^ext-cws-v(\d{2}\.[1-9]\d{2,3}\.(0|[1-9]\d{0,3}))$') { $null = $cwsExtVersions.Add($Matches[1]) }
    elseif ($t -match '^ext-edge-v(\d{2}\.[1-9]\d{2,3}\.(0|[1-9]\d{0,3}))$') { $null = $edgeExtVersions.Add($Matches[1]) }
}
$bothExtVersions = @($cwsExtVersions | Where-Object { $edgeExtVersions.Contains($_) })
$anyExtVersions = @($cwsExtVersions) + @($edgeExtVersions)
$latestPublishedExt = Get-MaxExtVersion $bothExtVersions
$latestAnyExtTag = Get-MaxExtVersion $anyExtVersions
$extensionVersion = [string]$data.extension.version
$priorPublishedExt = Get-MaxExtVersion @($bothExtVersions | Where-Object { $_ -ne $extensionVersion })
if ($extensionVersion -and $extensionVersion -notmatch $extVersionRx) {
    Add-Finding "${SourcePath}: extension.version '$extensionVersion' is not the stores' integer shape YY.MDD.Hmm"
}
$publishedExtension = $extensionVersion
if ($extensionVersion -and $extensionVersion -match $extVersionRx) {
    if ($latestAnyExtTag -and (Compare-ExtVersion $extensionVersion $latestAnyExtTag) -lt 0) {
        Add-Finding "${SourcePath}: extension.version '$extensionVersion' is older than tagged extension release '$latestAnyExtTag'"
        $publishedExtension = $latestPublishedExt
    } else {
        $missingExtTags = @()
        if (-not $cwsExtVersions.Contains($extensionVersion)) { $missingExtTags += "ext-cws-v$extensionVersion" }
        if (-not $edgeExtVersions.Contains($extensionVersion)) { $missingExtTags += "ext-edge-v$extensionVersion" }
        if ($missingExtTags.Count) {
            if ($latestPublishedExt) {
                Write-Host "  extension $extensionVersion is missing tag(s) ($($missingExtTags -join ', ')): read as the extension release in preparation (not rendered to pages; keeping v$latestPublishedExt)." -ForegroundColor Yellow
                $publishedExtension = $latestPublishedExt
            } else {
                Add-Finding "${SourcePath}: extension.version '$extensionVersion' is missing extension release tag(s): $($missingExtTags -join ', ') (never publish an untagged extension version)"
                $publishedExtension = ''
            }
        } elseif ($AllowTaggedHead -and $headCommit -and $priorPublishedExt -and $extensionVersion -eq $latestPublishedExt) {
            $cwsCommit = Get-GitTagCommit "ext-cws-v$extensionVersion"
            $edgeCommit = Get-GitTagCommit "ext-edge-v$extensionVersion"
            if (($cwsCommit -and $cwsCommit -eq $headCommit) -or ($edgeCommit -and $edgeCommit -eq $headCommit)) {
                Write-Host "  extension $extensionVersion is tagged on HEAD: allowed as the release commit before post-tag render (keeping v$priorPublishedExt)." -ForegroundColor Yellow
                $publishedExtension = $priorPublishedExt
            }
        }
    }
}
if ($publishedRecords.Count -and [string]$publishedRecords[0].version -match $versionRx) {
    $v = [string]$publishedRecords[0].version
    $pagePresent = Test-ReleaseNotesPaths $sitePages
    foreach ($f in $sitePages) {
        if (-not $pagePresent[$f]) { continue }
        $text = Read-ReleaseNotesText $f
        if (-not $publishedExtension -and $text.Contains('data-rf="extension"')) { Add-Finding "${f}: it shows the extension's version, and $SourcePath has no tagged extension release" }
        $expected = Get-ReleaseFacts $text $v $publishedExtension
        if ($text -match 'release-notes:begin whatsnew\b') {
            foreach ($l in $Langs) { if ([string]::IsNullOrWhiteSpace([string]$data.whatsNew.($l.source))) { Add-Finding "${SourcePath}: whatsNew.$($l.source) (the heading of the landing's block) is missing" } }
            $block = '(?ms)^[ \t]*<!-- release-notes:begin whatsnew\b.*?<!-- release-notes:end whatsnew -->\r?\n'
            if ([regex]::Matches($expected, $block).Count -ne 1) { Add-Finding "${f}: must carry exactly one marked 'whatsnew' block" }
            else { $whatsNewBlock = Get-WhatsNewRender; $expected = [regex]::Replace($expected, $block, { param($m) $whatsNewBlock }) }
        }
        if ($expected -eq $text) {
            if ($text -match 'id="releaseTag"|"softwareVersion"|data-rf="') { $factPages++ }
            continue
        }
        if ($Render) {
            Write-ReleaseNotesText $f $expected
            Write-Host "release-notes: rendered the release facts of $f (v$v)." -ForegroundColor Cyan
            $factPages++
        } else {
            Add-Finding "${f}: its release facts are not the render of the newest published record v$v (run scripts/release-notes.ps1 -Render; never type a version by hand)"
        }
    }
}

Write-Host ""
Write-Host "release-notes: $($records.Count) record(s), $($tags.Count) app release tag(s), release facts on $factPages page(s)."
if ($errors.Count) {
    foreach ($m in $errors) { Write-Host "  $m" -ForegroundColor Red }
    Exit-Verdict 'release-notes' 1 "$($errors.Count) finding(s)"
}
Exit-Verdict 'release-notes' 0 ''
