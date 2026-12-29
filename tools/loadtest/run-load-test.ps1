<#
.SYNOPSIS
    Portable long-running load test harness for doc-html-translate.exe.
.DESCRIPTION
    Generates a synthetic multi-format corpus (standard lightweight or heavy multi-MB
    multi-chapter/image-bearing profile), runs doc-html-translate.exe sequentially or
    across concurrent worker slots for the configured duration, samples process
    memory/CPU/latency per iteration, writes JSONL/CSV/log files, and produces
    summary.json + report.md (with self-run and optional baseline outlier reporting).
#>
[CmdletBinding()]
param(
    [double]$Hours = 4,
    [double]$DurationMinutes = 0,
    [int]$MaxIterations = 0,
    [string[]]$Formats = @('txt', 'md', 'html', 'rtf', 'fb2', 'epub', 'cbz'),
    [ValidateSet('standard', 'heavy')]
    [string]$Profile = 'standard',
    [ValidateRange(1, 64)]
    [int]$Workers = 1,
    [string]$ExePath = '',
    [string]$OutRoot = '',
    [int]$CooldownMs = 100,
    [switch]$KeepOutput,
    [string]$Baseline = '',
    [ValidateRange(0.0, 1000.0)]
    [double]$OutlierMultiplier = 3.0,
    [ValidateRange(0.0, 3600000.0)]
    [double]$OutlierThresholdMs = 0.0,
    [ValidateRange(1, 500)]
    [int]$MaxOutliers = 20
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem

$script:HasSystemDrawing = $false
try {
    Add-Type -AssemblyName System.Drawing -ErrorAction Stop
    $script:HasSystemDrawing = $true
} catch {
    $script:HasSystemDrawing = $false
}

if ([string]::IsNullOrWhiteSpace($ExePath)) {
    $ExePath = Join-Path $PSScriptRoot 'doc-html-translate.exe'
}
if (-not (Test-Path -LiteralPath $ExePath)) { # native-guard: portable tester-PC load harness without FileDO
    throw "Executable not found: $ExePath. Pass -ExePath or place doc-html-translate.exe next to run-load-test.ps1."
}
$ExePath = (Resolve-Path -LiteralPath $ExePath).Path

if ([string]::IsNullOrWhiteSpace($OutRoot)) {
    $OutRoot = Join-Path $PSScriptRoot 'results'
}
$runStamp = Get-Date -Format 'yyyyMMdd_HHmmss'
$runDir = Join-Path $OutRoot "run_$runStamp"
$corpusDir = Join-Path $runDir 'corpus'
$workDir = Join-Path $runDir 'work'
New-Item -ItemType Directory -Path $runDir, $corpusDir, $workDir -Force | Out-Null

$logPath = Join-Path $runDir 'load-test.log'
$jsonlPath = Join-Path $runDir 'results.jsonl'
$csvPath = Join-Path $runDir 'metrics.csv'
$summaryPath = Join-Path $runDir 'summary.json'
$reportPath = Join-Path $runDir 'report.md'

function Write-Log {
    param([string]$Message, [string]$Level = 'INFO')
    $ts = Get-Date -Format 'yyyy-MM-dd HH:mm:ss.fff'
    $line = "[$ts] [$Level] $Message"
    Add-Content -LiteralPath $logPath -Value $line -Encoding UTF8 # native-guard: portable tester-PC load harness without FileDO
    Write-Host $line
}

function Get-OptionalProperty {
    param($Obj, [string]$Name, $Default = $null)
    if ($null -eq $Obj) { return $Default }
    $prop = $Obj.PSObject.Properties[$Name]
    if ($null -eq $prop) { return $Default }
    return $prop.Value
}

function Get-Percentile {
    param([double[]]$Values, [double]$Percentile)
    if ($null -eq $Values -or $Values.Count -eq 0) { return 0.0 }
    $sorted = @($Values | Sort-Object)
    $idx = [int][Math]::Ceiling(($Percentile / 100.0) * $sorted.Count) - 1
    if ($idx -lt 0) { $idx = 0 }
    if ($idx -ge $sorted.Count) { $idx = $sorted.Count - 1 }
    return [double]$sorted[$idx]
}

function New-SyntheticImageBytes {
    param(
        [int]$Width = 640,
        [int]$Height = 480,
        [int]$Seed = 1,
        [ValidateSet('jpg', 'png')]
        [string]$ImageFormat = 'jpg'
    )

    if ($script:HasSystemDrawing) {
        $bmp = $null
        $g = $null
        $ms = $null
        try {
            $bmp = New-Object System.Drawing.Bitmap($Width, $Height, [System.Drawing.Imaging.PixelFormat]::Format24bppRgb)
            $rect = New-Object System.Drawing.Rectangle(0, 0, $Width, $Height)
            $data = $bmp.LockBits($rect, [System.Drawing.Imaging.ImageLockMode]::WriteOnly, $bmp.PixelFormat)
            try {
                $byteCount = $data.Stride * $Height
                $bytes = New-Object byte[] $byteCount
                $rng = [System.Random]::new($Seed)
                $rng.NextBytes($bytes)
                [System.Runtime.InteropServices.Marshal]::Copy($bytes, 0, $data.Scan0, $byteCount)
            } finally {
                $bmp.UnlockBits($data)
            }

            $g = [System.Drawing.Graphics]::FromImage($bmp)
            $headerBrush = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(24, 34, 52))
            $bandBrush = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(235, 240, 246))
            $accentPen = New-Object System.Drawing.Pen([System.Drawing.Color]::FromArgb(40, 120, 210), 4)
            try {
                $g.FillRectangle($headerBrush, 0, 0, $Width, 56)
                $g.FillRectangle($bandBrush, 24, 80, ($Width - 48), 80)
                $g.DrawRectangle($accentPen, 24, 80, ($Width - 48), ($Height - 104))
            } finally {
                $headerBrush.Dispose()
                $bandBrush.Dispose()
                $accentPen.Dispose()
            }

            $ms = New-Object System.IO.MemoryStream
            $fmt = if ($ImageFormat -eq 'png') { [System.Drawing.Imaging.ImageFormat]::Png } else { [System.Drawing.Imaging.ImageFormat]::Jpeg }
            $bmp.Save($ms, $fmt)
            return $ms.ToArray()
        } finally {
            if ($null -ne $g) { $g.Dispose() }
            if ($null -ne $bmp) { $bmp.Dispose() }
            if ($null -ne $ms) { $ms.Dispose() }
        }
    }

    # Pure managed fallback when System.Drawing is unavailable: 1x1 transparent PNG.
    return [Convert]::FromBase64String('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=')
}

function New-HeavyParagraphPool {
    return @(
        'The archive processor walked every spine entry in deterministic order, validating XML namespaces, relative asset paths, and UTF-8 normalization across repeated chapters.'
        'During sustained conversion runs, large books stress zip inflation buffers, HTML tree rewriting, style extraction, and temporary file rotation without leaking native handles.'
        'Careful typography preserves dialogue, numbers (1894, 2026, 42.75%), and accented prose such as cafe, naive, and resume while keeping generated navigation lightweight.'
        'Embedded illustrations and comic plates force image decoding and asset copying alongside chapter splitting, producing realistic disk and working-set pressure.'
        'Each section repeats structured headings, lists, and quotations so multi-level table-of-contents builders and splitters exercise real-world document depth.'
        'Concurrent CLI workers isolate their output folders under the run work root so parallel conversions compete for CPU, cache, and storage without colliding on paths.'
    )
}

