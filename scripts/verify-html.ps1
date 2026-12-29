<#
.SYNOPSIS
  Render converted HTML in headless Chrome/Edge and assert the common checks, so the
  "Chrome-checked: total=N render=M broken=K" evidence in dev/CHANGELOG.md is cheap and
  repeatable instead of a throwaway temp/probe-*.mjs written from scratch each session.

.DESCRIPTION
  Zero extra dependencies - uses the same headless browser as scripts/store/make-screenshot.ps1
  (Edge --headless=new, Chrome fallback). For the target page it:
    1. loads the page headless and dumps the post-load DOM (--dump-dom),
    2. counts <img> and resolves each local src on disk (a missing/misnamed file = broken),
    3. reports <embed application/pdf> presence (the no-text-PDF fallback),
    4. optionally asserts a caller-supplied marker is present (-Expect),
    5. captures a screenshot and flags a blank/near-empty render.

  Prints one summary line per page in the changelog's own vocabulary:
      <page>: total=N render=M broken=K  [embed pdf] [expect ok]
  Exit code is non-zero if any assertion fails (broken>0, expected marker missing, blank render),
  so it can gate a build.

  A redirecting index.html is followed before anything is checked. The single-page merge writes
  one at the output root whenever the book's content lives in a subdirectory - an EPUB's OEBPS/ -
  and headless Chrome follows it, so --dump-dom returned the target's DOM while every relative
  src was still resolved against the root. That printed broken=55 on a book whose images are all
  present: a false FAIL on the product's primary input format.

.PARAMETER Path
  A converted-book output folder (its index.html + page_*.html are checked) or a single .html file.

.PARAMETER Expect
  Optional substring that must appear in the dumped DOM of every checked page (e.g. '<embed').

.PARAMETER Pages
  Optional glob for which pages to check inside a folder. Default: index.html + page_*.html.

.EXAMPLE
  ./scripts/verify-html.ps1 -Path "temp/Alice in Wonderland"
.EXAMPLE
  ./scripts/verify-html.ps1 -Path temp/out/index.html -Expect "<embed application/pdf"
#>
param(
    [Parameter(Mandatory = $true)][string]$Path,
    [string]$Expect,
    [string]$Pages
)

$ErrorActionPreference = "Stop"
. "$PSScriptRoot/lib/verdict.ps1"
. "$PSScriptRoot/lib/filedo-cli.ps1"; function Resolve-VerifyPath([string]$p) { $r = Resolve-FileDoPath -Path $p; if ($null -eq $r) { throw "Path not found: $p" }; return $r }

# Exit codes follow CHECK-VERDICT: 0 every page OK, 1 a page failed an assertion, 2 nothing could be
# checked (no headless browser, no such path, no .html under it). The last line is always
# "verify-html: PASS|FAIL|COULD NOT VERIFY (..)".

# ── locate a headless browser (Edge first, Chrome fallback) ──
$candidates = @(
    "$env:ProgramFiles\Microsoft\Edge\Application\msedge.exe",
    "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe",
    "$env:ProgramFiles\Google\Chrome\Application\chrome.exe",
    "${env:ProgramFiles(x86)}\Google\Chrome\Application\chrome.exe"
)
$present = Test-FileDoPaths -Path $candidates
$browser = $candidates | Where-Object { $present[$_] } | Select-Object -First 1
if (-not $browser) {
    Write-Host "No headless browser found (Edge or Chrome)."
    Exit-Verdict 'verify-html' 2 'no headless browser'
}

if (-not (Test-FileDoPath -Path $Path)) {
    Write-Host "Path not found: $Path"
    Exit-Verdict 'verify-html' 2 'path not found'
}

