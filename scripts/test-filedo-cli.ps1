<#
.SYNOPSIS
    Fast self-test for scripts/lib/filedo-cli.ps1 covering live FileDO CLI and native fallback modes.

.DESCRIPTION
    Exercises single-file and recursive directory SHA-256 hashing, file/folder copy, move,
    single/multi-target delete, process queries and stop, listening ports, path exists/resolve,
    PATH command lookup, zip creation, path/pid/duration wait, folder compare, text-info,
    read-text, write-text, replace-text, sub-second LastWriteTimeUtc.Ticks parity,
    commands --compact --json fallback, nohist capability gating, and forced native fallback
    (FILEDO_CLI_DISABLE=1). Speaks CHECK-VERDICT (scripts/lib/verdict.ps1) and finishes under 5 s.
#>
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'lib/verdict.ps1')
. (Join-Path $PSScriptRoot 'lib/filedo-cli.ps1')

$script:Passed = 0
$script:Failed = 0
$script:Errors = New-Object System.Collections.Generic.List[string]

function Assert-Case {
    param(
        [Parameter(Mandatory)][string]$Name,
        [Parameter(Mandatory)][scriptblock]$Body
    )
    try {
        & $Body
        $script:Passed++
        Write-Host "  PASS  $Name" -ForegroundColor Green
    } catch {
        $script:Failed++
        $msg = "${Name}: $($_.Exception.Message)"
        [void]$script:Errors.Add($msg)
        Write-Host "  FAIL  $msg" -ForegroundColor Red
    }
}

function Assert-Eq($Actual, $Expected, [string]$Label) {
    if ($Actual -cne $Expected) {
        throw "$Label`: expected '$Expected', got '$Actual'"
    }
}

$work = Join-Path ([IO.Path]::GetTempPath()) ("d2html-filedo-cli-test-" + [guid]::NewGuid().ToString('N').Substring(0, 8))
[void][IO.Directory]::CreateDirectory($work)

$savedDisable = $env:FILEDO_CLI_DISABLE
$savedExe = $env:FILEDO_CLI_EXE
$savedStats = $env:FILEDO_CLI_STATS_LOG
$savedFriction = $env:FILEDO_CLI_FRICTION_LOG
$savedState = $env:FILEDO_STATE_DIR
$env:FILEDO_CLI_STATS_LOG = Join-Path $work 'stats.jsonl'
$env:FILEDO_STATE_DIR = Join-Path $work 'filedo-state'
[void][IO.Directory]::CreateDirectory($env:FILEDO_STATE_DIR)