function New-HeavyChapterPlainText {
    param([int]$ChapterNumber, [int]$ParagraphsPerChapter, [string[]]$Pool)
    $sb = New-Object System.Text.StringBuilder(32768)
    [void]$sb.AppendLine("Chapter $ChapterNumber - Sustained Load Verification")
    [void]$sb.AppendLine('')
    for ($i = 1; $i -le $ParagraphsPerChapter; $i++) {
        $base = $Pool[($ChapterNumber + $i) % $Pool.Count]
        [void]$sb.Append("[$ChapterNumber.$i] ")
        [void]$sb.Append($base)
        [void]$sb.Append(' ')
        [void]$sb.AppendLine($Pool[($ChapterNumber + $i + 2) % $Pool.Count])
        [void]$sb.AppendLine('')
    }
    return $sb.ToString()
}

function Write-ZipTextEntry {
    param(
        [System.IO.Compression.ZipArchive]$Archive,
        [string]$EntryName,
        [string]$Text,
        [System.IO.Compression.CompressionLevel]$Level = [System.IO.Compression.CompressionLevel]::Fastest
    )
    $entry = $Archive.CreateEntry($EntryName, $Level)
    $stream = $entry.Open()
    $writer = New-Object System.IO.StreamWriter($stream, [System.Text.UTF8Encoding]::new($false))
    try {
        $writer.Write($Text)
    } finally {
        $writer.Dispose()
    }
}

function Write-ZipBinaryEntry {
    param(
        [System.IO.Compression.ZipArchive]$Archive,
        [string]$EntryName,
        [byte[]]$Bytes,
        [System.IO.Compression.CompressionLevel]$Level = [System.IO.Compression.CompressionLevel]::NoCompression
    )
    $entry = $Archive.CreateEntry($EntryName, $Level)
    $stream = $entry.Open()
    try {
        $stream.Write($Bytes, 0, $Bytes.Length)
    } finally {
        $stream.Dispose()
    }
}

