<#
.SYNOPSIS
  Compose the Chrome Web Store small promotional tile (440x280, 24-bit no-alpha PNG): the product mark, the store name and key labels.
.DESCRIPTION
  The store shows the tile small, so it carries only what reads at half size: no screenshot and no small text.
  The name is the one the store item has, not the program's technical name.
.EXAMPLE
  pwsh -NoProfile -File scripts/store/make-chrome-promo.ps1
#>
param([string]$Output = (Join-Path $PSScriptRoot '../../extension/store/chrome-promo-small.png'))
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName PresentationCore, PresentationFramework, WindowsBase

function Read-Image([string]$Path) {
    $image = [Windows.Media.Imaging.BitmapImage]::new()
    $image.BeginInit()
    $image.CacheOption = [Windows.Media.Imaging.BitmapCacheOption]::OnLoad
    $image.UriSource = [Uri]::new([IO.Path]::GetFullPath($Path))
    $image.EndInit()
    $image.Freeze()
    return $image
}

function New-Text([string]$Value, [double]$Size, [Windows.Media.Brush]$Brush) {
    $typeface = [Windows.Media.Typeface]::new([Windows.Media.FontFamily]::new('Segoe UI'), [Windows.FontStyles]::Normal, [Windows.FontWeights]::Bold, [Windows.FontStretches]::Normal)
    return [Windows.Media.FormattedText]::new($Value, [Globalization.CultureInfo]::InvariantCulture, [Windows.FlowDirection]::LeftToRight, $typeface, $Size, $Brush, 1.0)
}

$width = 440; $height = 280; $margin = 26
$mark = Read-Image (Join-Path $PSScriptRoot '../../assets/identity/out/social-mark-280.png')
$ink = [Windows.Media.SolidColorBrush]::new([Windows.Media.Color]::FromRgb(0x12, 0x1F, 0x5C))
$ground = [Windows.Media.LinearGradientBrush]::new([Windows.Media.Color]::FromRgb(0x2F, 0x6B, 0xE8), [Windows.Media.Color]::FromRgb(0x16, 0x2C, 0x86), 60)

$visual = [Windows.Media.DrawingVisual]::new()
[Windows.Media.RenderOptions]::SetBitmapScalingMode($visual, [Windows.Media.BitmapScalingMode]::HighQuality)
$ctx = $visual.RenderOpen()
$ctx.DrawRectangle($ground, $null, [Windows.Rect]::new(0, 0, $width, $height))
$ctx.DrawImage($mark, [Windows.Rect]::new($margin, 30, 124, 124))

# The name in two lines, beside the mark and centred on it.
$nameX = $margin + 124 + 20
$lines = 'Document', 'Page Translator' | ForEach-Object { New-Text $_ 33 ([Windows.Media.Brushes]::White) }
$nameWidth = ($lines | ForEach-Object { $_.Width } | Measure-Object -Maximum).Maximum
if ($nameX + $nameWidth -gt $width - 14) { throw "the name is $nameWidth px wide and leaves the tile" }
$step = 42
$y = 30 + (124 - 2 * $step) / 2 - 2
foreach ($line in $lines) { $ctx.DrawText($line, [Windows.Point]::new($nameX, $y)); $y += $step }

# Yellow-Argon-safe labels, as equal chips over the full width (no format-list enumeration).
$formats = 'PDF', 'EPUB', 'OCR'
$gap = 12; $chipHeight = 54; $chipY = 192
$chipWidth = ($width - 2 * $margin - ($formats.Count - 1) * $gap) / $formats.Count
for ($i = 0; $i -lt $formats.Count; $i++) {
    $x = $margin + $i * ($chipWidth + $gap)
    $ctx.DrawRoundedRectangle([Windows.Media.Brushes]::White, $null, [Windows.Rect]::new($x, $chipY, $chipWidth, $chipHeight), 12, 12)
    $label = New-Text $formats[$i] 25 $ink
    $ctx.DrawText($label, [Windows.Point]::new($x + ($chipWidth - $label.Width) / 2, $chipY + ($chipHeight - $label.Height) / 2))
}
$ctx.Close()

$bitmap = [Windows.Media.Imaging.RenderTargetBitmap]::new($width, $height, 96, 96, [Windows.Media.PixelFormats]::Pbgra32)
$bitmap.Render($visual)
# Chrome Web Store requires a 24-bit PNG without alpha (IHDR colorType 2) or JPEG.
$rgb = [Windows.Media.Imaging.FormatConvertedBitmap]::new($bitmap, [Windows.Media.PixelFormats]::Bgr24, $null, 0)
$encoder = [Windows.Media.Imaging.PngBitmapEncoder]::new()
$encoder.Frames.Add([Windows.Media.Imaging.BitmapFrame]::Create($rgb))
# native-guard: the WPF PNG encoder writes the 24-bit promo image to a binary stream.
$stream = [IO.File]::Open([IO.Path]::GetFullPath($Output), [IO.FileMode]::Create, [IO.FileAccess]::Write)
try { $encoder.Save($stream) } finally { $stream.Dispose() }
Write-Host "Chrome promo tile written: $Output (${width}x${height})"