function Invoke-ModeSuite([string]$ModeName, [bool]$DisableCli) {
    $env:FILEDO_CLI_DISABLE = if ($DisableCli) { '1' } else { '' }
    $env:FILEDO_CLI_EXE = ''
    Reset-FileDoCliCache

    $root = Join-Path $work $ModeName
    $dirA = Join-Path $root 'dirA'
    $dirB = Join-Path $root 'dirB'
    [void][IO.Directory]::CreateDirectory($dirA)
    [void][IO.Directory]::CreateDirectory($dirB)

    $f1 = Join-Path $dirA 'alpha.txt'
    $f2 = Join-Path $dirA 'beta.txt'
    [IO.File]::WriteAllText($f1, "alpha-token`n", [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
    [IO.File]::WriteAllText($f2, "beta-body`n", [Text.UTF8Encoding]::new($false)) # native-guard: test oracle

    $wantAlpha = (Get-FileHash -LiteralPath $f1 -Algorithm SHA256).Hash.ToLowerInvariant()
    $wantBeta = (Get-FileHash -LiteralPath $f2 -Algorithm SHA256).Hash.ToLowerInvariant()

    Assert-Case "$ModeName - single file hash" {
        $got = Get-FileDoSha256 -Path $f1
        Assert-Eq $got $wantAlpha 'lower hash'
        $gotUpper = Get-FileDoSha256 -Path $f1 -Upper
        Assert-Eq $gotUpper $wantAlpha.ToUpperInvariant() 'upper hash'
    }

    Assert-Case "$ModeName - batch directory hash map" {
        $map = Get-FileDoDirSha256Map -Path $dirA
        Assert-Eq $map['alpha.txt'] $wantAlpha 'alpha.txt'
        Assert-Eq $map['beta.txt'] $wantBeta 'beta.txt'
        Assert-Eq $map[$f1] $wantAlpha 'abs alpha.txt'
    }

    Assert-Case "$ModeName - copy file (new name + overwrite + to dir)" {
        $renamed = Join-Path $root 'renamed.txt'
        Copy-FileDoItem -Source $f1 -Destination $renamed -Replace -Permanent
        Assert-Eq ([IO.File]::ReadAllText($renamed)) "alpha-token`n" 'renamed copy' # native-guard: test oracle
        Copy-FileDoItem -Source $f2 -Destination $renamed -Replace -Permanent
        Assert-Eq ([IO.File]::ReadAllText($renamed)) "beta-body`n" 'overwrite copy' # native-guard: test oracle
        Copy-FileDoItem -Source $f1 -Destination $dirB -Replace -Permanent
        Assert-Eq (Test-Path -LiteralPath (Join-Path $dirB 'alpha.txt') -PathType Leaf) $true 'copy into dir' # native-guard: test oracle
    }

    Assert-Case "$ModeName - copy dir and compare identical/differs" {
        $dirCopy = Join-Path $root 'dirCopy'
        Copy-FileDoItem -Source $dirA -Destination $dirCopy -Replace -Permanent
        Assert-Eq (Compare-FileDoDirs -Source $dirA -Target $dirCopy -ByHash) $true 'identical dirs'
        [IO.File]::WriteAllText((Join-Path $dirCopy 'beta.txt'), "changed`n", [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        Assert-Eq (Compare-FileDoDirs -Source $dirA -Target $dirCopy -ByHash) $false 'different dirs'
    }

    Assert-Case "$ModeName - move file with replace" {
        $mSrc = Join-Path $root 'move-src.tmp'
        $mDst = Join-Path $root 'move-dst.dat'
        [IO.File]::WriteAllText($mSrc, 'v1') # native-guard: test oracle
        [IO.File]::WriteAllText($mDst, 'old') # native-guard: test oracle
        Move-FileDoItem -Source $mSrc -Destination $mDst -Replace -Permanent
        Assert-Eq (Test-Path -LiteralPath $mSrc) $false 'source removed' # native-guard: test oracle
        Assert-Eq ([IO.File]::ReadAllText($mDst)) 'v1' 'destination overwritten' # native-guard: test oracle
    }

    Assert-Case "$ModeName - delete single and multi-target" {
        $d1 = Join-Path $root 'del1.txt'
        $d2 = Join-Path $root 'del2.txt'
        $dMissing = Join-Path $root 'del-missing.txt'
        [IO.File]::WriteAllText($d1, '1') # native-guard: test oracle
        [IO.File]::WriteAllText($d2, '2') # native-guard: test oracle
        Remove-FileDoItem -Path @($d1, $d2, $dMissing) -Permanent
        Assert-Eq (Test-Path -LiteralPath $d1) $false 'd1 removed' # native-guard: test oracle
        Assert-Eq (Test-Path -LiteralPath $d2) $false 'd2 removed' # native-guard: test oracle
    }

    Assert-Case "$ModeName - mkdir creates nested dirs idempotently" {
        $mk1 = Join-Path $root 'mk/nested/leaf'
        $mk2 = Join-Path $root 'mk/sibling'
        New-FileDoDirectory -Path @($mk1, $mk2)
        Assert-Eq (Test-Path -LiteralPath $mk1 -PathType Container) $true 'nested dir created' # native-guard: test oracle
        Assert-Eq (Test-Path -LiteralPath $mk2 -PathType Container) $true 'sibling dir created' # native-guard: test oracle
        New-FileDoDirectory -Path @($mk1, $mk2)
        Assert-Eq (Test-Path -LiteralPath $mk1 -PathType Container) $true 'existing dir idempotent' # native-guard: test oracle
    }

    Assert-Case "$ModeName - list files and dirs" {
        $subDir = Join-Path $dirA 'sub'
        New-FileDoDirectory -Path $subDir
        $fSub = Join-Path $subDir 'gamma.md'
        [IO.File]::WriteAllText($fSub, "gamma`n", [Text.UTF8Encoding]::new($false)) # native-guard: test oracle

        $topTxt = @(Get-FileDoFiles -Path $dirA -Name '*.txt' -Depth 1)
        Assert-Eq $topTxt.Count 2 'top-level txt count'
        Assert-Eq ($topTxt[0].Name) 'alpha.txt' 'first sorted txt'

        $recAll = @(Get-FileDoFiles -Path $dirA)
        Assert-Eq $recAll.Count 3 'recursive file count'

        $dirs = @(Get-FileDoDirs -Path $dirA -Depth 1)
        Assert-Eq $dirs.Count 1 'direct subdir count'
        Assert-Eq ($dirs[0].Name) 'sub' 'direct subdir name'

        $alphaItem = Get-Item -LiteralPath $f1 # native-guard: test oracle
        $subItem = Get-Item -LiteralPath $subDir # native-guard: test oracle
        $alphaEntry = @($topTxt | Where-Object { $_.Name -eq 'alpha.txt' })[0]
        Assert-Eq ($alphaEntry.LastWriteTimeUtc.Ticks) ($alphaItem.LastWriteTimeUtc.Ticks) 'file LastWriteTimeUtc.Ticks parity'
        Assert-Eq ($dirs[0].LastWriteTimeUtc.Ticks) ($subItem.LastWriteTimeUtc.Ticks) 'dir LastWriteTimeUtc.Ticks parity'
        Assert-Eq (($alphaEntry.LastWriteTimeUtc.Ticks % 10000000) -ne 0) $true 'file modTime preserves sub-second ticks'

        $missing = @(Get-FileDoFiles -Path (Join-Path $root 'no-such-dir') -Depth 1)
        Assert-Eq $missing.Count 0 'missing dir returns empty'

        Remove-FileDoItem -Path $subDir -Permanent
    }

    Assert-Case "$ModeName - query processes finds current pwsh PID and path" {
        $pids = Get-FileDoProcessIds -Name 'pwsh'
        Assert-Eq ($pids -contains $PID) $true "PID $PID in pwsh list"
        Assert-Eq (Test-FileDoProcessRunning -Name 'pwsh') $true 'pwsh running'
        $selfPath = Get-FileDoProcessPath -ProcessId $PID
        Assert-Eq ([string]::IsNullOrWhiteSpace($selfPath)) $false 'self path non-empty'
        Assert-Eq (Test-Path -LiteralPath $selfPath -PathType Leaf) $true 'self path exists' # native-guard: test oracle
    }

    Assert-Case "$ModeName - wait path exists and absent" {
        Assert-Eq (Wait-FileDoPath -Path $f1 -Condition exists -Timeout '2s') $true 'existing file'
        $absent = Join-Path $root 'never-created.tmp'
        Assert-Eq (Wait-FileDoPath -Path $absent -Condition absent -Timeout '2s') $true 'absent file'
    }

    Assert-Case "$ModeName - wait pid exited and wait duration" {
        $doneProc = Start-Process -FilePath 'cmd.exe' -ArgumentList '/c', 'exit' -WindowStyle Hidden -PassThru
        $doneProc.WaitForExit()
        # native-guard: test oracle
        $beforeRowCount = if (Test-Path -LiteralPath $env:FILEDO_CLI_STATS_LOG) { ([IO.File]::ReadAllLines($env:FILEDO_CLI_STATS_LOG)).Count } else { 0 }
        Assert-Eq (Wait-FileDoPid -ProcessId $doneProc.Id -Timeout '2s') $true 'exited pid'
        if ($ModeName -eq 'live') {
            $waitRows = @([IO.File]::ReadAllLines($env:FILEDO_CLI_STATS_LOG) | Select-Object -Skip $beforeRowCount | ForEach-Object { $_ | ConvertFrom-Json } | Where-Object { $_.operation -eq 'wait-pid' }) # native-guard: test oracle
            Assert-Eq $waitRows.Count 1 'wait-pid stats row count'
            Assert-Eq $waitRows[0].engine 'filedo' 'wait-pid live engine'
            if (Test-FileDoCliOption -Operation 'wait' -Option '--allow-missing') {
                Assert-Eq ([int]$waitRows[0].exitCode) 0 'wait-pid exit 0 with --allow-missing'
            }
        }
        Wait-FileDoDuration -Duration '20ms'
    }

    Assert-Case "$ModeName - process stop missing, dry-run, and live force" {
        Assert-Eq (Stop-FileDoProcess -ProcessId 999999 -Name 'no-such-exe.exe' -Force) $false 'missing pid returns false'
        $child = Start-Process -FilePath 'cmd.exe' -ArgumentList '/c', 'ping -n 10 127.0.0.1 >nul' -WindowStyle Hidden -PassThru
        try {
            Wait-FileDoDuration -Duration '50ms'
            Assert-Eq (Stop-FileDoProcess -ProcessId $child.Id -Name 'cmd.exe' -DryRun) $true 'dry-run plans stop'
            Assert-Eq ($child.HasExited) $false 'dry-run keeps process alive'
            Assert-Eq (Stop-FileDoProcess -ProcessId $child.Id -Name 'cmd.exe' -Force) $true 'force stop succeeds'
            Assert-Eq ($child.WaitForExit(2000)) $true 'stopped process exited'
        } finally {
            if (-not $child.HasExited) { Stop-Process -Id $child.Id -Force -ErrorAction SilentlyContinue }
        }
    }

    Assert-Case "$ModeName - listening ports finds loopback listener" {
        $listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 0)
        $listener.Start()
        try {
            $port = ([System.Net.IPEndPoint]$listener.LocalEndpoint).Port
            $ports = @(Get-FileDoListeningPorts -ProcessId $PID -Address '127.0.0.1')
            $hit = @($ports | Where-Object { $_.LocalPort -eq $port }) | Select-Object -First 1
            Assert-Eq ($null -ne $hit) $true "listener port $port found"
            Assert-Eq $hit.Protocol 'tcp' 'listener protocol'
            Assert-Eq $hit.LocalAddress '127.0.0.1' 'listener address'
            Assert-Eq ([int]$hit.ProcessId) $PID 'listener pid'
            Assert-Eq $hit.State 'LISTEN' 'listener state'
        } finally {
            $listener.Stop()
        }
    }

    Assert-Case "$ModeName - test path and resolve path" {
        $missingPath = Join-Path $root 'does-not-exist.txt'
        Assert-Eq (Test-FileDoPath -Path $f1) $true 'file exists Any'
        Assert-Eq (Test-FileDoPath -Path $f1 -PathType Leaf) $true 'file exists Leaf'
        Assert-Eq (Test-FileDoPath -Path $f1 -PathType Container) $false 'file not Container'
        Assert-Eq (Test-FileDoPath -Path $dirA -PathType Container) $true 'dir exists Container'
        Assert-Eq (Test-FileDoPath -Path $dirA -PathType Leaf) $false 'dir not Leaf'
        Assert-Eq (Test-FileDoPath -Path $missingPath) $false 'missing not Any'
        $resolved = Resolve-FileDoPath -Path $f1.ToLowerInvariant()
        Assert-Eq ([string]::Equals($resolved, $f1, [System.StringComparison]::OrdinalIgnoreCase)) $true 'resolved matches path'
        if ($ModeName -eq 'live' -and (Test-FileDoCliOption -Operation 'exists' -Option '--resolve')) {
            Assert-Eq $resolved $f1 'live resolve returns canonical case'
        }
        Assert-Eq (Resolve-FileDoPath -Path $missingPath) $null 'missing resolve returns null'
    }

    Assert-Case "$ModeName - query command path finds pwsh and returns null on missing" {
        $expectedPwsh = (Get-Command -Name 'pwsh' -CommandType Application -All -ErrorAction SilentlyContinue |
            Where-Object { $env:OS -ne 'Windows_NT' -or [IO.Path]::GetExtension($_.Source) } |
            Select-Object -First 1).Source
        $gotPwsh = Get-FileDoCommandPath -Name 'pwsh'
        Assert-Eq $gotPwsh $expectedPwsh 'pwsh path matches Get-Command'
        Assert-Eq (Get-FileDoCommandPath -Name 'no-such-command-xyz-d2html') $null 'missing command returns null'
    }

    Assert-Case "$ModeName - read-text preserves mixed EOL and supports head/tail/lines" {
        $mixedPath = Join-Path $root 'mixed.txt'
        $mixedContent = "a`r`nb`nc`r`n"
        [IO.File]::WriteAllText($mixedPath, $mixedContent, [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        $emptyPath = Join-Path $root 'empty.txt'
        [IO.File]::WriteAllText($emptyPath, '', [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        Assert-Eq (Read-FileDoText -Path $mixedPath) $mixedContent 'whole mixed read'
        Assert-Eq (Read-FileDoText -Path $mixedPath -Head 2) "a`r`nb`n" 'head 2 mixed'
        Assert-Eq (Read-FileDoText -Path $mixedPath -Tail 1) "c`r`n" 'tail 1 mixed'
        Assert-Eq (Read-FileDoText -Path $mixedPath -Lines '2-3') "b`nc`r`n" 'lines 2-3 mixed'
        Assert-Eq (Read-FileDoText -Path $emptyPath) '' 'empty read'
    }

    Assert-Case "$ModeName - write-text exact UTF-8 without trailing newline, replace, append, conflict" {
        $wtPath = Join-Path $root 'wt.txt'
        $payload = "hello`r`nworld"
        Write-FileDoText -Path $wtPath -Content $payload
        Assert-Eq ([Convert]::ToHexString([IO.File]::ReadAllBytes($wtPath))) ([Convert]::ToHexString([Text.UTF8Encoding]::new($false).GetBytes($payload))) 'exact initial bytes' # native-guard: test oracle
        Write-FileDoText -Path $wtPath -Content '!' -Append
        Assert-Eq ([IO.File]::ReadAllText($wtPath, [Text.UTF8Encoding]::new($false))) "hello`r`nworld!" 'appended exact' # native-guard: test oracle
        Write-FileDoText -Path $wtPath -Content 'replaced' -Replace
        Assert-Eq ([IO.File]::ReadAllText($wtPath, [Text.UTF8Encoding]::new($false))) 'replaced' 'replaced exact' # native-guard: test oracle
        $threwConflict = $false
        try { Write-FileDoText -Path $wtPath -Content 'nope' } catch { $threwConflict = $true }
        Assert-Eq $threwConflict $true 'existing file without -Replace/-Append throws'
        Write-FileDoText -Path $wtPath -Content '' -Replace
        Assert-Eq (Get-Item -LiteralPath $wtPath).Length 0L 'empty content writes 0 bytes' # native-guard: test oracle
        Write-FileDoText -Path $wtPath -Content 'base' -Replace:$true -Append:$false
        Assert-Eq ([IO.File]::ReadAllText($wtPath, [Text.UTF8Encoding]::new($false))) 'base' 'explicit Replace:true Append:false' # native-guard: test oracle
        Write-FileDoText -Path $wtPath -Content '+tail' -Replace:$false -Append:$true
        Assert-Eq ([IO.File]::ReadAllText($wtPath, [Text.UTF8Encoding]::new($false))) 'base+tail' 'explicit Replace:false Append:true' # native-guard: test oracle
        $wtSplat = @{ Path = $wtPath; Content = 'splatted'; Replace = $true; Append = $false }
        Write-FileDoText @wtSplat
        Assert-Eq ([IO.File]::ReadAllText($wtPath, [Text.UTF8Encoding]::new($false))) 'splatted' 'hashtable splat explicit switches' # native-guard: test oracle
        $gotLowerExplicit = Get-FileDoSha256 -Path $wtPath -Upper:$false
        $gotUpperExplicit = Get-FileDoSha256 -Path $wtPath -Upper:$true
        $wantWt = (Get-FileHash -LiteralPath $wtPath -Algorithm SHA256).Hash
        Assert-Eq $gotLowerExplicit $wantWt.ToLowerInvariant() 'explicit Upper:false'
        Assert-Eq $gotUpperExplicit $wantWt.ToUpperInvariant() 'explicit Upper:true'
        $threwBoth = $false
        try { Write-FileDoText -Path $wtPath -Content 'bad' -Replace:$true -Append:$true } catch { $threwBoth = $true }
        Assert-Eq $threwBoth $true 'explicit Replace:true Append:true throws'
    }

    Assert-Case "$ModeName - zip creation (flat + IncludeRoot) and archive list/extract (.msix)" {
        $zipPath = Join-Path $root 'bundle.zip'
        New-FileDoZip -Source $dirA -Destination $zipPath
        Assert-Eq (Test-Path -LiteralPath $zipPath -PathType Leaf) $true 'zip exists' # native-guard: test oracle
        $entries = @(Get-FileDoArchiveEntries -Path $zipPath)
        $names = @($entries | ForEach-Object { $_.Path })
        Assert-Eq ($names -contains 'alpha.txt') $true 'alpha.txt in flat zip'

        $msixPath = Join-Path $root 'sample.msix'
        Copy-FileDoItem -Source $zipPath -Destination $msixPath -Replace -Permanent
        $msixEntries = @(Get-FileDoArchiveEntries -Path $msixPath)
        Assert-Eq (@($msixEntries | ForEach-Object { $_.Path }) -contains 'alpha.txt') $true 'alpha.txt listed in .msix'
        $extracted = Join-Path $root 'extracted-alpha.txt'
        Expand-FileDoArchiveEntry -Archive $msixPath -Entry 'alpha.txt' -Destination $extracted -Replace
        Assert-Eq ([IO.File]::ReadAllText($extracted)) "alpha-token`n" 'extracted .msix entry content' # native-guard: test oracle

        $rootZip = Join-Path $root 'with-root.zip'
        New-FileDoZip -Source $dirA -Destination $rootZip -IncludeRoot
        $rootNames = @(Get-FileDoArchiveEntries -Path $rootZip | ForEach-Object { $_.Path })
        Assert-Eq ($rootNames -contains 'dirA/alpha.txt') $true 'dirA/alpha.txt in IncludeRoot zip'
    }

    Assert-Case "$ModeName - text-info and replace-text" {
        $ti = Get-FileDoTextInfo -Path $f1
        Assert-Eq ($null -ne $ti) $true 'text-info returned data'
        $target = Join-Path $root 'rep.txt'
        $oldF = Join-Path $root 'old.txt'
        $newF = Join-Path $root 'new.txt'
        [IO.File]::WriteAllText($target, "hello old-val world`n", [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        [IO.File]::WriteAllText($oldF, 'old-val', [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        [IO.File]::WriteAllText($newF, 'new-val', [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        [void](Invoke-FileDoReplaceText -Path @($target) -OldFile $oldF -NewFile $newF -Expect '1' -NoUndo)
        Assert-Eq ([IO.File]::ReadAllText($target)) "hello new-val world`n" 'replaced text' # native-guard: test oracle
    }

    Assert-Case "$ModeName - exists-many batch check" {
        $missingPath = Join-Path $root 'no-such-batch.txt'
        $emptyMap = Test-FileDoPaths -Path @()
        Assert-Eq $emptyMap.Count 0 'empty batch map'
        $anyMap = Test-FileDoPaths -Path @($f1, $dirA, $missingPath)
        Assert-Eq $anyMap[$f1] $true 'batch file Any'
        Assert-Eq $anyMap[$dirA] $true 'batch dir Any'
        Assert-Eq $anyMap[$missingPath] $false 'batch missing Any'
        $leafMap = Test-FileDoPaths -Path @($f1, $dirA, $missingPath) -PathType Leaf
        Assert-Eq $leafMap[$f1] $true 'batch file Leaf'
        Assert-Eq $leafMap[$dirA] $false 'batch dir not Leaf'
        $dirMap = Test-FileDoPaths -Path @($f1, $dirA, $missingPath) -PathType Container
        Assert-Eq $dirMap[$dirA] $true 'batch dir Container'
        Assert-Eq $dirMap[$f1] $false 'batch file not Container'
    }

    Assert-Case "$ModeName - file-info on file, dir, junction, and missing" {
        $fi = Get-FileDoFileInfo -Path $f1
        Assert-Eq ($null -ne $fi) $true 'file info present'
        Assert-Eq $fi.Type 'file' 'file type'
        Assert-Eq $fi.SizeBytes ((Get-Item -LiteralPath $f1).Length) 'file size parity' # native-guard: test oracle
        Assert-Eq $fi.IsLink $false 'regular file not link'
        $di = Get-FileDoFileInfo -Path $dirA
        Assert-Eq $di.Type 'folder' 'dir type'
        Assert-Eq $di.SizeBytes 0L 'dir size zero'
        $jLink = Join-Path $root 'jlink'
        New-Item -ItemType Junction -Path $jLink -Target $dirA | Out-Null
        $ji = Get-FileDoFileInfo -Path $jLink
        Assert-Eq $ji.IsLink $true 'junction is link'
        Assert-Eq ([string]::Equals(([IO.Path]::GetFullPath($ji.LinkTarget)).TrimEnd('\'), ([IO.Path]::GetFullPath($dirA)).TrimEnd('\'), [System.StringComparison]::OrdinalIgnoreCase)) $true 'junction target matches'
        Remove-Item -LiteralPath $jLink -Force # native-guard: test oracle
        Assert-Eq (Get-FileDoFileInfo -Path (Join-Path $root 'no-such-info.txt')) $null 'missing info is null'
    }

    Assert-Case "$ModeName - read-bytes whole, slice, and empty" {
        $binPath = Join-Path $root 'sample.bin'
        $binBytes = [byte[]]@(0x4D, 0x5A, 0x90, 0x00, 0x03)
        [IO.File]::WriteAllBytes($binPath, $binBytes) # native-guard: test oracle
        $emptyBin = Join-Path $root 'empty.bin'
        [IO.File]::WriteAllBytes($emptyBin, [byte[]]@()) # native-guard: test oracle
        $gotAll = Read-FileDoBytes -Path $binPath
        Assert-Eq ([Convert]::ToHexString($gotAll)) ([Convert]::ToHexString($binBytes)) 'whole binary read'
        $gotSlice = Read-FileDoBytes -Path $binPath -Offset 0 -Length 2
        Assert-Eq ([Convert]::ToHexString($gotSlice)) '4D5A' 'offset/length slice'
        $gotEmpty = Read-FileDoBytes -Path $emptyBin
        Assert-Eq $gotEmpty.Length 0 'empty binary read'
    }

    Assert-Case "$ModeName - query-certificates machine Root and user My" {
        $roots = @(Get-FileDoCertificates -Store 'Root' -Scope 'machine')
        Assert-Eq ($roots.Count -gt 0) $true 'machine Root non-empty'
        Assert-Eq ($roots[0].Thumbprint -match '^[0-9A-F]{40}$') $true 'uppercase 40-hex thumbprint'
        $userMy = @(Get-FileDoCertificates -Store 'My' -Scope 'user')
        Assert-Eq ($userMy.Count -ge 0) $true 'user My readable'
    }

    Assert-Case "$ModeName - task-show, task-register -DryRun, and task-remove missing" {
        $missingTask = 'SZA_D2HTML_0458_NO_SUCH_TASK'
        Assert-Eq (Get-FileDoTask -Name $missingTask) $null 'missing task-show returns null'
        $reg = Register-FileDoTask -Name $missingTask -Program 'cmd.exe' -Arguments @('/c', 'echo', 'ok') -Daily '02:00' -StartIn $root -Replace -DryRun
        Assert-Eq $reg.DryRun $true 'task-register dry-run flag'
        Assert-Eq $reg.Replaces $false 'task-register does not replace missing task'
        Assert-Eq $reg.Name $missingTask 'task-register name'
        Assert-Eq (Remove-FileDoTask -Name $missingTask -DryRun) $false 'missing task-remove returns false'
    }

    Assert-Case "$ModeName - fetch-check and fetch-get against local loopback" {
        $payloadText = 'hello-fetch-0458'
        $payloadBytes = [Text.Encoding]::UTF8.GetBytes($payloadText)
        $wantHash = ([Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($payloadBytes))).ToLowerInvariant()
        $listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 0)
        $listener.Start()
        $port = ([System.Net.IPEndPoint]$listener.LocalEndpoint).Port
        $srvJob = Start-ThreadJob -ScriptBlock {
            param($l, $body)
            for ($i = 0; $i -lt 3; $i++) {
                $client = $l.AcceptTcpClient()
                try {
                    $stream = $client.GetStream()
                    $buf = New-Object byte[] 4096
                    $n = $stream.Read($buf, 0, $buf.Length)
                    $req = [Text.Encoding]::ASCII.GetString($buf, 0, $n)
                    $hdr = "HTTP/1.1 200 OK`r`nContent-Type: text/plain`r`nContent-Length: $($body.Length)`r`nConnection: close`r`n`r`n"
                    $hb = [Text.Encoding]::ASCII.GetBytes($hdr)
                    $stream.Write($hb, 0, $hb.Length)
                    if (-not $req.StartsWith('HEAD ')) {
                        $stream.Write($body, 0, $body.Length)
                    }
                    $stream.Flush()
                } finally {
                    $client.Close()
                }
            }
        } -ArgumentList $listener, $payloadBytes
        try {
            $url = "http://127.0.0.1:$port/test.txt"
            $chk = Test-FileDoUrl -Uri $url -Method HEAD -Timeout '3s'
            Assert-Eq $chk.StatusCode 200 'fetch-check status 200'
            Assert-Eq $chk.Healthy $true 'fetch-check healthy'
            Assert-Eq $chk.ContentLength 16L 'fetch-check content length'

            $dlPath = Join-Path $root 'fetched.txt'
            $dl = Save-FileDoUrl -Uri $url -Destination $dlPath -Sha256 $wantHash -Timeout '3s'
            Assert-Eq $dl.Verified $true 'fetch-get verified sha256'
            Assert-Eq $dl.Checksum $wantHash 'fetch-get checksum match'
            Assert-Eq ([IO.File]::ReadAllText($dlPath)) $payloadText 'fetch-get content' # native-guard: test oracle

            $dl2 = Save-FileDoUrl -Uri $url -Destination $dlPath -Sha256 $wantHash -Replace -Timeout '3s'
            Assert-Eq $dl2.Verified $true 'fetch-get replace verified'
        } finally {
            $listener.Stop()
            $srvJob | Wait-Job -Timeout 2 | Out-Null
            $srvJob | Remove-Job -Force -ErrorAction SilentlyContinue
        }
    }

    Assert-Case "$ModeName - data-get present and missing keys" {
        $jsonPath = Join-Path $root 'data.json'
        [IO.File]::WriteAllText($jsonPath, '{"a":{"b":42}}', [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        $hit = Get-FileDoDataValue -Path $jsonPath -QueryPath 'a.b'
        Assert-Eq $hit.Found $true 'data-get hit found'
        Assert-Eq ([int]$hit.Value) 42 'data-get hit value'
        $miss = Get-FileDoDataValue -Path $jsonPath -QueryPath 'a.nope'
        Assert-Eq $miss.Found $false 'data-get miss found=false'
    }

    Assert-Case "$ModeName - run with log (success and non-zero exit)" {
        $okLog = Join-Path $root 'run-ok.log'
        $rOk = Invoke-FileDoRun -Program 'cmd.exe' -Arguments @('/c', 'echo', 'ok-run') -LogPath $okLog
        Assert-Eq $rOk.ExitCode 0 'run ok exit 0'
        Assert-Eq $rOk.Status 'passed' 'run ok status'
        Assert-Eq (([IO.File]::ReadAllText($okLog)) -match 'ok-run') $true 'run ok log content' # native-guard: test oracle

        $failLog = Join-Path $root 'run-fail.log'
        $rFail = Invoke-FileDoRun -Program 'cmd.exe' -Arguments @('/c', 'exit', '/b', '3') -LogPath $failLog
        Assert-Eq $rFail.ExitCode 3 'run fail exit 3'
        Assert-Eq $rFail.Status 'failed' 'run fail status'
    }

    Assert-Case "$ModeName - run -Echo streams output live and preserves exit code" {
        $echoOkLog = Join-Path $root 'run-echo-ok.log'
        $echoOkStream = @(Invoke-FileDoRun -Program 'cmd.exe' -Arguments @('/c', 'echo', 'echo-ok-line') -LogPath $echoOkLog -Echo 6>&1)
        $echoOkInfo = @($echoOkStream | Where-Object { $_ -is [System.Management.Automation.InformationRecord] } | ForEach-Object { [string]$_ })
        $echoOkObjs = @($echoOkStream | Where-Object { $_ -isnot [System.Management.Automation.InformationRecord] })
        Assert-Eq $echoOkObjs.Count 1 'run -Echo ok single pipeline object'
        Assert-Eq $echoOkObjs[0].ExitCode 0 'run -Echo ok exit 0'
        Assert-Eq $echoOkObjs[0].Status 'passed' 'run -Echo ok status'
        Assert-Eq $echoOkObjs[0].LogPath $echoOkLog 'run -Echo ok logPath'
        Assert-Eq (([IO.File]::ReadAllText($echoOkLog)) -match 'echo-ok-line') $true 'run -Echo ok log content' # native-guard: test oracle
        Assert-Eq (($echoOkInfo -join "`n") -match 'echo-ok-line') $true 'run -Echo ok streamed info'

        $echoFailLog = Join-Path $root 'run-echo-fail.log'
        $echoFailStream = @(Invoke-FileDoRun -Program 'cmd.exe' -Arguments @('/c', 'echo echo-out-line&echo echo-err-line>&2&exit /b 10') -LogPath $echoFailLog -Echo 6>&1)
        $echoFailInfo = @($echoFailStream | Where-Object { $_ -is [System.Management.Automation.InformationRecord] } | ForEach-Object { [string]$_ })
        $echoFailObjs = @($echoFailStream | Where-Object { $_ -isnot [System.Management.Automation.InformationRecord] })
        Assert-Eq $echoFailObjs.Count 1 'run -Echo fail single pipeline object'
        Assert-Eq $echoFailObjs[0].ExitCode 10 'run -Echo fail exit 10'
        Assert-Eq $echoFailObjs[0].Status 'failed' 'run -Echo fail status'
        Assert-Eq $echoFailObjs[0].LogPath $echoFailLog 'run -Echo fail logPath'
        $failLogText = [IO.File]::ReadAllText($echoFailLog) # native-guard: test oracle
        Assert-Eq ($failLogText -match 'echo-out-line') $true 'run -Echo fail log has stdout'
        Assert-Eq ($failLogText -match 'echo-err-line') $true 'run -Echo fail log has stderr'
        $failInfoText = $echoFailInfo -join "`n"
        Assert-Eq ($failInfoText -match 'echo-out-line') $true 'run -Echo fail streamed stdout'
        Assert-Eq ($failInfoText -match 'echo-err-line') $true 'run -Echo fail streamed stderr'
        $failTailText = @($echoFailObjs[0].Tail) -join "`n"
        Assert-Eq ($failTailText -match 'echo-out-line') $true 'run -Echo fail tail has stdout'
        Assert-Eq ($failTailText -match 'echo-err-line') $true 'run -Echo fail tail has stderr'

        # Regression test for D2HTML-0483: child pwsh spawned by Invoke-FileDoRun -Echo must keep UTF-8 (cp 65001).
        $utf8Log = Join-Path $root 'run-echo-utf8.log'
        $utf8Token = "$([char]0x2714) $([char]0x2716) $([char]0xFE63) $([char]0x2502) $([char]0x043F)$([char]0x0440)$([char]0x0438)$([char]0x0432)$([char]0x0456)$([char]0x0442)"
        $pwshExe = (Get-Process -Id $PID).Path
        $utf8Cmd = "Write-Output ('enc=' + [Console]::OutputEncoding.CodePage + ' utf8: ' + [char]0x2714 + ' ' + [char]0x2716 + ' ' + [char]0xFE63 + ' ' + [char]0x2502 + ' ' + [char]0x043F + [char]0x0440 + [char]0x0438 + [char]0x0432 + [char]0x0456 + [char]0x0442)"
        $utf8Stream = @(Invoke-FileDoRun -Program $pwshExe -Arguments @('-NoProfile', '-Command', $utf8Cmd) -LogPath $utf8Log -Echo 6>&1)
        $utf8Info = @($utf8Stream | Where-Object { $_ -is [System.Management.Automation.InformationRecord] } | ForEach-Object { [string]$_ })
        $utf8Objs = @($utf8Stream | Where-Object { $_ -isnot [System.Management.Automation.InformationRecord] })
        Assert-Eq $utf8Objs.Count 1 'run -Echo utf8 single pipeline object'
        Assert-Eq $utf8Objs[0].ExitCode 0 'run -Echo utf8 exit 0'
        Assert-Eq $utf8Objs[0].Status 'passed' 'run -Echo utf8 status'
        $utf8LogText = [IO.File]::ReadAllText($utf8Log, [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        Assert-Eq ($utf8LogText.Contains('enc=65001')) $true 'run -Echo utf8 log has enc=65001'
        Assert-Eq ($utf8LogText.Contains($utf8Token)) $true "run -Echo utf8 log preserves '$utf8Token'"
        $utf8InfoText = $utf8Info -join "`n"
        Assert-Eq ($utf8InfoText.Contains('enc=65001')) $true 'run -Echo utf8 stream has enc=65001'
        Assert-Eq ($utf8InfoText.Contains($utf8Token)) $true "run -Echo utf8 stream preserves '$utf8Token'"
        $utf8TailText = @($utf8Objs[0].Tail) -join "`n"
        Assert-Eq ($utf8TailText.Contains($utf8Token)) $true "run -Echo utf8 tail preserves '$utf8Token'"

        if ($ModeName -eq 'fallback') {
            $toLog = Join-Path $root 'run-echo-timeout.log'
            $rTo = Invoke-FileDoRun -Program 'cmd.exe' -Arguments @('/c', 'echo before-timeout&ping -n 5 127.0.0.1 >nul') -LogPath $toLog -Timeout '200ms' -Echo 6>$null
            Assert-Eq $rTo.ExitCode 124 'run -Echo timeout exit 124'
            Assert-Eq $rTo.Status 'timed-out' 'run -Echo timeout status'
            Assert-Eq (([IO.File]::ReadAllText($toLog)) -match 'before-timeout') $true 'run -Echo timeout partial log' # native-guard: test oracle
        }
    }
}

try {
    Write-Subject 'test-filedo-cli' 'scripts/lib/filedo-cli.ps1 (live FileDO CLI + native fallback)'

    $env:FILEDO_CLI_DISABLE = ''
    $env:FILEDO_CLI_EXE = ''
    Reset-FileDoCliCache
    $cli = Resolve-FileDoCli
    if ($null -ne $cli) {
        Write-Host "Live FileDO CLI: $($cli.Exe) (ops=$($cli.Ops.Count), nohist=$($cli.NoHistOps.Count), compact=$($cli.Compact))" -ForegroundColor Cyan
        Assert-Case 'live - compact manifest, nohist, and options gated per commands --compact --json' {
            Assert-Eq $cli.Compact $true 'probed commands --compact --json'
            Assert-Eq ($cli.NoHistOps.Contains('hash')) $true 'hash advertises nohist'
            Assert-Eq ($cli.NoHistOps.Contains('query processes')) $true 'query processes advertises nohist'
            Assert-Eq ($cli.NoHistOps.Contains('hist')) $false 'hist does not advertise nohist'
            Assert-Eq (Test-FileDoCliOption -Operation 'backup' -Option '--include-root') $true 'backup advertises --include-root'
            Assert-Eq (Test-FileDoCliOption -Operation 'list' -Option '--dirs') $true 'list advertises --dirs'
            Assert-Eq (Test-FileDoCliOption -Operation 'query processes' -Option '--pid') $true 'query processes advertises --pid'
            Assert-Eq (Test-FileDoCliOption -Operation 'wait' -Option '--allow-missing') $true 'wait advertises --allow-missing'
            Assert-Eq (Test-FileDoCliOption -Operation 'archive extract' -Option '--no-undo') $true 'archive extract advertises --no-undo'
            Assert-Eq (Test-FileDoCliOption -Operation 'exists' -Option '--items-from') $true 'exists advertises --items-from'
            Assert-Eq (Test-FileDoCliOperation 'info') $true 'info advertised'
            Assert-Eq (Test-FileDoCliOption -Operation 'read-text' -Option '--base64') $true 'read-text advertises --base64'
            Assert-Eq (Test-FileDoCliOperation 'query certificates') $true 'query certificates advertised'
            Assert-Eq (Test-FileDoCliOperation 'task show') $true 'task show advertised'
            Assert-Eq (Test-FileDoCliOption -Operation 'task register' -Option '--dry-run') $true 'task register advertises --dry-run'
            Assert-Eq (Test-FileDoCliOption -Operation 'task remove' -Option '--dry-run') $true 'task remove advertises --dry-run'
            Assert-Eq (Test-FileDoCliOption -Operation 'fetch get' -Option '--sha256') $true 'fetch get advertises --sha256'
            Assert-Eq (Test-FileDoCliOption -Operation 'fetch check' -Option '--method') $true 'fetch check advertises --method'
            Assert-Eq (Test-FileDoCliOperation 'data get') $true 'data get advertised'
            Assert-Eq (Test-FileDoCliOption -Operation 'run' -Option '--log') $true 'run advertises --log'
        }
        Invoke-ModeSuite -ModeName 'live' -DisableCli $false
    } else {
        Write-Host 'Live FileDO CLI absent on this host - running native fallback suite only.' -ForegroundColor Yellow
    }

    Invoke-ModeSuite -ModeName 'fallback' -DisableCli $true

    Assert-Case 'wrappers - every measured wrapper preserves CmdletBinding and parameter metadata' {
        $cores = @(Get-Command -CommandType Function -Name '*__core' | Where-Object { $_.Name -match 'FileDo' })
        Assert-Eq ($cores.Count -ge 30) $true "expected >= 30 wrapped FileDO functions, got $($cores.Count)"
        foreach ($core in $cores) {
            $pubName = $core.Name -replace '__core$', ''
            $pub = Get-Command -CommandType Function -Name $pubName -ErrorAction Stop
            Assert-Eq $pub.CmdletBinding $true "$pubName has CmdletBinding"
            $coreParams = @($core.Parameters.Keys | Sort-Object)
            $pubParams = @($pub.Parameters.Keys | Sort-Object)
            Assert-Eq ($pubParams -join ',') ($coreParams -join ',') "$pubName parameter metadata matches __core"
        }
        $zeroArgPath = Get-FileDoProcessPath
        Assert-Eq ([string]::IsNullOrWhiteSpace($zeroArgPath)) $false 'zero-arg Get-FileDoProcessPath works'
    }

    Assert-Case 'stats - one row per wrapper call, both engines' {
        $statsLog = Join-Path $work 'stats-case.jsonl'
        $probe = Join-Path $work 'stats-probe.txt'
        [IO.File]::WriteAllText($probe, 'stats') # native-guard: test oracle
        $env:FILEDO_CLI_STATS_LOG = $statsLog
        $env:FILEDO_CLI_EXE = ''
        foreach ($disable in @('', '1')) {
            $env:FILEDO_CLI_DISABLE = $disable
            Reset-FileDoCliCache
            [void](Get-FileDoSha256 -Path $probe -Upper)
        }
        $rows = @([IO.File]::ReadAllLines($statsLog) | ForEach-Object { $_ | ConvertFrom-Json }) # native-guard: test oracle
        Assert-Eq $rows.Count 2 'row count'
        Assert-Eq $rows[1].engine 'native' 'native engine'
        Assert-Eq $rows[1].fallbackReason 'disabled' 'native reason'
        Assert-Eq $rows[1].operation 'hash' 'native operation'
        Assert-Eq ([int]$rows[1].exitCode) 0 'native exit'
        if ($null -ne $cli) {
            Assert-Eq $rows[0].engine 'filedo' 'filedo engine'
            Assert-Eq ([int]$rows[0].exitCode) 0 'filedo exit'
        }
        # A log that cannot be written never fails the caller.
        $env:FILEDO_CLI_STATS_LOG = $work
        [void](Get-FileDoSha256 -Path $probe)
    }

    Assert-Case 'commands --compact --json falls back silently to commands --json' {
        $stubDir = Join-Path $work 'stub-compact-fallback'
        [void][IO.Directory]::CreateDirectory($stubDir)
        $stubCmd = Join-Path $stubDir 'fake-filedo.cmd'
        $stubBody = @(
            '@echo off'
            'if "%1"=="commands" if "%2"=="--compact" ('
            '  echo {"exitCode":10,"message":"unknown option --compact"}'
            '  exit /b 10'
            ')'
            'if "%1"=="commands" ('
            '  echo {"families":[{"operations":[{"name":"hash","options":["nohist"]},{"name":"wait","options":["--pid","--timeout","nohist"]}]}]}'
            '  exit /b 0'
            ')'
            'if "%1"=="wait" ('
            '  echo {"exitCode":11,"message":"process already exited"}'
            '  exit /b 11'
            ')'
            'echo {"exitCode":0,"data":{"hash":"deadbeef"}}'
            'exit /b 0'
        ) -join "`r`n"
        [IO.File]::WriteAllText($stubCmd, $stubBody + "`r`n", [Text.ASCIIEncoding]::new()) # native-guard: test oracle

        $env:FILEDO_CLI_DISABLE = ''
        $env:FILEDO_CLI_EXE = $stubCmd
        Reset-FileDoCliCache

        $stubWarnings = @()
        $stubCli = Resolve-FileDoCli -WarningVariable stubWarnings
        Assert-Eq ($null -ne $stubCli) $true 'stub resolved via fallback'
        Assert-Eq $stubCli.Compact $false 'fallback recorded Compact=false'
        Assert-Eq $stubWarnings.Count 0 'compact fallback emitted no warnings'
        $stubProbe = Join-Path $stubDir 'p.txt'
        [IO.File]::WriteAllText($stubProbe, 'x') # native-guard: test oracle
        Assert-Eq (Get-FileDoSha256 -Path $stubProbe) 'deadbeef' 'hash worked via full manifest fallback'
        Assert-Eq (Wait-FileDoPid -ProcessId 999999 -Timeout '1s') $true 'older build wait exit 11 treated as exited'
    }

    Assert-Case 'exit-12 protected target falls back to native Copy-Item' {
        $stubDir = Join-Path $work 'stub-exit12'
        [void][IO.Directory]::CreateDirectory($stubDir)
        $stubCmd = Join-Path $stubDir 'fake-filedo.cmd'
        $stubBody = @(
            '@echo off'
            'if "%1"=="commands" ('
            '  echo {"families":[{"operations":[{"name":"copy","options":["nohist"]}]}]}'
            '  exit /b 0'
            ')'
            'echo {"exitCode":12,"message":"refusing protected target"}'
            'exit /b 12'
        ) -join "`r`n"
        [IO.File]::WriteAllText($stubCmd, $stubBody + "`r`n", [Text.ASCIIEncoding]::new()) # native-guard: test oracle

        $env:FILEDO_CLI_DISABLE = ''
        $env:FILEDO_CLI_EXE = $stubCmd
        Reset-FileDoCliCache

        $srcFile = Join-Path $stubDir 'payload.txt'
        [IO.File]::WriteAllText($srcFile, "protected-ok`n", [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        $dstDir = Join-Path $stubDir 'protected-dir'
        [void][IO.Directory]::CreateDirectory($dstDir)

        Copy-FileDoItem -Source $srcFile -Destination $dstDir -Replace -Permanent
        Assert-Eq ([IO.File]::ReadAllText((Join-Path $dstDir 'payload.txt'))) "protected-ok`n" 'file copy to protected dir' # native-guard: test oracle

        $dstFile = Join-Path $dstDir 'renamed.txt'
        [IO.File]::WriteAllText($dstFile, "stale`n", [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        Copy-FileDoItem -Source $srcFile -Destination $dstFile -Replace -Permanent
        Assert-Eq ([IO.File]::ReadAllText($dstFile)) "protected-ok`n" 'overwrite file in protected dir' # native-guard: test oracle

        $srcSub = Join-Path $stubDir 'src-sub'
        [void][IO.Directory]::CreateDirectory($srcSub)
        [IO.File]::WriteAllText((Join-Path $srcSub 'a.txt'), "sub-a`n", [Text.UTF8Encoding]::new($false)) # native-guard: test oracle
        $dstSub = Join-Path $stubDir 'protected-sub'
        Copy-FileDoItem -Source $srcSub -Destination $dstSub -Replace -Permanent
        Assert-Eq ([IO.File]::ReadAllText((Join-Path $dstSub 'a.txt'))) "sub-a`n" 'dir copy to protected target' # native-guard: test oracle
    }

    Assert-Case 'run --echo --json stub streams stderr, preserves data.exitCode, logs stats and friction' {
        $stubDir = Join-Path $work 'stub-run-echo'
        [void][IO.Directory]::CreateDirectory($stubDir)
        $stubLog = Join-Path $stubDir 'echo.log'
        $stubLogJson = $stubLog.Replace('\', '\\')
        $stubStats = Join-Path $stubDir 'echo-stats.jsonl'
        $stubFriction = Join-Path $stubDir 'echo-friction.jsonl'
        $stubCmd = Join-Path $stubDir 'fake-filedo-echo.cmd'
        $stubBody = @(
            '@echo off'
            'if "%1"=="commands" ('
            '  echo {"cliVersion":"1.3","families":[{"operations":[{"name":"run","options":["--echo","--log","--err-log","--cwd","--timeout","--keep-descendants","nohist","--json"]}]}]}'
            '  exit /b 0'
            ')'
            'if "%1"=="run" if "%2"=="--echo" if "%3"=="--log" ('
            '  >&2 echo live-err-1'
            '  >&2 echo live-err-2'
            '  >"%~4" echo live-err-1'
            '  >>"%~4" echo live-err-2'
            "  echo {`"exitCode`":1,`"data`":{`"exitCode`":10,`"logPath`":`"$stubLogJson`",`"status`":`"failed`",`"tail`":[`"live-err-1`",`"live-err-2`"]}}"
            '  exit /b 1'
            ')'
            'exit /b 99'
        ) -join "`r`n"
        [IO.File]::WriteAllText($stubCmd, $stubBody + "`r`n", [Text.ASCIIEncoding]::new()) # native-guard: test oracle

        $env:FILEDO_CLI_DISABLE = ''
        $env:FILEDO_CLI_EXE = $stubCmd
        $env:FILEDO_CLI_STATS_LOG = $stubStats
        $env:FILEDO_CLI_FRICTION_LOG = $stubFriction
        Reset-FileDoCliCache

        $pubRun = Get-Command -CommandType Function -Name 'Invoke-FileDoRun' -ErrorAction Stop
        Assert-Eq ($pubRun.Parameters.ContainsKey('Echo')) $true 'Invoke-FileDoRun exposes -Echo'

        $stream = @(Invoke-FileDoRun -Program 'golangci-lint' -Arguments @('run') -LogPath $stubLog -Echo 6>&1)
        $info = @($stream | Where-Object { $_ -is [System.Management.Automation.InformationRecord] } | ForEach-Object { [string]$_ })
        $objs = @($stream | Where-Object { $_ -isnot [System.Management.Automation.InformationRecord] })
        Assert-Eq $objs.Count 1 'stub pipeline return is single object'
        $res = $objs[0]
        Assert-Eq $res.ExitCode 10 'stub preserves child data.exitCode 10 over wrapper exit 1'
        Assert-Eq $res.Status 'failed' 'stub status failed'
        Assert-Eq $res.LogPath $stubLog 'stub logPath matches'
        Assert-Eq (@($res.Tail) -join ',') 'live-err-1,live-err-2' 'stub tail lines'
        Assert-Eq (($info -join "`n") -match 'live-err-1') $true 'stub streamed stderr line 1'
        Assert-Eq (($info -join "`n") -match 'live-err-2') $true 'stub streamed stderr line 2'
        $logText = [IO.File]::ReadAllText($stubLog) # native-guard: test oracle
        Assert-Eq ($logText -match 'live-err-1' -and $logText -match 'live-err-2') $true 'stub log contains streamed lines'
        $statsRows = @([IO.File]::ReadAllLines($stubStats) | ForEach-Object { $_ | ConvertFrom-Json }) # native-guard: test oracle
        Assert-Eq $statsRows.Count 1 'stub stats row count'
        Assert-Eq $statsRows[0].operation 'run' 'stub stats operation'
        Assert-Eq $statsRows[0].engine 'filedo' 'stub stats engine filedo'
        Assert-Eq ([int]$statsRows[0].exitCode) 1 'stub stats records wrapper exitCode 1'
        Assert-Eq (Test-Path -LiteralPath $stubFriction) $false 'clean --echo --json logged no friction' # native-guard: test oracle

        # Exit-code mismatch records friction while still returning parsed data.
        $mismatchCmd = Join-Path $stubDir 'fake-filedo-mismatch.cmd'
        $mismatchBody = @(
            '@echo off'
            'if "%1"=="commands" ('
            '  echo {"cliVersion":"1.3","families":[{"operations":[{"name":"run","options":["--echo","--log","nohist","--json"]}]}]}'
            '  exit /b 0'
            ')'
            "echo {`"exitCode`":1,`"data`":{`"exitCode`":10,`"logPath`":`"$stubLogJson`",`"status`":`"failed`",`"tail`":[]}}"
            'exit /b 0'
        ) -join "`r`n"
        [IO.File]::WriteAllText($mismatchCmd, $mismatchBody + "`r`n", [Text.ASCIIEncoding]::new()) # native-guard: test oracle
        $env:FILEDO_CLI_EXE = $mismatchCmd
        Reset-FileDoCliCache
        $mmRes = Invoke-FileDoRun -Program 'lint' -LogPath $stubLog -Echo -WarningAction SilentlyContinue
        Assert-Eq $mmRes.ExitCode 10 'mismatch still returns data.exitCode 10'
        $frictionRows = @([IO.File]::ReadAllLines($stubFriction) | ForEach-Object { $_ | ConvertFrom-Json }) # native-guard: test oracle
        Assert-Eq ($frictionRows.Count -eq 1 -and $frictionRows[0].friction -match 'ExitCode mismatch') $true 'exit-code mismatch recorded friction'

        # Malformed JSON records friction and throws.
        $badCmd = Join-Path $stubDir 'fake-filedo-bad.cmd'
        $badBody = @(
            '@echo off'
            'if "%1"=="commands" ('
            '  echo {"cliVersion":"1.3","families":[{"operations":[{"name":"run","options":["--echo","--log","nohist","--json"]}]}]}'
            '  exit /b 0'
            ')'
            'echo not-valid-json'
            'exit /b 1'
        ) -join "`r`n"
        [IO.File]::WriteAllText($badCmd, $badBody + "`r`n", [Text.ASCIIEncoding]::new()) # native-guard: test oracle
        $env:FILEDO_CLI_EXE = $badCmd
        Reset-FileDoCliCache
        $badThrew = $false
        try {
            [void](Invoke-FileDoRun -Program 'lint' -LogPath $stubLog -Echo -WarningAction SilentlyContinue)
        } catch {
            $badThrew = $true
        }
        Assert-Eq $badThrew $true 'malformed JSON throws'
        $frictionRows = @([IO.File]::ReadAllLines($stubFriction) | ForEach-Object { $_ | ConvertFrom-Json }) # native-guard: test oracle
        Assert-Eq ($frictionRows.Count -eq 2 -and $frictionRows[1].friction -match 'JSON parse friction') $true 'malformed JSON recorded friction'
    }
} finally {
    $env:FILEDO_CLI_DISABLE = $savedDisable
    $env:FILEDO_CLI_EXE = $savedExe
    $env:FILEDO_CLI_STATS_LOG = $savedStats
    $env:FILEDO_CLI_FRICTION_LOG = $savedFriction
    $env:FILEDO_STATE_DIR = $savedState
    Reset-FileDoCliCache
    Remove-FileDoItem -Path $work -Permanent -IgnoreErrors
}

$summary = "passed=$script:Passed failed=$script:Failed"
if ($script:Failed -gt 0) {
    Exit-Verdict 'test-filedo-cli' 1 $summary
}
Exit-Verdict 'test-filedo-cli' 0 $summary
