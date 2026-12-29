<#
.SYNOPSIS
  Build a single universal Windows setup.exe (Inno Setup) that installs on both x86 and
  x64 Windows. Local and free: no gate, no commit, no push, no Store upload.

.DESCRIPTION
  The "copy setup.exe to any Windows PC" artifact. From the repo root it:
    1. Computes the version stamp (YY.MMDD.HHmm), same scheme as the other build scripts -
       or, with -Tag, takes it from the release tag and refuses a tree that is not that tag's.
    2. Builds CLI + GUI for amd64 AND 386 (pure Go, CGO off, icon + version embedded).
    3. Stages the payload under temp\installer-staging (x64\, x86\, tessdata\, icon, docs).
    4. Compiles publishing\installer\doc-html-translate.iss with ISCC -> dist\doc-html-translate-setup-<ver>.exe.

  The setup is per-user (installs to %LocalAppData%\Programs, no admin) and, on 64-bit
  Windows, deploys the x64 binaries; on 32-bit Windows, the x86 binaries. There is no
  trouble with x86 - the app is pure Go with CGO_ENABLED=0 and calls tesseract.exe as an
  external process, so GOARCH=386 cross-compiles with no changes.

  For the plain compile+deploy path use build.ps1; for the Store package use
  publishing\msix\build-msix.ps1; to publish use scripts\release.ps1.

.PARAMETER Tag
  Release build: the app tag (vYY.MMDD.HHmm) the installer is attached to. The version comes
  from the tag, and the build refuses to run unless HEAD is the tag's commit and the working
  tree is clean - and fails if the build itself leaves the tree dirty - so the setup.exe holds
  exactly the tree the GitHub Release was built from. Cannot be combined with -Stamp.

.PARAMETER Stamp
  Development build: override the version stamp (YY.MMDD.HHmm). Default: now. No tree check.

.PARAMETER KeepStaging
  Leave temp\installer-staging in place after the build (for inspection).

.EXAMPLE
  ./scripts/build-installer.ps1                      # development build, stamped now

.EXAMPLE
  ./scripts/build-installer.ps1 -Tag v26.0715.2003   # release build of the checked-out tag
#>
param(
    [string]$Tag,
    [string]$Stamp,
    [switch]$KeepStaging,
    [string]$FileDoArchive
)

$ErrorActionPreference = "Stop"
$RepoRoot = Split-Path -Parent $PSScriptRoot
. (Join-Path $PSScriptRoot "lib/filedo-cli.ps1")
Set-Location $RepoRoot

# ── ISCC (Inno Setup compiler) discovery ─────────────────────
function Get-Iscc {
    if ($env:DOCHT_ISCC -and (Test-FileDoPath -Path $env:DOCHT_ISCC)) { return $env:DOCHT_ISCC }
    $onPath = Get-FileDoCommandPath -Name 'ISCC.exe'
    if ($onPath) { return $onPath }
    $candidates = @(
        "$env:LocalAppData\Programs\Inno Setup 6\ISCC.exe",
        "C:\Program Files (x86)\Inno Setup 6\ISCC.exe",
        "C:\Program Files\Inno Setup 6\ISCC.exe"
    )
    foreach ($c in $candidates) { if (Test-FileDoPath -Path $c) { return $c } }
    throw "ISCC.exe (Inno Setup) not found. Install it: winget install JRSoftware.InnoSetup  (or set DOCHT_ISCC)."
}
$Iscc = Get-Iscc

if (-not (Get-FileDoCommandPath -Name 'go'))                        { throw "go not on PATH." }
. (Join-Path $PSScriptRoot "lib/goversioninfo.ps1")
. (Join-Path $PSScriptRoot "lib/gobuildtags.ps1")
. (Join-Path $PSScriptRoot "lib/release-ledger.ps1")