function New-SyntheticCorpus {
    param(
        [string]$TargetDir,
        [string[]]$EnabledFormats,
        [ValidateSet('standard', 'heavy')]
        [string]$CorpusProfile = 'standard'
    )

    $files = @{}

    if ($CorpusProfile -eq 'standard') {
        $paragraphs = 1..40 | ForEach-Object {
            "Paragraph $_ : The quick brown fox jumps over the lazy dog. Load testing memory, CPU, and HTML generation stability across repeated runs."
        }
        $bodyText = $paragraphs -join "`r`n`r`n"

        if ($EnabledFormats -contains 'txt') {
            $p = Join-Path $TargetDir 'sample.txt'
            Set-Content -LiteralPath $p -Value ("Load Test Document`r`n`r`n" + $bodyText) -Encoding UTF8 # native-guard: portable tester-PC load harness without FileDO
            $files['txt'] = $p
        }

        if ($EnabledFormats -contains 'md') {
            $p = Join-Path $TargetDir 'sample.md'
            $md = "# Load Test Document`n`n## Section 1`n`n" + $bodyText + "`n`n## Section 2`n`n- Item A`n- Item B`n"
            Set-Content -LiteralPath $p -Value $md -Encoding UTF8 # native-guard: portable tester-PC load harness without FileDO
            $files['md'] = $p
        }

        if ($EnabledFormats -contains 'html') {
            $p = Join-Path $TargetDir 'sample.html'
            $html = "<!DOCTYPE html><html lang=`"en`"><head><meta charset=`"utf-8`"><title>Load Test HTML</title></head><body><h1>Load Test</h1><p>$($paragraphs -join '</p><p>')</p></body></html>"
            Set-Content -LiteralPath $p -Value $html -Encoding UTF8 # native-guard: portable tester-PC load harness without FileDO
            $files['html'] = $p
        }

        if ($EnabledFormats -contains 'rtf') {
            $p = Join-Path $TargetDir 'sample.rtf'
            $rtf = "{\rtf1\ansi\deff0 {\fonttbl {\f0 Arial;}}\f0\fs24 Load Test RTF Document\par " + ($paragraphs -join "\par ") + "}"
            Set-Content -LiteralPath $p -Value $rtf -Encoding Ascii # native-guard: portable tester-PC load harness without FileDO
            $files['rtf'] = $p
        }

        if ($EnabledFormats -contains 'fb2') {
            $p = Join-Path $TargetDir 'sample.fb2'
            $fb2 = @"
<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">
  <description><title-info><genre>sci_fi</genre><author><first-name>Load</first-name><last-name>Tester</last-name></author><book-title>Load Test FB2</book-title><lang>en</lang></title-info></description>
  <body><section><title><p>Chapter 1</p></title><p>$($paragraphs -join '</p><p>')</p></section></body>
</FictionBook>
"@
            Set-Content -LiteralPath $p -Value $fb2 -Encoding UTF8 # native-guard: portable tester-PC load harness without FileDO
            $files['fb2'] = $p
        }

        if ($EnabledFormats -contains 'epub') {
            $p = Join-Path $TargetDir 'sample.epub'
            if (Test-Path -LiteralPath $p) { Remove-Item -LiteralPath $p -Force } # native-guard: portable tester-PC load harness without FileDO
            $zip = [System.IO.Compression.ZipFile]::Open($p, [System.IO.Compression.ZipArchiveMode]::Create) # native-guard: portable tester-PC load harness without FileDO
            try {
                Write-ZipTextEntry $zip 'mimetype' 'application/epub+zip' ([System.IO.Compression.CompressionLevel]::NoCompression)
                Write-ZipTextEntry $zip 'META-INF/container.xml' '<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>'
                Write-ZipTextEntry $zip 'OEBPS/content.opf' '<?xml version="1.0" encoding="utf-8"?><package xmlns="http://www.idpf.org/2007/opf" unique-identifier="uid" version="2.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Load Test EPUB</dc:title><dc:language>en</dc:language><dc:identifier id="uid">load-test-001</dc:identifier></metadata><manifest><item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/><item id="ch1" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine toc="ncx"><itemref idref="ch1"/></spine></package>'
                Write-ZipTextEntry $zip 'OEBPS/toc.ncx' '<?xml version="1.0" encoding="utf-8"?><ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1"><head><meta name="dtb:uid" content="load-test-001"/></head><docTitle><text>Load Test EPUB</text></docTitle><navMap><navPoint id="n1" playOrder="1"><navLabel><text>Chapter 1</text></navLabel><content src="ch1.xhtml"/></navPoint></navMap></ncx>'
                Write-ZipTextEntry $zip 'OEBPS/ch1.xhtml' "<?xml version=`"1.0`" encoding=`"utf-8`"?><html xmlns=`"http://www.w3.org/1999/xhtml`"><head><title>Chapter 1</title></head><body><h1>Chapter 1</h1><p>$($paragraphs -join '</p><p>')</p></body></html>"
            } finally {
                $zip.Dispose()
            }
            $files['epub'] = $p
        }

        if ($EnabledFormats -contains 'cbz') {
            $p = Join-Path $TargetDir 'sample.cbz'
            if (Test-Path -LiteralPath $p) { Remove-Item -LiteralPath $p -Force } # native-guard: portable tester-PC load harness without FileDO
            $pngBytes = [Convert]::FromBase64String('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=')
            $zip = [System.IO.Compression.ZipFile]::Open($p, [System.IO.Compression.ZipArchiveMode]::Create) # native-guard: portable tester-PC load harness without FileDO
            try {
                foreach ($imgName in @('001.png', '002.png')) {
                    Write-ZipBinaryEntry $zip $imgName $pngBytes ([System.IO.Compression.CompressionLevel]::Fastest)
                }
            } finally {
                $zip.Dispose()
            }
            $files['cbz'] = $p
        }

        return $files
    }

    # Heavy profile: multi-MB multi-chapter books and multi-page image archives.
    $pool = New-HeavyParagraphPool
    $imgExt = if ($script:HasSystemDrawing) { 'jpg' } else { 'png' }
    $imgMime = if ($script:HasSystemDrawing) { 'image/jpeg' } else { 'image/png' }
    $neededImages = 0
    if ($EnabledFormats -contains 'cbz') { $neededImages = [Math]::Max($neededImages, 12) }
    if ($EnabledFormats -contains 'epub') { $neededImages = [Math]::Max($neededImages, 8) }
    if ($EnabledFormats -contains 'fb2') { $neededImages = [Math]::Max($neededImages, 4) }

    $imageCache = @()
    for ($idx = 1; $idx -le $neededImages; $idx++) {
        $imageCache += , (New-SyntheticImageBytes -Width 640 -Height 480 -Seed (1000 + $idx * 37) -ImageFormat $imgExt)
    }

    $utf8NoBom = [System.Text.UTF8Encoding]::new($false)

    if ($EnabledFormats -contains 'txt') {
        $p = Join-Path $TargetDir 'sample.txt'
        $sb = New-Object System.Text.StringBuilder(3200000)
        [void]$sb.AppendLine('Heavy Load Test Book (TXT)')
        [void]$sb.AppendLine('==========================')
        [void]$sb.AppendLine('')
        for ($ch = 1; $ch -le 40; $ch++) {
            [void]$sb.Append((New-HeavyChapterPlainText -ChapterNumber $ch -ParagraphsPerChapter 180 -Pool $pool))
        }
        [System.IO.File]::WriteAllText($p, $sb.ToString(), $utf8NoBom) # native-guard: portable tester-PC load harness without FileDO
        $files['txt'] = $p
    }

    if ($EnabledFormats -contains 'md') {
        $p = Join-Path $TargetDir 'sample.md'
        $sb = New-Object System.Text.StringBuilder(3200000)
        [void]$sb.AppendLine('# Heavy Load Test Book (Markdown)')
        [void]$sb.AppendLine('')
        for ($ch = 1; $ch -le 40; $ch++) {
            [void]$sb.AppendLine("## Chapter $ch")
            [void]$sb.AppendLine('')
            [void]$sb.AppendLine("> Summary note for chapter $ch covering extraction, layout, and navigation stability.")
            [void]$sb.AppendLine('')
            [void]$sb.AppendLine("- Milestone ${ch}.1: archive and encoding scan")
            [void]$sb.AppendLine("- Milestone ${ch}.2: HTML generation and link rewrite")
            [void]$sb.AppendLine('')
            for ($i = 1; $i -le 175; $i++) {
                $t1 = $pool[($ch + $i) % $pool.Count]
                $t2 = $pool[($ch + $i + 3) % $pool.Count]
                [void]$sb.AppendLine("Paragraph ${ch}.${i}: $t1 $t2")
                [void]$sb.AppendLine('')
            }
        }
        [System.IO.File]::WriteAllText($p, $sb.ToString(), $utf8NoBom) # native-guard: portable tester-PC load harness without FileDO
        $files['md'] = $p
    }

    if ($EnabledFormats -contains 'html') {
        $p = Join-Path $TargetDir 'sample.html'
        $sb = New-Object System.Text.StringBuilder(3400000)
        [void]$sb.AppendLine('<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>Heavy Load Test HTML</title></head><body>')
        [void]$sb.AppendLine('<h1>Heavy Load Test Book (HTML)</h1>')
        for ($ch = 1; $ch -le 40; $ch++) {
            [void]$sb.AppendLine("<section id=`"ch$ch`"><h2>Chapter $ch</h2><ul><li>Item ${ch}.A</li><li>Item ${ch}.B</li></ul>")
            for ($i = 1; $i -le 170; $i++) {
                $t1 = $pool[($ch + $i) % $pool.Count]
                $t2 = $pool[($ch + $i + 1) % $pool.Count]
                [void]$sb.AppendLine("<p><strong>[${ch}.${i}]</strong> $t1 <em>$t2</em></p>")
            }
            [void]$sb.AppendLine('</section>')
        }
        [void]$sb.AppendLine('</body></html>')
        [System.IO.File]::WriteAllText($p, $sb.ToString(), $utf8NoBom) # native-guard: portable tester-PC load harness without FileDO
        $files['html'] = $p
    }

    if ($EnabledFormats -contains 'rtf') {
        $p = Join-Path $TargetDir 'sample.rtf'
        $sb = New-Object System.Text.StringBuilder(3200000)
        [void]$sb.Append('{\rtf1\ansi\deff0 {\fonttbl {\f0 Arial;}}\f0\fs24 {\b Heavy Load Test RTF Document}\par ')
        for ($ch = 1; $ch -le 40; $ch++) {
            [void]$sb.Append("{\b Chapter $ch}\par ")
            for ($i = 1; $i -le 175; $i++) {
                $t1 = $pool[($ch + $i) % $pool.Count]
                $t2 = $pool[($ch + $i + 2) % $pool.Count]
                [void]$sb.Append("[${ch}.${i}] $t1 $t2\par ")
            }
        }
        [void]$sb.Append('}')
        [System.IO.File]::WriteAllText($p, $sb.ToString(), [System.Text.Encoding]::ASCII) # native-guard: portable tester-PC load harness without FileDO
        $files['rtf'] = $p
    }

    if ($EnabledFormats -contains 'fb2') {
        $p = Join-Path $TargetDir 'sample.fb2'
        $sb = New-Object System.Text.StringBuilder(4200000)
        [void]$sb.AppendLine('<?xml version="1.0" encoding="utf-8"?>')
        [void]$sb.AppendLine('<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink">')
        [void]$sb.AppendLine('  <description><title-info><genre>sci_fi</genre><author><first-name>Heavy</first-name><last-name>Tester</last-name></author><book-title>Heavy Load Test FB2</book-title><lang>en</lang></title-info></description>')
        [void]$sb.AppendLine('  <body>')
        for ($ch = 1; $ch -le 30; $ch++) {
            [void]$sb.AppendLine("    <section><title><p>Chapter $ch</p></title>")
            if ($ch -le 4) {
                [void]$sb.AppendLine("      <image l:href=`"#fig0$ch.$imgExt`"/>")
            }
            for ($i = 1; $i -le 130; $i++) {
                $t1 = $pool[($ch + $i) % $pool.Count]
                $t2 = $pool[($ch + $i + 4) % $pool.Count]
                [void]$sb.AppendLine("      <p>[${ch}.${i}] $t1 $t2</p>")
            }
            [void]$sb.AppendLine('    </section>')
        }
        [void]$sb.AppendLine('  </body>')
        for ($imgIdx = 1; $imgIdx -le 4; $imgIdx++) {
            $b64 = [Convert]::ToBase64String($imageCache[$imgIdx - 1])
            [void]$sb.AppendLine("  <binary id=`"fig0$imgIdx.$imgExt`" content-type=`"$imgMime`">$b64</binary>")
        }
        [void]$sb.AppendLine('</FictionBook>')
        [System.IO.File]::WriteAllText($p, $sb.ToString(), $utf8NoBom) # native-guard: portable tester-PC load harness without FileDO
        $files['fb2'] = $p
    }

    if ($EnabledFormats -contains 'epub') {
        $p = Join-Path $TargetDir 'sample.epub'
        if (Test-Path -LiteralPath $p) { Remove-Item -LiteralPath $p -Force } # native-guard: portable tester-PC load harness without FileDO
        $zip = [System.IO.Compression.ZipFile]::Open($p, [System.IO.Compression.ZipArchiveMode]::Create) # native-guard: portable tester-PC load harness without FileDO
        try {
            Write-ZipTextEntry $zip 'mimetype' 'application/epub+zip' ([System.IO.Compression.CompressionLevel]::NoCompression)
            Write-ZipTextEntry $zip 'META-INF/container.xml' '<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>'
            Write-ZipTextEntry $zip 'OEBPS/style.css' 'body { font-family: Georgia, serif; line-height: 1.5; } figure { margin: 1em 0; text-align: center; } img { max-width: 100%; height: auto; }'

            $manifestSb = New-Object System.Text.StringBuilder
            $spineSb = New-Object System.Text.StringBuilder
            $navSb = New-Object System.Text.StringBuilder
            [void]$manifestSb.AppendLine('    <item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>')
            [void]$manifestSb.AppendLine('    <item id="css" href="style.css" media-type="text/css"/>')

            for ($imgIdx = 1; $imgIdx -le 8; $imgIdx++) {
                $imgName = ('images/fig{0:D2}.{1}' -f $imgIdx, $imgExt)
                [void]$manifestSb.AppendLine("    <item id=`"img$imgIdx`" href=`"$imgName`" media-type=`"$imgMime`"/>")
                Write-ZipBinaryEntry $zip "OEBPS/$imgName" $imageCache[$imgIdx - 1] ([System.IO.Compression.CompressionLevel]::NoCompression)
            }

            $playOrder = 1
            for ($part = 1; $part -le 4; $part++) {
                $firstCh = ($part - 1) * 6 + 1
                $firstHref = ('ch{0:D2}.xhtml' -f $firstCh)
                [void]$navSb.AppendLine("    <navPoint id=`"part$part`" playOrder=`"$playOrder`"><navLabel><text>Part $part</text></navLabel><content src=`"$firstHref`"/>")
                $playOrder++

                for ($offset = 0; $offset -lt 6; $offset++) {
                    $ch = $firstCh + $offset
                    $href = ('ch{0:D2}.xhtml' -f $ch)
                    [void]$manifestSb.AppendLine("    <item id=`"ch$ch`" href=`"$href`" media-type=`"application/xhtml+xml`"/>")
                    [void]$spineSb.AppendLine("    <itemref idref=`"ch$ch`"/>")
                    [void]$navSb.AppendLine("      <navPoint id=`"np$ch`" playOrder=`"$playOrder`"><navLabel><text>Chapter $ch</text></navLabel><content src=`"$href`"/></navPoint>")
                    $playOrder++

                    $chSb = New-Object System.Text.StringBuilder(65536)
                    [void]$chSb.AppendLine('<?xml version="1.0" encoding="utf-8"?>')
                    [void]$chSb.AppendLine('<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Chapter ' + $ch + '</title><link rel="stylesheet" type="text/css" href="style.css"/></head><body>')
                    [void]$chSb.AppendLine("<h1>Part $part - Chapter $ch</h1>")
                    if ($ch % 3 -eq 1) {
                        $figNum = [int][Math]::Ceiling($ch / 3.0)
                        $figHref = ('images/fig{0:D2}.{1}' -f $figNum, $imgExt)
                        [void]$chSb.AppendLine("<figure><img src=`"$figHref`" alt=`"Illustration $figNum`"/><figcaption>Illustration $figNum</figcaption></figure>")
                    }
                    for ($i = 1; $i -le 120; $i++) {
                        $t1 = $pool[($ch + $i) % $pool.Count]
                        $t2 = $pool[($ch + $i + 2) % $pool.Count]
                        [void]$chSb.AppendLine("<p>[${ch}.${i}] $t1 $t2</p>")
                    }
                    [void]$chSb.AppendLine('</body></html>')
                    Write-ZipTextEntry $zip "OEBPS/$href" $chSb.ToString() ([System.IO.Compression.CompressionLevel]::Fastest)
                }

                [void]$navSb.AppendLine('    </navPoint>')
            }

            $opf = @"
<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" unique-identifier="uid" version="2.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>Heavy Load Test EPUB</dc:title>
    <dc:language>en</dc:language>
    <dc:identifier id="uid">load-test-heavy-001</dc:identifier>
  </metadata>
  <manifest>
$($manifestSb.ToString().TrimEnd())
  </manifest>
  <spine toc="ncx">
$($spineSb.ToString().TrimEnd())
  </spine>
</package>
"@
            $ncx = @"
<?xml version="1.0" encoding="utf-8"?>
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">
  <head><meta name="dtb:uid" content="load-test-heavy-001"/></head>
  <docTitle><text>Heavy Load Test EPUB</text></docTitle>
  <navMap>
$($navSb.ToString().TrimEnd())
  </navMap>
</ncx>
"@
            Write-ZipTextEntry $zip 'OEBPS/content.opf' $opf
            Write-ZipTextEntry $zip 'OEBPS/toc.ncx' $ncx
        } finally {
            $zip.Dispose()
        }
        $files['epub'] = $p
    }

    if ($EnabledFormats -contains 'cbz') {
        $p = Join-Path $TargetDir 'sample.cbz'
        if (Test-Path -LiteralPath $p) { Remove-Item -LiteralPath $p -Force } # native-guard: portable tester-PC load harness without FileDO
        $zip = [System.IO.Compression.ZipFile]::Open($p, [System.IO.Compression.ZipArchiveMode]::Create) # native-guard: portable tester-PC load harness without FileDO
        try {
            for ($page = 1; $page -le 12; $page++) {
                $entryName = ('{0:D3}.{1}' -f $page, $imgExt)
                Write-ZipBinaryEntry $zip $entryName $imageCache[$page - 1] ([System.IO.Compression.CompressionLevel]::NoCompression)
            }
        } finally {
            $zip.Dispose()
        }
        $files['cbz'] = $p
    }

    return $files
}

