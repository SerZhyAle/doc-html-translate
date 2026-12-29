<#
.SYNOPSIS
  The check of an unattended pass (commands.compileCheck in .sza-profile.json, D2HTML-0379, D2HTML-0380).

.DESCRIPTION
  Compiles only the parts whose source files changed since their last green run, and runs the tests of
  the changed Go files (HARNESS-PROFILE rule 11, owner's word of 2026-12-22, Go only). It never packages.

    go         every package with its test files, for this host's GOOS/GOARCH. `go vet` with the single
               buildtag analyzer: type-checks everything without adding vet findings to the verdict.
               Then, for a changed x.go, the tests of x_test.go and x_<os>_test.go beside it; for a changed
               test file, its own tests. Never a whole package. With no list of green files yet, no tests.
    extension  `node --check` (syntax only) over every .js/.mjs of the extension edition, vendor,
               dist and node_modules excluded.

  State (written only for a green part: one hash per Go file, one hash for the extension) lives in
  temp/compile-check.state.json.
  The last line is the verdict (CHECK-VERDICT): exit 0 PASS, 1 FAIL, 2 COULD NOT VERIFY.

.PARAMETER All
  Compile every part whether or not its files changed. The chosen tests still follow the changed files.

.PARAMETER TestLimitSeconds
  Time for all the chosen tests together. Tests that do not finish are named and left to the release;
  they are not a failure.
#>
[CmdletBinding()]
param([switch]$All, [ValidateRange(5, 60)][int]$TestLimitSeconds = 60)

$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/lib/verdict.ps1"
. "$PSScriptRoot/lib/gobuildtags.ps1"
if (Test-Path -LiteralPath "$PSScriptRoot/lib/filedo-cli.ps1") { . "$PSScriptRoot/lib/filedo-cli.ps1" } # native-guard: loads the library itself

$root = Split-Path -Parent $PSScriptRoot
$statePath = Join-Path $root 'temp/compile-check.state.json'
$script:SourceHashes = @{}

function Test-RepoPath([string]$Path, [string]$PathType = 'Any') {
    if (Get-Command Test-FileDoPath -ErrorAction SilentlyContinue) { return (Test-FileDoPath -Path $Path -PathType $PathType) }
    return Test-Path -LiteralPath $Path -PathType $PathType # native-guard: fallback when the library is absent
}

function Get-SourceFiles([string[]]$Dirs, [string]$Pattern) {
    foreach ($d in $Dirs) {
        $dir = Join-Path $root $d
        if (-not (Test-RepoPath $dir)) { continue }
        $files = if (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) {
            # One hash call per tree; FileDO answers the same set and hashes as the native walk.
            if (Test-FileDoCliOperation 'hash') {
                $map = Get-FileDoDirSha256Map -Path $dir -Upper
                foreach ($k in $map.Keys) { $script:SourceHashes[$k] = $map[$k] }
            }
            Get-FileDoFiles -Path $dir
        } else {
            Get-ChildItem -LiteralPath $dir -Recurse -File
        }
        $files |
            Where-Object { $_.Name -match $Pattern -and $_.FullName.Substring($root.Length) -notmatch '[\\/](node_modules|vendor|dist|temp)[\\/]' }
    }
}

# Single-file hash for inputs outside the tree maps (go.mod, go.sum) and when FileDO is absent.
function Get-SourceHash([string]$Path) {
    if ($script:SourceHashes.ContainsKey($Path)) { return $script:SourceHashes[$Path] }
    if (Get-Command Get-FileDoSha256 -ErrorAction SilentlyContinue) { return (Get-FileDoSha256 -Path $Path -Upper) }
    (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash
}

function Get-PartHash($Files) {
    $lines = foreach ($f in ($Files | Sort-Object FullName)) {
        '{0} {1}' -f $f.FullName.Substring($root.Length), (Get-SourceHash $f.FullName)
    }
    $bytes = [System.Text.Encoding]::UTF8.GetBytes(($lines -join "`n"))
    [Convert]::ToHexString([System.Security.Cryptography.SHA256]::HashData($bytes))
}

function Get-FileMap($Files) {
    $map = @{}
    foreach ($f in $Files) {
        $map[$f.FullName.Substring($root.Length + 1).Replace('\', '/')] = Get-SourceHash $f.FullName
    }
    $map
}

function Get-TestStem([string]$Name) { $Name -replace '\.go$' -replace '_test$' -replace '_(windows|nonwindows|linux|darwin|unix|other|amd64|386|arm64)$' }

# Package path -> the names of the tests that belong to its changed files.
function Get-ChosenTests([string[]]$Changed) {
    $chosen = [ordered]@{}
    foreach ($group in ($Changed | Where-Object { $_ -like '*.go' -and $_ -notmatch '(^|/)testdata/' } | Sort-Object |
                Group-Object { $_ -replace '/[^/]+$' })) {
        $folder = Join-Path $root $group.Name
        if (-not (Test-RepoPath $folder)) { continue }
        $leaves = @($group.Group | ForEach-Object { Split-Path $_ -Leaf })
        $stems = @($leaves | Where-Object { $_ -notlike '*_test.go' } | ForEach-Object { Get-TestStem $_ })
        $testFiles = if (Get-Command Get-FileDoFiles -ErrorAction SilentlyContinue) {
            Get-FileDoFiles -Path $folder -Name '*_test.go' -Depth 1
        } else {
            Get-ChildItem -LiteralPath $folder -Filter *_test.go -File
        }
        $paths = @($testFiles | Where-Object { $_.Name -in $leaves -or (Get-TestStem $_.Name) -in $stems } |
                Sort-Object Name | ForEach-Object FullName)
        if (-not $paths) { continue }
        $names = @(Select-String -LiteralPath $paths -CaseSensitive -Pattern '^func ((?:Test|Fuzz)(?![a-z])\w*)\(\w+ \*testing\.[TF]\)' |
                ForEach-Object { $_.Matches[0].Groups[1].Value })
        if ($names) { $chosen["./$($group.Name)"] = $names }
    }
    $chosen
}

# Returns Ok, Note. One deadline covers every package.
function Invoke-ChosenTests([string[]]$Changed) {
    $chosen = Get-ChosenTests $Changed
    if (-not $chosen.Count) { return @{ Ok = $true; Note = 'no tests belong to the changed files' } }
    $clock = [System.Diagnostics.Stopwatch]::StartNew()
    $passed = 0
    $late = @()
    $failed = @()
    foreach ($package in $chosen.Keys) {
        $names = @($chosen[$package])
        $left = [int][Math]::Floor($TestLimitSeconds - $clock.Elapsed.TotalSeconds)
        if ($left -lt 1) { $late += "$package $($names -join ', ')"; continue }
        $out = @(& go test -v -count=1 -vet=off -timeout "${left}s" -run "^($($names -join '|'))`$" $package 2>&1 | ForEach-Object { "$_" })
        $code = $LASTEXITCODE
        $done = @($out | ForEach-Object { if ($_ -cmatch '^--- (?:PASS|SKIP): (\S+)') { $Matches[1] } })
        $passed += $done.Count
        if ($code -eq 0) { continue }
        $red = @($out | ForEach-Object { if ($_ -cmatch '^\s*--- FAIL: (\S+)') { $Matches[1] } })
        if (-not $red -and ($out -match 'panic: test timed out after')) {
            $late += "$package $(@($names | Where-Object { $_ -notin $done }) -join ', ')"
            continue
        }
        $out | Where-Object { $_ -notmatch '^\s*(=== |--- PASS|--- SKIP)' } | Select-Object -Last 60 | Write-Host
        $failed += "$package $(if ($red) { $red -join ', ' } else { '(no test name, see the output)' })"
    }
    $note = "$passed tests of the changed files passed"
    if ($late) { $note += "; not finished in $TestLimitSeconds s, left to the release: $($late -join '; ')" }
    if ($failed) { $note = "failed tests: $($failed -join '; '); $note" }
    @{ Ok = -not $failed; Note = $note }
}

try {
    Set-Location -LiteralPath $root

    $goFiles = @(Get-SourceFiles @('cmd', 'internal', 'tests', 'tools') '\.go$')
    foreach ($m in 'go.mod', 'go.sum') {
        if (Test-RepoPath (Join-Path $root $m)) {
            $metaItem = if (Get-Command Get-FileDoFileInfo -ErrorAction SilentlyContinue) { Get-FileDoFileInfo -Path (Join-Path $root $m) } else { Get-Item -LiteralPath (Join-Path $root $m) }
            if ($metaItem) { $goFiles += $metaItem }
        }
    }
    $jsFiles = @(Get-SourceFiles @('extension') '\.(js|mjs)$')

    $state = @{}
    if (Test-RepoPath $statePath) {
        try { $state = $(if (Get-Command Read-FileDoText -ErrorAction SilentlyContinue) { Read-FileDoText -Path $statePath } else { Get-Content -LiteralPath $statePath -Raw }) | ConvertFrom-Json -AsHashtable } catch { $state = @{} }
    }

    $covered = @()
    $unchanged = @()
    $failed = @()
    $unverified = @()
    $testNote = $null

    foreach ($part in @(@{ Name = 'go'; Files = $goFiles; Tool = 'go' }, @{ Name = 'extension'; Files = $jsFiles; Tool = 'node' })) {
        $name = $part.Name
        if (-not $part.Files) { $unverified += "${name}: no source files found"; continue }
        if ($name -eq 'go') {
            $current = Get-FileMap $part.Files
            $before = if ($state[$name] -is [System.Collections.IDictionary]) { $state[$name] } else { $null }
            $changed = @()
            if ($before) {
                $changed = @($current.Keys | Where-Object { $before[$_] -ne $current[$_] }) + @($before.Keys | Where-Object { -not $current.ContainsKey($_) })
            }
            $same = $before -and -not $changed.Count
        }
        else {
            $current = Get-PartHash $part.Files
            $same = $state[$name] -eq $current
        }
        if (-not $All -and $same) { $unchanged += $name; continue }
        if (-not $(if (Get-Command Get-FileDoCommandPath -ErrorAction SilentlyContinue) { Get-FileDoCommandPath -Name $part.Tool } else { Get-Command $part.Tool -ErrorAction SilentlyContinue })) { $unverified += "${name}: $($part.Tool) not on PATH"; continue }

        if ($name -eq 'go') {
            & go vet -buildtag ./...
            $ok = $LASTEXITCODE -eq 0
            if (-not $ok) { $testNote = 'none run, it does not compile' }
            elseif (-not $before) { $testNote = 'no list of green files yet, no tests chosen' }
            else {
                $tests = Invoke-ChosenTests $changed
                $ok = $tests.Ok
                $testNote = $tests.Note
            }
        }
        else {
            $errors = @($part.Files | ForEach-Object -ThrottleLimit ([Environment]::ProcessorCount) -Parallel {
                    $out = & node --check $_.FullName 2>&1
                    if ($LASTEXITCODE -ne 0) { "$($_.FullName)`n$($out -join "`n")" }
                })
            $errors | ForEach-Object { Write-Host $_ }
            $ok = $errors.Count -eq 0
        }

        $covered += $name
        # A red part keeps its last green record, so the next run chooses the same tests again.
        if ($ok) { $state[$name] = $current } else { $failed += $name }
    }

    if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) {
        New-FileDoDirectory -Path (Split-Path -Parent $statePath)
    } else {
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $statePath) | Out-Null
    }
    $stateJson = $state | ConvertTo-Json
    if (Get-Command Write-FileDoText -ErrorAction SilentlyContinue) {
        Write-FileDoText -Path $statePath -Content ($stateJson + [Environment]::NewLine) -Replace
    } else {
        Set-Content -LiteralPath $statePath -Value $stateJson
    }

    $detail = "compiled: $(if ($covered) { $covered -join ', ' } else { 'none' }); unchanged: $(if ($unchanged) { $unchanged -join ', ' } else { 'none' })"
    if ($testNote) { $detail += "; go tests: $testNote" }
    if ($failed) { Exit-Verdict 'compile-check' 1 "failed: $($failed -join ', '); $detail" }
    if ($unverified) { Exit-Verdict 'compile-check' 2 "$($unverified -join '; '); $detail" }
    Exit-Verdict 'compile-check' 0 $detail
}
catch {
    Write-Host $_.Exception.Message
    Exit-Verdict 'compile-check' 2 'the script itself failed'
}