# ── follow a redirecting entry page ──────────────────────────
# internal/htmlgen/singlepage.go writes a 142-byte index.html at the output root when the book's
# base path is nested (an EPUB's OEBPS/): its whole body is `location.replace("OEBPS/index.html")`.
# The browser follows it, so the DOM that comes back belongs to the target while the directory the
# relative src values belong to is the target's, not the root's. Resolve the stub here so the page
# and its directory stay the same file. Chains are followed a few times and then given up on, so a
# cycle cannot hang the check.
function Get-RedirectTarget([string]$file) {
    $raw = Read-FileDoText -Path $file
    # A real page is never this small; the guard keeps the regex off every converted chapter.
    if (-not $raw -or $raw.Length -gt 2048) { return $null }
    $target = $null
    $js = [regex]::Match($raw, 'location\.replace\(\s*(["''])(.*?)\1')
    if ($js.Success) {
        $target = $js.Groups[2].Value
    } else {
        $meta = [regex]::Match($raw, '(?i)<meta[^>]*http-equiv\s*=\s*["'']?refresh["'']?[^>]*url\s*=\s*["'']?([^"''>\s]+)')
        if ($meta.Success) { $target = $meta.Groups[1].Value }
    }
    if (-not $target -or $target -match '^(https?:|data:)') { return $null }
    $target = [uri]::UnescapeDataString(($target -split '[?#]', 2)[0])
    $abs = Join-Path (Split-Path -Parent $file) $target
    if (Test-FileDoPath -Path $abs -PathType Leaf) { return (Resolve-VerifyPath $abs) }
    return $null
}

function Resolve-EntryPage([string]$file) {
    for ($i = 0; $i -lt 4; $i++) {
        $next = Get-RedirectTarget $file
        if (-not $next -or $next -eq $file) { break }
        Write-Host ("  ..   " + (Split-Path -Leaf $file) + " redirects to " + $next.Substring((Split-Path -Parent $file).Length + 1)) -ForegroundColor DarkGray
        $file = $next
    }
    return $file
}

# ── resolve the page list ────────────────────────────────────
# A folder whose index.html is only a redirect is not where the book is: enumerate the directory it
# points into instead, so page_*.html of a multi-page EPUB is checked too.
$rootIndex = Join-Path $Path "index.html"
if ((Test-FileDoPath -Path $Path -PathType Container) -and (Test-FileDoPath -Path $rootIndex -PathType Leaf)) {
    $entry = Resolve-EntryPage ((Resolve-VerifyPath $rootIndex))
    $entryDir = Split-Path -Parent $entry
    if ($entryDir -ne (Resolve-VerifyPath $Path)) { $Path = $entryDir }
}

$item = Get-FileDoFileInfo -Path $Path
if ($item.Type -eq 'folder') {
    # Filter in PowerShell (-like), NOT the provider -Filter, so wildcard classes
    # like page_00[1-3].html actually work (the FileSystem -Filter ignores them).
    $all = @(Get-FileDoFiles -Path $item.FullName -Name '*.html' -Depth 1)
    if ($Pages) {
        $files = @($all | Where-Object { $_.Name -like $Pages } | Sort-Object Name)
    } else {
        $files = @($all | Where-Object { $_.Name -eq 'index.html' -or $_.Name -like 'page_*.html' } | Sort-Object Name)
        if (-not $files) { $files = @($all | Sort-Object Name) }
    }
} else {
    # A single file gets the same treatment: -Path <book>/index.html on an EPUB is the redirect.
    $files = @(Get-FileDoFileInfo -Path (Resolve-EntryPage $item.FullName))
}
if (-not $files) {
    Write-Host "No .html files to check under $Path."
    Exit-Verdict 'verify-html' 2 'no .html files'
}
Write-Subject 'verify-html' "$($files.Count) page(s) under $Path, rendered by $(Split-Path -Leaf $browser)"

$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("verify-html-" + [System.IO.Path]::GetRandomFileName())
New-FileDoDirectory -Path $tmp
$profileDir = Join-Path $tmp "profile"

function ConvertTo-FileUrl([string]$p) { "file:///" + ((Resolve-VerifyPath $p) -replace '\\', '/' -replace ' ', '%20') }

$failures = 0
Add-Type -AssemblyName System.Drawing

