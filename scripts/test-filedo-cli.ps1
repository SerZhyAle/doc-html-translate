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
    [IO.File]::WriteAllText($f1, "alpha-token`n", [Text.UTF8Encoding]::new($false))
    [IO.File]::WriteAllText($f2, "beta-body`n", [Text.UTF8Encoding]::new($false))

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
        Assert-Eq ([IO.File]::ReadAllText($renamed)) "alpha-token`n" 'renamed copy'
        Copy-FileDoItem -Source $f2 -Destination $renamed -Replace -Permanent
        Assert-Eq ([IO.File]::ReadAllText($renamed)) "beta-body`n" 'overwrite copy'
        Copy-FileDoItem -Source $f1 -Destination $dirB -Replace -Permanent
        Assert-Eq (Test-Path -LiteralPath (Join-Path $dirB 'alpha.txt') -PathType Leaf) $true 'copy into dir'
    }

    Assert-Case "$ModeName - copy dir and compare identical/differs" {
        $dirCopy = Join-Path $root 'dirCopy'
        Copy-FileDoItem -Source $dirA -Destination $dirCopy -Replace -Permanent
        Assert-Eq (Compare-FileDoDirs -Source $dirA -Target $dirCopy -ByHash) $true 'identical dirs'
        [IO.File]::WriteAllText((Join-Path $dirCopy 'beta.txt'), "changed`n", [Text.UTF8Encoding]::new($false))
        Assert-Eq (Compare-FileDoDirs -Source $dirA -Target $dirCopy -ByHash) $false 'different dirs'
    }

    Assert-Case "$ModeName - move file with replace" {
        $mSrc = Join-Path $root 'move-src.tmp'
        $mDst = Join-Path $root 'move-dst.dat'
        [IO.File]::WriteAllText($mSrc, 'v1')
        [IO.File]::WriteAllText($mDst, 'old')
        Move-FileDoItem -Source $mSrc -Destination $mDst -Replace -Permanent
        Assert-Eq (Test-Path -LiteralPath $mSrc) $false 'source removed'
        Assert-Eq ([IO.File]::ReadAllText($mDst)) 'v1' 'destination overwritten'
    }

    Assert-Case "$ModeName - delete single and multi-target" {
        $d1 = Join-Path $root 'del1.txt'
        $d2 = Join-Path $root 'del2.txt'
        $dMissing = Join-Path $root 'del-missing.txt'
        [IO.File]::WriteAllText($d1, '1')
        [IO.File]::WriteAllText($d2, '2')
        Remove-FileDoItem -Path @($d1, $d2, $dMissing) -Permanent
        Assert-Eq (Test-Path -LiteralPath $d1) $false 'd1 removed'
        Assert-Eq (Test-Path -LiteralPath $d2) $false 'd2 removed'
    }

    Assert-Case "$ModeName - mkdir creates nested dirs idempotently" {
        $mk1 = Join-Path $root 'mk/nested/leaf'
        $mk2 = Join-Path $root 'mk/sibling'
        New-FileDoDirectory -Path @($mk1, $mk2)
        Assert-Eq (Test-Path -LiteralPath $mk1 -PathType Container) $true 'nested dir created'
        Assert-Eq (Test-Path -LiteralPath $mk2 -PathType Container) $true 'sibling dir created'
        New-FileDoDirectory -Path @($mk1, $mk2)
        Assert-Eq (Test-Path -LiteralPath $mk1 -PathType Container) $true 'existing dir idempotent'
    }

    Assert-Case "$ModeName - list files and dirs" {
        $subDir = Join-Path $dirA 'sub'
        New-FileDoDirectory -Path $subDir
        $fSub = Join-Path $subDir 'gamma.md'
        [IO.File]::WriteAllText($fSub, "gamma`n", [Text.UTF8Encoding]::new($false))

        $topTxt = @(Get-FileDoFiles -Path $dirA -Name '*.txt' -Depth 1)
        Assert-Eq $topTxt.Count 2 'top-level txt count'
        Assert-Eq ($topTxt[0].Name) 'alpha.txt' 'first sorted txt'

        $recAll = @(Get-FileDoFiles -Path $dirA)
        Assert-Eq $recAll.Count 3 'recursive file count'

        $dirs = @(Get-FileDoDirs -Path $dirA -Depth 1)
        Assert-Eq $dirs.Count 1 'direct subdir count'
        Assert-Eq ($dirs[0].Name) 'sub' 'direct subdir name'

        $alphaItem = Get-Item -LiteralPath $f1
        $subItem = Get-Item -LiteralPath $subDir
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
        Assert-Eq (Test-Path -LiteralPath $selfPath -PathType Leaf) $true 'self path exists'
    }

    Assert-Case "$ModeName - wait path exists and absent" {
        Assert-Eq (Wait-FileDoPath -Path $f1 -Condition exists -Timeout '2s') $true 'existing file'
        $absent = Join-Path $root 'never-created.tmp'
        Assert-Eq (Wait-FileDoPath -Path $absent -Condition absent -Timeout '2s') $true 'absent file'
    }

    Assert-Case "$ModeName - wait pid exited and wait duration" {
        $doneProc = Start-Process -FilePath 'cmd.exe' -ArgumentList '/c', 'exit' -WindowStyle Hidden -PassThru
        $doneProc.WaitForExit()
        $beforeRowCount = if (Test-Path -LiteralPath $env:FILEDO_CLI_STATS_LOG) { ([IO.File]::ReadAllLines($env:FILEDO_CLI_STATS_LOG)).Count } else { 0 }
        Assert-Eq (Wait-FileDoPid -ProcessId $doneProc.Id -Timeout '2s') $true 'exited pid'
        if ($ModeName -eq 'live') {
            $waitRows = @([IO.File]::ReadAllLines($env:FILEDO_CLI_STATS_LOG) | Select-Object -Skip $beforeRowCount | ForEach-Object { $_ | ConvertFrom-Json } | Where-Object { $_.operation -eq 'wait-pid' })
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
        [IO.File]::WriteAllText($mixedPath, $mixedContent, [Text.UTF8Encoding]::new($false))
        $emptyPath = Join-Path $root 'empty.txt'
        [IO.File]::WriteAllText($emptyPath, '', [Text.UTF8Encoding]::new($false))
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
        Assert-Eq ([Convert]::ToHexString([IO.File]::ReadAllBytes($wtPath))) ([Convert]::ToHexString([Text.UTF8Encoding]::new($false).GetBytes($payload))) 'exact initial bytes'
        Write-FileDoText -Path $wtPath -Content '!' -Append
        Assert-Eq ([IO.File]::ReadAllText($wtPath, [Text.UTF8Encoding]::new($false))) "hello`r`nworld!" 'appended exact'
        Write-FileDoText -Path $wtPath -Content 'replaced' -Replace
        Assert-Eq ([IO.File]::ReadAllText($wtPath, [Text.UTF8Encoding]::new($false))) 'replaced' 'replaced exact'
        $threwConflict = $false
        try { Write-FileDoText -Path $wtPath -Content 'nope' } catch { $threwConflict = $true }
        Assert-Eq $threwConflict $true 'existing file without -Replace/-Append throws'
        Write-FileDoText -Path $wtPath -Content '' -Replace
        Assert-Eq (Get-Item -LiteralPath $wtPath).Length 0L 'empty content writes 0 bytes'
    }

    Assert-Case "$ModeName - zip creation (flat + IncludeRoot) and archive list/extract (.msix)" {
        $zipPath = Join-Path $root 'bundle.zip'
        New-FileDoZip -Source $dirA -Destination $zipPath
        Assert-Eq (Test-Path -LiteralPath $zipPath -PathType Leaf) $true 'zip exists'
        $entries = @(Get-FileDoArchiveEntries -Path $zipPath)
        $names = @($entries | ForEach-Object { $_.Path })
        Assert-Eq ($names -contains 'alpha.txt') $true 'alpha.txt in flat zip'

        $msixPath = Join-Path $root 'sample.msix'
        Copy-FileDoItem -Source $zipPath -Destination $msixPath -Replace -Permanent
        $msixEntries = @(Get-FileDoArchiveEntries -Path $msixPath)
        Assert-Eq (@($msixEntries | ForEach-Object { $_.Path }) -contains 'alpha.txt') $true 'alpha.txt listed in .msix'
        $extracted = Join-Path $root 'extracted-alpha.txt'
        Expand-FileDoArchiveEntry -Archive $msixPath -Entry 'alpha.txt' -Destination $extracted -Replace
        Assert-Eq ([IO.File]::ReadAllText($extracted)) "alpha-token`n" 'extracted .msix entry content'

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
        [IO.File]::WriteAllText($target, "hello old-val world`n", [Text.UTF8Encoding]::new($false))
        [IO.File]::WriteAllText($oldF, 'old-val', [Text.UTF8Encoding]::new($false))
        [IO.File]::WriteAllText($newF, 'new-val', [Text.UTF8Encoding]::new($false))
        [void](Invoke-FileDoReplaceText -Path @($target) -OldFile $oldF -NewFile $newF -Expect '1' -NoUndo)
        Assert-Eq ([IO.File]::ReadAllText($target)) "hello new-val world`n" 'replaced text'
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
        }
        Invoke-ModeSuite -ModeName 'live' -DisableCli $false
    } else {
        Write-Host 'Live FileDO CLI absent on this host - running native fallback suite only.' -ForegroundColor Yellow
    }

    Invoke-ModeSuite -ModeName 'fallback' -DisableCli $true

    Assert-Case 'stats - one row per wrapper call, both engines' {
        $statsLog = Join-Path $work 'stats-case.jsonl'
        $probe = Join-Path $work 'stats-probe.txt'
        [IO.File]::WriteAllText($probe, 'stats')
        $env:FILEDO_CLI_STATS_LOG = $statsLog
        $env:FILEDO_CLI_EXE = ''
        foreach ($disable in @('', '1')) {
            $env:FILEDO_CLI_DISABLE = $disable
            Reset-FileDoCliCache
            [void](Get-FileDoSha256 -Path $probe -Upper)
        }
        $rows = @([IO.File]::ReadAllLines($statsLog) | ForEach-Object { $_ | ConvertFrom-Json })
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
        [IO.File]::WriteAllText($stubCmd, $stubBody + "`r`n", [Text.ASCIIEncoding]::new())

        $env:FILEDO_CLI_DISABLE = ''
        $env:FILEDO_CLI_EXE = $stubCmd
        Reset-FileDoCliCache

        $stubWarnings = @()
        $stubCli = Resolve-FileDoCli -WarningVariable stubWarnings
        Assert-Eq ($null -ne $stubCli) $true 'stub resolved via fallback'
        Assert-Eq $stubCli.Compact $false 'fallback recorded Compact=false'
        Assert-Eq $stubWarnings.Count 0 'compact fallback emitted no warnings'
        $stubProbe = Join-Path $stubDir 'p.txt'
        [IO.File]::WriteAllText($stubProbe, 'x')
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
        [IO.File]::WriteAllText($stubCmd, $stubBody + "`r`n", [Text.ASCIIEncoding]::new())

        $env:FILEDO_CLI_DISABLE = ''
        $env:FILEDO_CLI_EXE = $stubCmd
        Reset-FileDoCliCache

        $srcFile = Join-Path $stubDir 'payload.txt'
        [IO.File]::WriteAllText($srcFile, "protected-ok`n", [Text.UTF8Encoding]::new($false))
        $dstDir = Join-Path $stubDir 'protected-dir'
        [void][IO.Directory]::CreateDirectory($dstDir)

        Copy-FileDoItem -Source $srcFile -Destination $dstDir -Replace -Permanent
        Assert-Eq ([IO.File]::ReadAllText((Join-Path $dstDir 'payload.txt'))) "protected-ok`n" 'file copy to protected dir'

        $dstFile = Join-Path $dstDir 'renamed.txt'
        [IO.File]::WriteAllText($dstFile, "stale`n", [Text.UTF8Encoding]::new($false))
        Copy-FileDoItem -Source $srcFile -Destination $dstFile -Replace -Permanent
        Assert-Eq ([IO.File]::ReadAllText($dstFile)) "protected-ok`n" 'overwrite file in protected dir'

        $srcSub = Join-Path $stubDir 'src-sub'
        [void][IO.Directory]::CreateDirectory($srcSub)
        [IO.File]::WriteAllText((Join-Path $srcSub 'a.txt'), "sub-a`n", [Text.UTF8Encoding]::new($false))
        $dstSub = Join-Path $stubDir 'protected-sub'
        Copy-FileDoItem -Source $srcSub -Destination $dstSub -Replace -Permanent
        Assert-Eq ([IO.File]::ReadAllText((Join-Path $dstSub 'a.txt'))) "sub-a`n" 'dir copy to protected target'
    }
} finally {
    $env:FILEDO_CLI_DISABLE = $savedDisable
    $env:FILEDO_CLI_EXE = $savedExe
    $env:FILEDO_CLI_STATS_LOG = $savedStats
    $env:FILEDO_STATE_DIR = $savedState
    Reset-FileDoCliCache
    Remove-FileDoItem -Path $work -Permanent -IgnoreErrors
}

$summary = "passed=$script:Passed failed=$script:Failed"
if ($script:Failed -gt 0) {
    Exit-Verdict 'test-filedo-cli' 1 $summary
}
Exit-Verdict 'test-filedo-cli' 0 $summary