# ── release tree (ticket 37) ─────────────────────────────────
# -Tag: HEAD must be the tag's commit and nothing may be uncommitted, so the working tree the build
# reads is the tag's tree. Returns the version the tag names.
function Assert-ReleaseTree([string]$ReleaseTag) {
    if ($ReleaseTag -notmatch '^v\d{2}\.\d{4}\.\d{4}$') { throw "-Tag must look like vYY.MMDD.HHmm (e.g. v26.0715.2003)" }
    $want = & git rev-parse --verify --quiet "refs/tags/$ReleaseTag^{commit}"
    if ($LASTEXITCODE -ne 0 -or -not $want) { throw "Tag $ReleaseTag does not exist in this clone (git fetch --tags)" }
    $head = & git rev-parse HEAD
    if ($head -ne $want) { throw "HEAD $head is not the commit of $ReleaseTag ($want); check the tag out first: git switch --detach $ReleaseTag" }
    $dirty = @(& git status --porcelain)
    if ($dirty) { throw "The working tree has changes $ReleaseTag does not hold:`n$($dirty -join "`n")" }
    return $ReleaseTag.Substring(1)
}

if ($Tag) {
    if ($Stamp) { throw "-Tag and -Stamp are exclusive: a release build takes its version from the tag" }
    if ($FileDoArchive) { throw "-Tag and -FileDoArchive are exclusive: a release build must stage the published FileDO release" }
    $Stamp = Assert-ReleaseTree $Tag
}

# ── version stamp ────────────────────────────────────────────
if ($Stamp) {
    if ($Stamp -notmatch '^\d{2}\.\d{4}\.\d{4}$') { throw "-Stamp must look like YY.MMDD.HHmm (e.g. 26.0715.2003)" }
    $p = $Stamp.Split('.')
    $vMajor = [int]$p[0]; $vMinor = [int]$p[1].Substring(0,2); $vPatch = [int]$p[1].Substring(2,2); $vBuild = [int]$p[2]
} else {
    $now = Get-Date
    $vMajor = [int]$now.ToString('yy'); $vMinor = [int]$now.ToString('MM'); $vPatch = [int]$now.ToString('dd'); $vBuild = [int]$now.ToString('HHmm')
    $Stamp  = "{0}.{1:D2}{2:D2}.{3:D4}" -f $vMajor, $vMinor, $vPatch, $vBuild
}
Write-Host "Version: $Stamp" -ForegroundColor Cyan

# ── staging layout ───────────────────────────────────────────
$Staging = Join-Path $RepoRoot "temp\installer-staging"
$OutDir  = Join-Path $RepoRoot "dist"
Remove-FileDoItem -Path $Staging -Permanent -IgnoreErrors
New-FileDoDirectory -Path @($Staging, (Join-Path $Staging "x64"), (Join-Path $Staging "x86"), $OutDir)

# ── icon (shared) ────────────────────────────────────────────
$icon = Join-Path $Staging "doc-html-translate.ico"
./scripts/generate-icon.ps1 -Output $icon  # also redraws the committed favicons and verb/type ICOs

# ── build one exe (icon + version embedded) for a given arch ─
function New-VersionResourceFile([string]$TemplatePath, [string]$OutputPath, [string]$VersionString) {
    $json = Read-FileDoText -Path $TemplatePath | ConvertFrom-Json
    foreach ($fi in @($json.FixedFileInfo.FileVersion, $json.FixedFileInfo.ProductVersion)) {
        $fi.Major = $vMajor; $fi.Minor = $vMinor; $fi.Patch = $vPatch; $fi.Build = $vBuild
    }
    $json.StringFileInfo.FileVersion = $VersionString
    $json.StringFileInfo.ProductVersion = $VersionString
    Write-FileDoText -Path $OutputPath -Content (($json | ConvertTo-Json -Depth 10) + [Environment]::NewLine) -Replace
}

function Build-Exe([string]$CmdDir, [string]$OutExe, [string]$Arch, [string]$ExtraLdflags) {
    $vinfo = Join-Path (Join-Path $RepoRoot $CmdDir) "versioninfo.generated.json"
    New-VersionResourceFile (Join-Path (Join-Path $RepoRoot $CmdDir) "versioninfo.json") $vinfo $Stamp
    Push-Location (Join-Path $RepoRoot $CmdDir)
    try {
        # -64 emits an amd64 COFF resource, -64=false a 386 one. Always pass it explicitly: its default
        # follows the goversioninfo binary's own GOARCH, so on an amd64 host an omitted flag yields an amd64
        # resource and the 386 link fails with "resource.syso: unknown relocation type 3".
        $goverArgs = @("-64=false")
        if ($Arch -eq "amd64") { $goverArgs = @("-64") }
        Invoke-GoVersionInfo @goverArgs -o resource.syso versioninfo.generated.json
        $env:GOOS = "windows"; $env:GOARCH = $Arch; $env:CGO_ENABLED = "0"
        go build -trimpath -ldflags "-s -w -X main.Version=$Stamp $ExtraLdflags" -o $OutExe .
        if ($LASTEXITCODE -ne 0) { throw "go build failed for $CmdDir ($Arch)" }
    } finally {
        Remove-FileDoItem -Path @((Join-Path (Get-Location).Path "resource.syso"), $vinfo) -Permanent -IgnoreErrors
        Pop-Location
    }
    Write-Host "  built $Arch/$(Split-Path $OutExe -Leaf)" -ForegroundColor DarkGray
}

foreach ($arch in "amd64", "386") {
    $dest = if ($arch -eq "amd64") { Join-Path $Staging "x64" } else { Join-Path $Staging "x86" }
    Write-Host "== build $arch ==" -ForegroundColor Cyan
    Build-Exe "cmd/doc-html-translate" (Join-Path $dest "doc-html-translate.exe") $arch ""
    Build-Exe "cmd/doc-html-ui"        (Join-Path $dest "doc-html-ui.exe")        $arch "-H windowsgui"
}

# ── shared payload: tessdata (English), LICENSE, README, notices ──────
# Pinned and digest-verified, or the build stops: a setup.exe without it would break the listing's
# "English OCR data bundled" line.
. (Join-Path $PSScriptRoot "lib/tessdata.ps1")
Install-EngTessdata -DestDir $Staging
Copy-FileDoItem -Source (Join-Path $RepoRoot "LICENSE") -Destination $Staging -Replace -Permanent
Copy-FileDoItem -Source (Join-Path $RepoRoot "README.md") -Destination $Staging -Replace -Permanent
# third-party material inside the binaries (the Material Icons glyphs of the reader chrome and GUI)
Copy-FileDoItem -Source (Join-Path $RepoRoot "THIRD-PARTY-NOTICES.txt") -Destination $Staging -Replace -Permanent
# The carried FileDO, x64 only; its licence and notices join the staged notices file.
$stageArgs = @{ Dest = (Join-Path $Staging 'x64'); Notices = (Join-Path $Staging 'THIRD-PARTY-NOTICES.txt') }
if ($FileDoArchive) { $stageArgs['Archive'] = $FileDoArchive }
& (Join-Path $PSScriptRoot 'stage-filedo.ps1') @stageArgs

# ── compile the installer ────────────────────────────────────
$cliVersion = (Read-FileDoText -Path (Join-Path $RepoRoot 'internal/commands/cli-commands.json') | ConvertFrom-Json).cliVersion
if ($cliVersion -notmatch '^\d+\.\d+$') { throw 'The embedded command manifest must have a MAJOR.MINOR cliVersion.' }

Write-Host "== compile installer (ISCC) ==" -ForegroundColor Cyan
& $Iscc `
    "/DCliVersion=$cliVersion" `
    "/DAppVersion=$Stamp" `
    "/DStaging=$Staging" `
    "/DOutput=$OutDir" `
    (Join-Path $RepoRoot "publishing\installer\doc-html-translate.iss")
if ($LASTEXITCODE -ne 0) { throw "ISCC failed" }

if (-not $KeepStaging) { Remove-FileDoItem -Path $Staging -Permanent -IgnoreErrors }

# The icon step redraws committed files; a release build whose tree moved did not build the tag.
if ($Tag) {
    $after = @(& git status --porcelain)
    if ($after) { throw "The build left the tree dirty, so the installer is not $Tag's tree:`n$($after -join "`n")" }
}

$setup = Join-Path $OutDir "doc-html-translate-setup-$Stamp.exe"
Write-Host ""
Write-Host "Installer built: $setup" -ForegroundColor Green
Write-Host "Universal x86/x64, per-user (no admin). Copy it to any Windows PC and run." -ForegroundColor DarkGray
Write-Host "Local build - nothing committed, pushed, or published." -ForegroundColor DarkGray

$ledgerKind = if ($Tag) { 'release' } else { 'debug' }
Invoke-ReleaseLedgerBuild -Package 'app' -Flavor 'installer' -Kind $ledgerKind -Version $Stamp -Artifact $setup