foreach ($f in $files) {
    $url = ConvertTo-FileUrl $f.FullName
    $dir = Split-Path -Parent $f.FullName

    # 1. dump the post-load DOM (fall back to the raw file if the dump comes back empty)
    $dom = & $browser --headless=new --disable-gpu --no-first-run --hide-scrollbars `
        --user-data-dir="$profileDir" --virtual-time-budget=4000 --dump-dom $url 2>$null | Out-String
    if (-not $dom -or $dom.Length -lt 100) { $dom = Read-FileDoText -Path $f.FullName }

    $pageFail = @()

    # 2. images: count, resolve local src on disk.
    # Backreference the opening quote (\1) so a literal apostrophe inside a
    # double-quoted src (e.g. "pdf_images/Aphrodite's Mirror.jpg", which is how
    # --dump-dom serialises &#39;) does not truncate the captured path.
    $imgSrcs = [regex]::Matches($dom, '<img\b[^>]*?\bsrc\s*=\s*(["''])(.*?)\1') | ForEach-Object { $_.Groups[2].Value }
    $total = $imgSrcs.Count
    $local = [System.Collections.Generic.List[string]]::new()
    foreach ($src in $imgSrcs) {
        # HTML-decode FIRST: 'Aphrodite&#39;s' would otherwise keep a stray '#'
        # that a naive fragment-split ([?#]) chops the path on.
        $s = [System.Net.WebUtility]::HtmlDecode($src)
        if ($s -match '^(data:|https?://)') { continue }        # inline/remote - assume ok
        $s = ($s -replace '^file:///', '')
        $s = ($s -split '[?#]', 2)[0]                           # drop a real query/fragment suffix
        $decoded = [uri]::UnescapeDataString($s)
        $abs = if ([System.IO.Path]::IsPathRooted($decoded)) { $decoded } else { Join-Path $dir $decoded }
        $local.Add($abs)
    }
    # One batched existence query per page instead of one per image.
    $onDisk = Test-FileDoPaths -Path $local.ToArray()
    $broken = @($local | Where-Object { -not $onDisk[$_] }).Count
    $render = $total - $broken
    if ($broken -gt 0) { $pageFail += "broken=$broken" }

    # 3. <embed application/pdf> presence
    $hasEmbed = $dom -match '<embed\b[^>]*application/pdf' -or $dom -match '<embed\b[^>]*\.pdf'

    # 4. caller-supplied marker
    $expectOk = $true
    if ($Expect) {
        $expectOk = $dom.Contains($Expect)
        if (-not $expectOk) { $pageFail += "missing:'$Expect'" }
    }

    # 5. screenshot blank check
    $shot = Join-Path $tmp ([System.IO.Path]::GetFileNameWithoutExtension($f.Name) + ".png")
    & $browser --headless=new --disable-gpu --no-first-run --hide-scrollbars `
        --user-data-dir="$profileDir" --window-size=1200,900 "--screenshot=$shot" $url 2>$null | Out-Null
    $blank = $true
    if (Test-FileDoPath -Path $shot) {
        try {
            $img = [System.Drawing.Image]::FromFile($shot)
            if ($img.Width -ge 200 -and $img.Height -ge 200) { $blank = $false }
            $img.Dispose()
        } catch { $blank = $true }
    }
    if ($blank) { $pageFail += "blank-render" }

    # ── report line, in the changelog's vocabulary ──
    $flags = @()
    if ($hasEmbed) { $flags += "embed pdf" }
    if ($Expect -and $expectOk) { $flags += "expect ok" }
    $flagStr = if ($flags) { "  [" + ($flags -join "] [") + "]" } else { "" }
    $line = ("{0,-16} total={1} render={2} broken={3}{4}" -f $f.Name, $total, $render, $broken, $flagStr)

    if ($pageFail.Count -gt 0) {
        Write-Host ("  FAIL " + $line + "  <- " + ($pageFail -join ", ")) -ForegroundColor Red
        $failures++
    } else {
        Write-Host ("  ok   " + $line) -ForegroundColor Green
    }
}

Remove-FileDoItem -Path $tmp -Permanent -IgnoreErrors

Write-Host ""
if ($failures -gt 0) {
    Exit-Verdict 'verify-html' 1 "$failures of $($files.Count) page(s)"
}
Exit-Verdict 'verify-html' 0 "$($files.Count) page(s)"