function Start-WorkerSlot {
    param(
        [int]$WorkerId,
        [int]$Iteration,
        [string]$Format,
        [string]$InputFile,
        [long]$InputBytes,
        [string]$WorkRoot,
        [string]$ExecutablePath
    )

    $iterOutDir = Join-Path $WorkRoot "iter_$Iteration"
    New-Item -ItemType Directory -Path $iterOutDir -Force | Out-Null

    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $ExecutablePath
    $psi.Arguments = "-force -noopen -notranslate -folder `"$iterOutDir`" `"$InputFile`""
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.CreateNoWindow = $true

    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $proc = [System.Diagnostics.Process]::Start($psi)
    $stdoutTask = $proc.StandardOutput.ReadToEndAsync()
    $stderrTask = $proc.StandardError.ReadToEndAsync()

    return @{
        WorkerId   = $WorkerId
        Iteration  = $Iteration
        Format     = $Format
        InputBytes = $InputBytes
        IterOutDir = $iterOutDir
        Process    = $proc
        Stopwatch  = $sw
        StdoutTask = $stdoutTask
        StderrTask = $stderrTask
        PeakWs     = 0L
        PeakPriv   = 0L
    }
}

function Complete-WorkerSlot {
    param(
        [hashtable]$Slot,
        [switch]$PreserveOutput,
        [System.Collections.Generic.List[object]]$RecordsList,
        [string]$JsonlFile,
        [string]$CsvFile
    )

    $proc = $Slot.Process
    $sw = $Slot.Stopwatch
    $proc.WaitForExit()
    $sw.Stop()

    $peakWs = [long]$Slot.PeakWs
    $peakPriv = [long]$Slot.PeakPriv
    try {
        if ($proc.PeakWorkingSet64 -gt $peakWs) { $peakWs = $proc.PeakWorkingSet64 }
    } catch {}
    $cpuMs = 0.0
    try { $cpuMs = [Math]::Round($proc.TotalProcessorTime.TotalMilliseconds, 2) } catch {}
    $exitCode = $proc.ExitCode

    $stderr = ''
    try {
        if ($null -ne $Slot.StdoutTask) { [void]$Slot.StdoutTask.Wait(5000) }
        if ($null -ne $Slot.StderrTask) {
            if ($Slot.StderrTask.Wait(5000)) {
                $stderr = [string]$Slot.StderrTask.Result
            }
        }
    } catch {}
    $proc.Dispose()

    $outBytes = 0L
    $iterOutDir = $Slot.IterOutDir
    if (Test-Path -LiteralPath $iterOutDir) { # native-guard: portable tester-PC load harness without FileDO
        $iterFiles = @(Get-ChildItem -LiteralPath $iterOutDir -Recurse -File -ErrorAction SilentlyContinue) # native-guard: portable tester-PC load harness without FileDO
        if ($iterFiles.Count -gt 0) {
            $outBytes = [long]($iterFiles | Measure-Object -Property Length -Sum).Sum
        }
    }

    if (-not $PreserveOutput) {
        Remove-Item -LiteralPath $iterOutDir -Recurse -Force -ErrorAction SilentlyContinue # native-guard: portable tester-PC load harness without FileDO
    }

    $peakWsMb = [Math]::Round($peakWs / 1MB, 2)
    $privMb = [Math]::Round($peakPriv / 1MB, 2)
    $durMs = [Math]::Round($sw.Elapsed.TotalMilliseconds, 2)
    $ts = (Get-Date).ToString('o')
    $iteration = $Slot.Iteration
    $fmt = $Slot.Format
    $inputBytes = $Slot.InputBytes
    $workerId = $Slot.WorkerId

    $rec = [PSCustomObject]@{
        timestamp    = $ts
        iteration    = $iteration
        worker_id    = $workerId
        format       = $fmt
        exit_code    = $exitCode
        duration_ms  = $durMs
        peak_ws_mb   = $peakWsMb
        private_mb   = $privMb
        cpu_ms       = $cpuMs
        input_bytes  = $inputBytes
        output_bytes = $outBytes
        error        = if ($exitCode -ne 0) { $stderr.Trim() } else { '' }
    }
    $RecordsList.Add($rec)
    ($rec | ConvertTo-Json -Compress) | Add-Content -LiteralPath $JsonlFile -Encoding UTF8 # native-guard: portable tester-PC load harness without FileDO
    "$ts,$iteration,$fmt,$exitCode,$durMs,$peakWsMb,$privMb,$cpuMs,$inputBytes,$outBytes,$workerId" | Add-Content -LiteralPath $CsvFile -Encoding UTF8 # native-guard: portable tester-PC load harness without FileDO

    if ($exitCode -ne 0) {
        Write-Log "Iter $iteration [W$workerId] ($fmt) FAILED exit=$exitCode dur=${durMs}ms mem=${peakWsMb}MB: $($rec.error)" 'ERROR'
    } elseif ($iteration % 25 -eq 0 -or $iteration -le 5) {
        Write-Log "Iter $iteration [W$workerId] ($fmt) OK dur=${durMs}ms peakMem=${peakWsMb}MB out=${outBytes}B"
    }
}

# Normalize -Formats so both PowerShell array syntax and CLI comma-separated values work.
$Formats = @(
    $Formats |
        ForEach-Object { $_ -split '[,;\s]+' } |
        ForEach-Object { $_.Trim().ToLowerInvariant() } |
        Where-Object { $_ -ne '' } |
        Select-Object -Unique
)

# Resolve duration
$totalMinutes = if ($DurationMinutes -gt 0) { $DurationMinutes } else { $Hours * 60.0 }
$endTime = (Get-Date).AddMinutes($totalMinutes)

Write-Log "Starting load test: ExePath=$ExePath, Profile=$Profile, Workers=$Workers, CooldownMs=$CooldownMs, DurationMinutes=$([Math]::Round($totalMinutes, 2)), MaxIterations=$MaxIterations, Formats=$($Formats -join ',')"
$corpusSw = [System.Diagnostics.Stopwatch]::StartNew()
$corpus = New-SyntheticCorpus -TargetDir $corpusDir -EnabledFormats $Formats -CorpusProfile $Profile
$corpusSw.Stop()
if ($corpus.Count -eq 0) {
    throw "No formats enabled or generated."
}

$formatKeys = @($corpus.Keys | Sort-Object)
$corpusBytes = @{}
foreach ($fmt in $formatKeys) {
    $corpusBytes[$fmt] = (Get-Item -LiteralPath $corpus[$fmt]).Length # native-guard: portable tester-PC load harness without FileDO
}
$corpusSummaryText = ($formatKeys | ForEach-Object { "${_}=$([Math]::Round($corpusBytes[$_] / 1KB, 1))KB" }) -join ', '
Write-Log "Generated $Profile corpus in $($corpusSw.ElapsedMilliseconds)ms: $corpusSummaryText"

"timestamp,iteration,format,exit_code,duration_ms,peak_ws_mb,private_mb,cpu_ms,input_bytes,output_bytes,worker_id" | Set-Content -LiteralPath $csvPath -Encoding UTF8 # native-guard: portable tester-PC load harness without FileDO

$records = New-Object System.Collections.Generic.List[object]
$dispatched = 0
$startTime = Get-Date

$slots = @()
for ($w = 1; $w -le $Workers; $w++) {
    $slots += @{
        WorkerId = $w
        Active   = $null
        ReadyAt  = $startTime
    }
}

try {
    while ($true) {
        $now = Get-Date
        $canDispatch = ($now -lt $endTime) -and ($MaxIterations -le 0 -or $dispatched -lt $MaxIterations)

        if ($canDispatch) {
            foreach ($slot in $slots) {
                if ($null -ne $slot.Active) { continue }
                if ($now -lt $slot.ReadyAt) { continue }
                if ((Get-Date) -ge $endTime) { break }
                if ($MaxIterations -gt 0 -and $dispatched -ge $MaxIterations) { break }

                $dispatched++
                $fmt = $formatKeys[($dispatched - 1) % $formatKeys.Count]
                $slot.Active = Start-WorkerSlot `
                    -WorkerId $slot.WorkerId `
                    -Iteration $dispatched `
                    -Format $fmt `
                    -InputFile $corpus[$fmt] `
                    -InputBytes $corpusBytes[$fmt] `
                    -WorkRoot $workDir `
                    -ExecutablePath $ExePath
            }
        }

        $activeCount = 0
        $completedAny = $false
        foreach ($slot in $slots) {
            $active = $slot.Active
            if ($null -eq $active) { continue }
            $proc = $active.Process
            if (-not $proc.HasExited) {
                try {
                    $proc.Refresh()
                    if ($proc.PeakWorkingSet64 -gt $active.PeakWs) { $active.PeakWs = $proc.PeakWorkingSet64 }
                    if ($proc.WorkingSet64 -gt $active.PeakWs) { $active.PeakWs = $proc.WorkingSet64 }
                    if ($proc.PrivateMemorySize64 -gt $active.PeakPriv) { $active.PeakPriv = $proc.PrivateMemorySize64 }
                } catch {
                    # Process may exit between HasExited check and Refresh
                }
            }

            if ($proc.HasExited) {
                Complete-WorkerSlot `
                    -Slot $active `
                    -PreserveOutput:$KeepOutput `
                    -RecordsList $records `
                    -JsonlFile $jsonlPath `
                    -CsvFile $csvPath
                $slot.Active = $null
                $slot.ReadyAt = if ($CooldownMs -gt 0) { (Get-Date).AddMilliseconds($CooldownMs) } else { Get-Date }
                $completedAny = $true
            } else {
                $activeCount++
            }
        }

        $moreWork = ((Get-Date) -lt $endTime) -and ($MaxIterations -le 0 -or $dispatched -lt $MaxIterations)
        if ($activeCount -eq 0 -and -not $moreWork) {
            break
        }

        if (-not $completedAny) {
            Start-Sleep -Milliseconds 10
        }
    }
} finally {
    foreach ($slot in $slots) {
        if ($null -ne $slot.Active -and $null -ne $slot.Active.Process) {
            try {
                if (-not $slot.Active.Process.HasExited) {
                    $slot.Active.Process.Kill()
                }
            } catch {}
            try { $slot.Active.Process.Dispose() } catch {}
            $slot.Active = $null
        }
    }
}

$totalElapsedSec = [Math]::Round(((Get-Date) - $startTime).TotalSeconds, 2)
$orderedRecords = @($records | Sort-Object -Property iteration)
$errorCount = @($orderedRecords | Where-Object { $_.exit_code -ne 0 }).Count
$throughputPerSec = if ($totalElapsedSec -gt 0) { [Math]::Round($orderedRecords.Count / $totalElapsedSec, 2) } else { 0.0 }

$outlierMode = if ($OutlierThresholdMs -gt 0) {
    'fixed_ms'
} elseif ($OutlierMultiplier -gt 0) {
    'multiplier'
} else {
    'disabled'
}

# Compute per-format stats and self-run outliers
$perFormat = [ordered]@{}
$selfOutliers = New-Object System.Collections.Generic.List[object]
$selfOutlierCounts = [ordered]@{}

foreach ($fmt in $formatKeys) {
    $rows = @($orderedRecords | Where-Object { $_.format -eq $fmt })
    if ($rows.Count -eq 0) { continue }
    $durs = [double[]]@($rows | ForEach-Object { [double]$_.duration_ms })
    $mems = [double[]]@($rows | ForEach-Object { [double]$_.peak_ws_mb })
    $sortedDurs = @($durs | Sort-Object)
    $p50 = [Math]::Round((Get-Percentile -Values $durs -Percentile 50), 2)
    $p95 = [Math]::Round((Get-Percentile -Values $durs -Percentile 95), 2)
    $p99 = [Math]::Round((Get-Percentile -Values $durs -Percentile 99), 2)
    $maxMs = [Math]::Round($sortedDurs[$sortedDurs.Count - 1], 2)
    $nextSlowestMs = if ($sortedDurs.Count -ge 2) { [Math]::Round($sortedDurs[$sortedDurs.Count - 2], 2) } else { $maxMs }

    $thresholdMs = 0.0
    if ($outlierMode -eq 'fixed_ms') {
        $thresholdMs = [Math]::Round($OutlierThresholdMs, 2)
    } elseif ($outlierMode -eq 'multiplier' -and $rows.Count -ge 3) {
        $thresholdMs = [Math]::Round($p50 * $OutlierMultiplier, 2)
    }

    $fmtOutlierCount = 0
    if ($thresholdMs -gt 0) {
        foreach ($row in $rows) {
            if ([double]$row.duration_ms -gt $thresholdMs) {
                $fmtOutlierCount++
                $refVal = if ($outlierMode -eq 'fixed_ms') { $thresholdMs } elseif ($p50 -gt 0) { $p50 } else { $thresholdMs }
                $ratio = if ($refVal -gt 0) { [Math]::Round([double]$row.duration_ms / $refVal, 2) } else { 0.0 }
                $selfOutliers.Add([PSCustomObject]@{
                    iteration    = $row.iteration
                    worker_id    = $row.worker_id
                    format       = $fmt
                    duration_ms  = $row.duration_ms
                    threshold_ms = $thresholdMs
                    ratio        = $ratio
                    peak_ws_mb   = $row.peak_ws_mb
                    exit_code    = $row.exit_code
                    timestamp    = $row.timestamp
                })
            }
        }
    }
    $selfOutlierCounts[$fmt] = $fmtOutlierCount

    $perFormat[$fmt] = [PSCustomObject]@{
        count                = $rows.Count
        errors               = @($rows | Where-Object { $_.exit_code -ne 0 }).Count
        input_bytes          = $corpusBytes[$fmt]
        min_ms               = [Math]::Round($sortedDurs[0], 2)
        p50_ms               = $p50
        avg_ms               = [Math]::Round(($durs | Measure-Object -Average).Average, 2)
        p95_ms               = $p95
        p99_ms               = $p99
        next_slowest_ms      = $nextSlowestMs
        max_ms               = $maxMs
        avg_peak_ws_mb       = [Math]::Round(($mems | Measure-Object -Average).Average, 2)
        max_peak_ws_mb       = [Math]::Round(($mems | Measure-Object -Maximum).Maximum, 2)
        outlier_threshold_ms = $thresholdMs
        outlier_count        = $fmtOutlierCount
    }
}

$topSelfOutliers = @($selfOutliers | Sort-Object -Property duration_ms -Descending | Select-Object -First $MaxOutliers)

# Trend: first quarter vs last quarter (ordered chronologically by iteration)
if ($orderedRecords.Count -gt 0) {
    $qSize = [Math]::Max(1, [int][Math]::Floor($orderedRecords.Count / 4))
    $firstQ = @($orderedRecords | Select-Object -First $qSize)
    $lastQ = @($orderedRecords | Select-Object -Last $qSize)
    $firstAvgMs = [Math]::Round(($firstQ | Measure-Object -Property duration_ms -Average).Average, 2)
    $lastAvgMs = [Math]::Round(($lastQ | Measure-Object -Property duration_ms -Average).Average, 2)
    $firstAvgMem = [Math]::Round(($firstQ | Measure-Object -Property peak_ws_mb -Average).Average, 2)
    $lastAvgMem = [Math]::Round(($lastQ | Measure-Object -Property peak_ws_mb -Average).Average, 2)
} else {
    $qSize = 0
    $firstAvgMs = 0.0
    $lastAvgMs = 0.0
    $firstAvgMem = 0.0
    $lastAvgMem = 0.0
}

# Optional baseline comparison and baseline outlier detection
$baselineComparison = $null
if (-not [string]::IsNullOrWhiteSpace($Baseline)) {
    if (-not (Test-Path -LiteralPath $Baseline)) { # native-guard: portable tester-PC load harness without FileDO
        Write-Log "Baseline file not found, skipping comparison: $Baseline" 'WARN'
    } else {
        $base = Get-Content -LiteralPath $Baseline -Raw | ConvertFrom-Json # native-guard: portable tester-PC load harness without FileDO
        $baseProfile = [string](Get-OptionalProperty $base 'profile' 'standard')
        $baseWorkers = [int](Get-OptionalProperty $base 'workers' 1)
        $basePerFormat = Get-OptionalProperty $base 'per_format' $null

        $cmpFormats = [ordered]@{}
        $baseOutliers = New-Object System.Collections.Generic.List[object]

        foreach ($fmt in $perFormat.Keys) {
            $cur = $perFormat[$fmt]
            $bFmt = Get-OptionalProperty $basePerFormat $fmt $null
            if ($null -eq $bFmt) { continue }

            $bAvg = [double](Get-OptionalProperty $bFmt 'avg_ms' 0.0)
            $bP95 = [double](Get-OptionalProperty $bFmt 'p95_ms' 0.0)
            $bMax = [double](Get-OptionalProperty $bFmt 'max_ms' 0.0)
            $bMaxWs = [double](Get-OptionalProperty $bFmt 'max_peak_ws_mb' 0.0)

            $baseThresh = 0.0
            if ($outlierMode -eq 'fixed_ms') {
                $baseThresh = [Math]::Round($OutlierThresholdMs, 2)
            } elseif ($outlierMode -eq 'multiplier') {
                $baseRef = if ($bP95 -gt 0) { $bP95 } else { $bAvg }
                if ($baseRef -gt 0) {
                    $baseThresh = [Math]::Round($baseRef * $OutlierMultiplier, 2)
                }
            }

            $fmtBaseOutlierCount = 0
            if ($baseThresh -gt 0) {
                $fmtRows = @($orderedRecords | Where-Object { $_.format -eq $fmt })
                foreach ($row in $fmtRows) {
                    if ([double]$row.duration_ms -gt $baseThresh) {
                        $fmtBaseOutlierCount++
                        $refVal = if ($outlierMode -eq 'fixed_ms') { $baseThresh } elseif ($bP95 -gt 0) { $bP95 } else { $bAvg }
                        $ratio = if ($refVal -gt 0) { [Math]::Round([double]$row.duration_ms / $refVal, 2) } else { 0.0 }
                        $baseOutliers.Add([PSCustomObject]@{
                            iteration             = $row.iteration
                            worker_id             = $row.worker_id
                            format                = $fmt
                            duration_ms           = $row.duration_ms
                            baseline_threshold_ms = $baseThresh
                            ratio                 = $ratio
                            peak_ws_mb            = $row.peak_ws_mb
                            exit_code             = $row.exit_code
                            timestamp             = $row.timestamp
                        })
                    }
                }
            }

            $cmpFormats[$fmt] = [PSCustomObject]@{
                base_avg_ms           = $bAvg
                new_avg_ms            = $cur.avg_ms
                delta_avg_ms          = [Math]::Round($cur.avg_ms - $bAvg, 2)
                base_p95_ms           = $bP95
                new_p95_ms            = $cur.p95_ms
                delta_p95_ms          = [Math]::Round($cur.p95_ms - $bP95, 2)
                base_max_ms           = $bMax
                new_max_ms            = $cur.max_ms
                base_max_ws_mb        = $bMaxWs
                new_max_ws_mb         = $cur.max_peak_ws_mb
                baseline_threshold_ms = $baseThresh
                baseline_outliers     = $fmtBaseOutlierCount
            }
        }

        $topBaseOutliers = @($baseOutliers | Sort-Object -Property duration_ms -Descending | Select-Object -First $MaxOutliers)
        $baselineComparison = [PSCustomObject]@{
            baseline_path       = $Baseline
            baseline_profile    = $baseProfile
            baseline_workers    = $baseWorkers
            profile_mismatch    = ($baseProfile -ne $Profile)
            workers_mismatch    = ($baseWorkers -ne $Workers)
            total_outliers      = $baseOutliers.Count
            per_format          = $cmpFormats
            top_outliers        = $topBaseOutliers
        }
    }
}

$exeVersion = ''
try { $exeVersion = (Get-Item -LiteralPath $ExePath).VersionInfo.ProductVersion } catch {} # native-guard: portable tester-PC load harness without FileDO
$osInfo = [System.Environment]::OSVersion.VersionString

$summaryHash = [ordered]@{
    generated_at            = (Get-Date).ToString('o')
    exe_path                = $ExePath
    exe_version             = $exeVersion
    os                      = $osInfo
    machine_name            = $env:COMPUTERNAME
    cpu_cores               = [Environment]::ProcessorCount
    profile                 = $Profile
    workers                 = $Workers
    cooldown_ms             = $CooldownMs
    duration_sec            = $totalElapsedSec
    total_iterations        = $orderedRecords.Count
    throughput_iters_per_sec = $throughputPerSec
    error_count             = $errorCount
    trend                   = [PSCustomObject]@{
        quarter_size      = $qSize
        first_q_avg_ms    = $firstAvgMs
        last_q_avg_ms     = $lastAvgMs
        first_q_avg_ws_mb = $firstAvgMem
        last_q_avg_ws_mb  = $lastAvgMem
    }
    per_format              = $perFormat
    outliers                = [PSCustomObject]@{
        mode               = $outlierMode
        multiplier         = $OutlierMultiplier
        fixed_threshold_ms = $OutlierThresholdMs
        total_count        = $selfOutliers.Count
        per_format_counts  = $selfOutlierCounts
        top                = $topSelfOutliers
    }
}
if ($null -ne $baselineComparison) {
    $summaryHash['baseline_comparison'] = $baselineComparison
}
$summary = [PSCustomObject]$summaryHash

$summary | ConvertTo-Json -Depth 7 | Set-Content -LiteralPath $summaryPath -Encoding UTF8 # native-guard: portable tester-PC load harness without FileDO

# Build Markdown report
$md = New-Object System.Text.StringBuilder
[void]$md.AppendLine("# Load Test Report ($runStamp)")
[void]$md.AppendLine('')
[void]$md.AppendLine("- **Machine:** $($summary.machine_name) ($($summary.cpu_cores) cores, $($summary.os))")
[void]$md.AppendLine("- **Executable:** ``$ExePath`` (version: ``$exeVersion``)")
[void]$md.AppendLine("- **Profile:** ``$Profile`` | **Workers:** $Workers | **Cooldown:** ${CooldownMs} ms")
[void]$md.AppendLine("- **Duration:** $($summary.duration_sec) s | **Iterations:** $($summary.total_iterations) ($throughputPerSec iters/s) | **Errors:** $($summary.error_count)")
[void]$md.AppendLine('')
[void]$md.AppendLine('## Per-Format Summary')
[void]$md.AppendLine('')
[void]$md.AppendLine('| Format | Input (KB) | Count | Errors | Min (ms) | P50 (ms) | Avg (ms) | P95 (ms) | P99 (ms) | Max (ms) | Outliers | Avg Peak WS (MB) | Max Peak WS (MB) |')
[void]$md.AppendLine('| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |')
foreach ($fmt in $perFormat.Keys) {
    $s = $perFormat[$fmt]
    $inKb = [Math]::Round($s.input_bytes / 1KB, 1)
    [void]$md.AppendLine("| $fmt | $inKb | $($s.count) | $($s.errors) | $($s.min_ms) | $($s.p50_ms) | $($s.avg_ms) | $($s.p95_ms) | $($s.p99_ms) | $($s.max_ms) | $($s.outlier_count) | $($s.avg_peak_ws_mb) | $($s.max_peak_ws_mb) |")
}
[void]$md.AppendLine('')
[void]$md.AppendLine("## Degradation / Leak Trend (First Quarter vs Last Quarter, n=$qSize)")
[void]$md.AppendLine('')
[void]$md.AppendLine("- **Avg Duration:** $firstAvgMs ms -> $lastAvgMs ms")
[void]$md.AppendLine("- **Avg Peak Working Set:** $firstAvgMem MB -> $lastAvgMem MB")

[void]$md.AppendLine('')
[void]$md.AppendLine('## Latency Outliers (Current Run)')
[void]$md.AppendLine('')
if ($outlierMode -eq 'disabled') {
    [void]$md.AppendLine('- Outlier detection disabled (`-OutlierMultiplier 0 -OutlierThresholdMs 0`).')
} elseif ($selfOutliers.Count -eq 0) {
    $ruleDesc = if ($outlierMode -eq 'fixed_ms') { "fixed > ${OutlierThresholdMs} ms" } else { "> ${OutlierMultiplier}x format P50 (min 3 samples/format)" }
    [void]$md.AppendLine("- No latency outliers detected ($ruleDesc).")
} else {
    $ruleDesc = if ($outlierMode -eq 'fixed_ms') { "fixed > ${OutlierThresholdMs} ms" } else { "> ${OutlierMultiplier}x format P50" }
    [void]$md.AppendLine("- **Detected:** $($selfOutliers.Count) outlier(s) ($ruleDesc; showing top $($topSelfOutliers.Count))")
    [void]$md.AppendLine('')
    [void]$md.AppendLine('| Iter | Worker | Format | Duration (ms) | Threshold (ms) | Ratio | Peak WS (MB) | Exit | Timestamp |')
    [void]$md.AppendLine('| ---: | ---: | --- | ---: | ---: | ---: | ---: | ---: | --- |')
    foreach ($o in $topSelfOutliers) {
        [void]$md.AppendLine("| $($o.iteration) | $($o.worker_id) | $($o.format) | $($o.duration_ms) | $($o.threshold_ms) | $($o.ratio)x | $($o.peak_ws_mb) | $($o.exit_code) | $($o.timestamp) |")
    }
}

if ($null -ne $baselineComparison) {
    [void]$md.AppendLine('')
    [void]$md.AppendLine("## Baseline Comparison (``$Baseline``)")
    [void]$md.AppendLine('')
    if ($baselineComparison.profile_mismatch -or $baselineComparison.workers_mismatch) {
        [void]$md.AppendLine("- **Warning:** Baseline ran with profile ``$($baselineComparison.baseline_profile)`` / workers ``$($baselineComparison.baseline_workers)``; current run used profile ``$Profile`` / workers ``$Workers``.")
        [void]$md.AppendLine('')
    }
    [void]$md.AppendLine('| Format | Base Avg (ms) | New Avg (ms) | Delta (ms) | Base P95 (ms) | New P95 (ms) | Base Max (ms) | New Max (ms) | Base Max WS (MB) | New Max WS (MB) | Baseline Outliers |')
    [void]$md.AppendLine('| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |')
    foreach ($fmt in $baselineComparison.per_format.Keys) {
        $c = $baselineComparison.per_format[$fmt]
        [void]$md.AppendLine("| $fmt | $($c.base_avg_ms) | $($c.new_avg_ms) | $($c.delta_avg_ms) | $($c.base_p95_ms) | $($c.new_p95_ms) | $($c.base_max_ms) | $($c.new_max_ms) | $($c.base_max_ws_mb) | $($c.new_max_ws_mb) | $($c.baseline_outliers) |")
    }
    if ($outlierMode -ne 'disabled') {
        $bRuleDesc = if ($outlierMode -eq 'fixed_ms') { "fixed > ${OutlierThresholdMs} ms" } else { "> ${OutlierMultiplier}x baseline format P95" }
        [void]$md.AppendLine('')
        if ($baselineComparison.total_outliers -eq 0) {
            [void]$md.AppendLine("- **Baseline Outliers:** 0 ($bRuleDesc).")
        } else {
            [void]$md.AppendLine("- **Baseline Outliers:** $($baselineComparison.total_outliers) ($bRuleDesc; showing top $($baselineComparison.top_outliers.Count))")
            [void]$md.AppendLine('')
            [void]$md.AppendLine('| Iter | Worker | Format | Duration (ms) | Base Threshold (ms) | Ratio | Peak WS (MB) | Exit | Timestamp |')
            [void]$md.AppendLine('| ---: | ---: | --- | ---: | ---: | ---: | ---: | ---: | --- |')
            foreach ($o in $baselineComparison.top_outliers) {
                [void]$md.AppendLine("| $($o.iteration) | $($o.worker_id) | $($o.format) | $($o.duration_ms) | $($o.baseline_threshold_ms) | $($o.ratio)x | $($o.peak_ws_mb) | $($o.exit_code) | $($o.timestamp) |")
            }
        }
    }
}

$errors = @($orderedRecords | Where-Object { $_.exit_code -ne 0 })
if ($errors.Count -gt 0) {
    [void]$md.AppendLine('')
    [void]$md.AppendLine('## Errors (first 20)')
    [void]$md.AppendLine('')
    foreach ($err in ($errors | Select-Object -First 20)) {
        [void]$md.AppendLine("- Iter $($err.iteration) [W$($err.worker_id)] ($($err.format)): exit=$($err.exit_code) - $($err.error)")
    }
}

$md.ToString() | Set-Content -LiteralPath $reportPath -Encoding UTF8 # native-guard: portable tester-PC load harness without FileDO
Write-Log "Load test finished. Report: $reportPath | Summary: $summaryPath"
