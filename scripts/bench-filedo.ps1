<#
.SYNOPSIS
    Hand-run benchmark: every FileDO wrapper operation once through filedo and once natively.

.DESCRIPTION
    Runs each wrapper of scripts/lib/filedo-cli.ps1 on a fixture under temp/filedo-bench, first with
    FileDO, then with FILEDO_CLI_DISABLE=1, and compares time, exit code and answer. Prints a table
    and writes temp/logs/filedo-bench.json (D2HTML-0386). Not a gate. Exit 0 when every operation
    was measured (differences are data, not a failure), 2 when filedo is absent.
#>
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'lib/verdict.ps1')
. (Join-Path $PSScriptRoot 'lib/filedo-cli.ps1')

$repo = Split-Path -Parent $PSScriptRoot
$work = Join-Path $repo 'temp/filedo-bench'
$logs = Join-Path $repo 'temp/logs'
$rowsLog = Join-Path $logs 'filedo-bench-rows.jsonl'
$outPath = Join-Path $logs 'filedo-bench.json'
$utf8 = [Text.UTF8Encoding]::new($false)

Write-Subject 'bench-filedo' 'FileDO wrappers: filedo vs native'
$savedDisable = $env:FILEDO_CLI_DISABLE
$savedStats = $env:FILEDO_CLI_STATS_LOG
$savedState = $env:FILEDO_STATE_DIR
$env:FILEDO_STATE_DIR = Join-Path $work 'filedo-state'
[void][IO.Directory]::CreateDirectory($env:FILEDO_STATE_DIR)
$env:FILEDO_CLI_DISABLE = ''
Reset-FileDoCliCache
if ($null -eq (Resolve-FileDoCli)) {
    $env:FILEDO_CLI_DISABLE = $savedDisable
    $env:FILEDO_STATE_DIR = $savedState
    Exit-Verdict 'bench-filedo' 2 'filedo is absent'
}

function New-BenchFixture([string]$Root) {
    if (Test-Path -LiteralPath $Root) { Remove-Item -LiteralPath $Root -Recurse -Force } # native-guard: benchmark fixture and oracle
    $tree = Join-Path $Root 'tree'
    [void][IO.Directory]::CreateDirectory((Join-Path $tree 'sub'))
    foreach ($i in 1..20) { [IO.File]::WriteAllText((Join-Path $tree "f$i.txt"), "line $i`n", $utf8) } # native-guard: benchmark fixture and oracle
    [IO.File]::WriteAllText((Join-Path $tree 'sub/g.txt'), "gamma`n", $utf8) # native-guard: benchmark fixture and oracle
    Copy-Item -LiteralPath $tree -Destination (Join-Path $Root 'twin') -Recurse # native-guard: benchmark fixture and oracle
    foreach ($n in 'move.txt', 'del.txt') { [IO.File]::WriteAllText((Join-Path $Root $n), "x`n", $utf8) } # native-guard: benchmark fixture and oracle
    [IO.File]::WriteAllText((Join-Path $Root 'rep.txt'), "old-val`n", $utf8) # native-guard: benchmark fixture and oracle
    [IO.File]::WriteAllText((Join-Path $Root 'old.txt'), 'old-val', $utf8) # native-guard: benchmark fixture and oracle
    [IO.File]::WriteAllText((Join-Path $Root 'new.txt'), 'new-val', $utf8) # native-guard: benchmark fixture and oracle
    [IO.File]::WriteAllText((Join-Path $Root 'mixed.txt'), "a`r`nb`nc`r`n", $utf8) # native-guard: benchmark fixture and oracle
    [IO.File]::WriteAllBytes((Join-Path $Root 'a.bin'), [byte[]]@(0x4D, 0x5A, 0x90, 0x00, 0x03)) # native-guard: benchmark fixture and oracle
    [IO.File]::WriteAllText((Join-Path $Root 'd.json'), '{"a":{"b":42}}', $utf8) # native-guard: benchmark fixture and oracle
    New-Item -ItemType Junction -Path (Join-Path $Root 'jlink') -Target $tree | Out-Null
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [IO.Compression.ZipFile]::CreateFromDirectory($tree, (Join-Path $Root 'in.zip')) # native-guard: benchmark fixture and oracle
}

# Each case returns its answer as a string; equal strings mean the engines agree.
$cases = [ordered]@{
    'hash'            = { param($r) Get-FileDoSha256 -Path "$r/tree/f1.txt" }
    'hash-dir'        = { param($r)
        $m = Get-FileDoDirSha256Map -Path "$r/tree"
        ($m.Keys | Where-Object { -not [IO.Path]::IsPathRooted($_) } | Sort-Object | ForEach-Object { "$_=$($m[$_])" }) -join ';' }
    'copy'            = { param($r)
        Copy-FileDoItem -Source "$r/tree" -Destination "$r/copy" -Replace -Permanent
        @(Get-ChildItem -LiteralPath "$r/copy" -Recurse -File).Count } # native-guard: benchmark oracle
    'move'            = { param($r)
        Move-FileDoItem -Source "$r/move.txt" -Destination "$r/moved.txt" -Permanent
        "$(Test-Path "$r/move.txt") $(Test-Path "$r/moved.txt")" } # native-guard: benchmark oracle
    'delete'          = { param($r) Remove-FileDoItem -Path "$r/del.txt" -Permanent; "$(Test-Path "$r/del.txt")" } # native-guard: benchmark oracle
    'process-ids'     = { param($r) "$((Get-FileDoProcessIds -Name 'pwsh') -contains $PID)" }
    'process-path'    = { param($r) "$(Get-FileDoProcessPath -ProcessId $PID)".ToLowerInvariant() }
    'mkdir'           = { param($r) New-FileDoDirectory -Path "$r/made/leaf"; "$(Test-Path "$r/made/leaf")" } # native-guard: benchmark oracle
    'list-files'      = { param($r) @(Get-FileDoFiles -Path "$r/tree" | ForEach-Object { "$($_.RelativePath):$($_.SizeBytes)" } | Sort-Object) -join ';' }
    'list-dirs'       = { param($r) @(Get-FileDoDirs -Path "$r/tree" | ForEach-Object { $_.RelativePath }) -join ';' }
    'archive-list'    = { param($r) @(Get-FileDoArchiveEntries -Path "$r/in.zip" | Where-Object { -not $_.IsDir } | ForEach-Object { "$($_.Path):$($_.SizeBytes)" } | Sort-Object) -join ';' }
    'archive-extract' = { param($r)
        Expand-FileDoArchiveEntry -Archive "$r/in.zip" -Entry 'f1.txt' -Destination "$r/out.txt"
        [IO.File]::ReadAllText("$r/out.txt") } # native-guard: benchmark oracle
    'zip'             = { param($r)
        New-FileDoZip -Source "$r/tree" -Destination "$r/made.zip"
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $z = [IO.Compression.ZipFile]::OpenRead("$r/made.zip") # native-guard: benchmark oracle
        try { @($z.Entries | Where-Object { $_.Name } | ForEach-Object { $_.FullName -replace '\\', '/' } | Sort-Object) -join ';' } finally { $z.Dispose() } }
    'wait-pid'        = { param($r)
        $p = Start-Process -FilePath 'cmd.exe' -ArgumentList '/c', 'exit' -WindowStyle Hidden -PassThru
        $p.WaitForExit()
        "$(Wait-FileDoPid -ProcessId $p.Id -Timeout '2s')" }
    'wait-path'       = { param($r) "$(Wait-FileDoPath -Path "$r/tree/f1.txt" -Condition exists -Timeout '2s')" }
    'compare'         = { param($r) "$(Compare-FileDoDirs -Source "$r/tree" -Target "$r/twin" -ByHash)" }
    'text-info'       = { param($r) $d = Get-FileDoTextInfo -Path "$r/tree/f1.txt"; @($d.files).Count }
    'replace-text'    = { param($r)
        [void](Invoke-FileDoReplaceText -Path "$r/rep.txt" -OldFile "$r/old.txt" -NewFile "$r/new.txt" -Expect '1' -NoUndo)
        [IO.File]::ReadAllText("$r/rep.txt") } # native-guard: benchmark oracle
    'wait-duration'   = { param($r) Wait-FileDoDuration -Duration '20ms'; 'ok' }
    'process-stop'    = { param($r)
        $p = Start-Process -FilePath 'cmd.exe' -ArgumentList '/c', 'ping -n 10 127.0.0.1 >nul' -WindowStyle Hidden -PassThru
        try {
            Wait-FileDoDuration -Duration '50ms'
            $stopped = Stop-FileDoProcess -ProcessId $p.Id -Name 'cmd.exe' -Force
            "${stopped}:$($p.WaitForExit(2000))"
        } finally {
            if (-not $p.HasExited) { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue }
        } }
    'query-ports'     = { param($r)
        $listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 0)
        $listener.Start()
        try {
            $port = ([System.Net.IPEndPoint]$listener.LocalEndpoint).Port
            $hits = @(Get-FileDoListeningPorts -ProcessId $PID -Address '127.0.0.1' | Where-Object { $_.LocalPort -eq $port })
            @($hits | ForEach-Object { "$($_.Protocol):$($_.LocalAddress):<port>:$($_.ProcessId):$($_.State)" }) -join ';'
        } finally {
            $listener.Stop()
        } }
    'exists'          = { param($r)
        # Verify Resolve-FileDoPath parity in the same row; Test-FileDoPath emits the timed 'exists' stats row last.
        $resOk = Resolve-FileDoPath -Path "$r/tree/f1.txt"
        $resMiss = Resolve-FileDoPath -Path "$r/missing.txt"
        $tFile = Test-FileDoPath -Path "$r/tree/f1.txt" -PathType Leaf
        $tDir = Test-FileDoPath -Path "$r/tree" -PathType Container
        $tMiss = Test-FileDoPath -Path "$r/missing.txt"
        "$resOk|$resMiss|$tFile|$tDir|$tMiss".Replace($r, '<root>', [System.StringComparison]::OrdinalIgnoreCase).ToLowerInvariant() }
    'query-path'      = { param($r) "$(Get-FileDoCommandPath -Name 'pwsh')".ToLowerInvariant() }
    'read-text'       = { param($r) [Convert]::ToHexString([Text.UTF8Encoding]::new($false).GetBytes((Read-FileDoText -Path "$r/mixed.txt"))) }
    'write-text'      = { param($r)
        Write-FileDoText -Path "$r/wt.txt" -Content "hi`r`nbye" -Replace
        [Convert]::ToHexString([IO.File]::ReadAllBytes("$r/wt.txt")) } # native-guard: benchmark oracle
    'exists-many'     = { param($r)
        $m = Test-FileDoPaths -Path @("$r/tree/f1.txt", "$r/tree", "$r/missing.txt")
        "$($m["$r/tree/f1.txt"])|$($m["$r/tree"])|$($m["$r/missing.txt"])" }
    'file-info'       = { param($r)
        $fi = Get-FileDoFileInfo -Path "$r/a.bin"
        $ji = Get-FileDoFileInfo -Path "$r/jlink"
        $mi = Get-FileDoFileInfo -Path "$r/missing.txt"
        "$($fi.Type):$($fi.SizeBytes):$($fi.IsLink)|$($ji.Type):$($ji.IsLink)|$($null -eq $mi)" }
    'read-bytes'      = { param($r)
        [Convert]::ToHexString((Read-FileDoBytes -Path "$r/a.bin")) }
    'query-certificates' = { param($r)
        @(Get-FileDoCertificates -Store 'Root' -Scope 'machine' | ForEach-Object { $_.Thumbprint }) -join ';' }
    'task-show'       = { param($r)
        "$($null -eq (Get-FileDoTask -Name 'SZA_BENCH_NO_SUCH_TASK'))" }
    'task-register'   = { param($r)
        $t = Register-FileDoTask -Name 'SZA_BENCH_DRY_TASK' -Program 'cmd.exe' -Arguments @('/c', 'echo', 'ok') -Daily '02:00' -StartIn $r -Replace -DryRun
        "$($t.Name):$($t.DryRun):$($t.Replaces)" }
    'task-remove'     = { param($r)
        "$(Remove-FileDoTask -Name 'SZA_BENCH_NO_SUCH_TASK' -DryRun)" }
    'fetch-check'     = { param($r)
        $body = [Text.Encoding]::UTF8.GetBytes('bench-fetch')
        $listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 0)
        $listener.Start()
        $port = ([System.Net.IPEndPoint]$listener.LocalEndpoint).Port
        $job = Start-ThreadJob -ScriptBlock {
            param($l, $b)
            $c = $l.AcceptTcpClient()
            try {
                $s = $c.GetStream()
                $buf = New-Object byte[] 4096
                [void]$s.Read($buf, 0, $buf.Length)
                $h = "HTTP/1.1 200 OK`r`nContent-Type: text/plain`r`nContent-Length: $($b.Length)`r`nConnection: close`r`n`r`n"
                $hb = [Text.Encoding]::ASCII.GetBytes($h)
                $s.Write($hb, 0, $hb.Length)
                $s.Flush()
            } finally { $c.Close() }
        } -ArgumentList $listener, $body
        try {
            $res = Test-FileDoUrl -Uri "http://127.0.0.1:$port/b.txt" -Method HEAD -Timeout '3s'
            "$($res.StatusCode):$($res.Healthy):$($res.ContentLength)"
        } finally {
            $listener.Stop()
            $job | Wait-Job -Timeout 2 | Out-Null
            $job | Remove-Job -Force -ErrorAction SilentlyContinue
        } }
    'fetch-get'       = { param($r)
        $body = [Text.Encoding]::UTF8.GetBytes('bench-fetch')
        $want = ([Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($body))).ToLowerInvariant()
        $listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 0)
        $listener.Start()
        $port = ([System.Net.IPEndPoint]$listener.LocalEndpoint).Port
        $job = Start-ThreadJob -ScriptBlock {
            param($l, $b)
            $c = $l.AcceptTcpClient()
            try {
                $s = $c.GetStream()
                $buf = New-Object byte[] 4096
                [void]$s.Read($buf, 0, $buf.Length)
                $h = "HTTP/1.1 200 OK`r`nContent-Type: text/plain`r`nContent-Length: $($b.Length)`r`nConnection: close`r`n`r`n"
                $hb = [Text.Encoding]::ASCII.GetBytes($h)
                $s.Write($hb, 0, $hb.Length)
                $s.Write($b, 0, $b.Length)
                $s.Flush()
            } finally { $c.Close() }
        } -ArgumentList $listener, $body
        try {
            $res = Save-FileDoUrl -Uri "http://127.0.0.1:$port/b.txt" -Destination "$r/dl.txt" -Sha256 $want -Replace -Timeout '3s'
            "$($res.BytesWritten):$($res.Verified):$($res.Checksum)"
        } finally {
            $listener.Stop()
            $job | Wait-Job -Timeout 2 | Out-Null
            $job | Remove-Job -Force -ErrorAction SilentlyContinue
        } }
    'data-get'        = { param($r)
        $hit = Get-FileDoDataValue -Path "$r/d.json" -QueryPath 'a.b'
        $miss = Get-FileDoDataValue -Path "$r/d.json" -QueryPath 'a.missing'
        "$($hit.Found):$($hit.Value)|$($miss.Found)" }
    'run'             = { param($r)
        $res = Invoke-FileDoRun -Program 'cmd.exe' -Arguments @('/c', 'echo', 'ok-bench') -LogPath "$r/run.log"
        "$($res.ExitCode):$($res.Status)" }
}

$entries = @()
try {
    [void][IO.Directory]::CreateDirectory($logs)
    $env:FILEDO_CLI_STATS_LOG = $rowsLog
    foreach ($operation in $cases.Keys) {
        $run = @{}
        foreach ($engine in 'filedo', 'native') {
            $root = Join-Path $work $engine
            New-BenchFixture $root
            $env:FILEDO_CLI_DISABLE = if ($engine -eq 'native') { '1' } else { '' }
            Reset-FileDoCliCache
            [void](Resolve-FileDoCli) # the capability probe is not part of the measurement
            if (Test-Path -LiteralPath $rowsLog) { Remove-Item -LiteralPath $rowsLog -Force } # native-guard: benchmark fixture and oracle
            $answer = $null
            $failure = $null
            try { $answer = [string](& $cases[$operation] $root) } catch { $failure = $_.Exception.Message }
            $row = [IO.File]::ReadAllLines($rowsLog) | ForEach-Object { $_ | ConvertFrom-Json } | # native-guard: benchmark oracle
                Where-Object { $_.operation -eq $operation } | Select-Object -Last 1
            $run[$engine] = @{ Row = $row; Answer = "$answer".Replace($root, '<root>'); Error = $failure }
        }
        $entries += [pscustomobject][ordered]@{
            operation    = $operation
            filedoEngine = $run.filedo.Row.engine
            filedoMs     = $run.filedo.Row.ms
            nativeMs     = $run.native.Row.ms
            filedoExit   = $run.filedo.Row.exitCode
            nativeExit   = $run.native.Row.exitCode
            sameAnswer   = ($run.filedo.Answer -ceq $run.native.Answer)
            filedoAnswer = $run.filedo.Answer
            nativeAnswer = $run.native.Answer
            filedoError  = $run.filedo.Error
            nativeError  = $run.native.Error
        }
    }
} finally {
    $env:FILEDO_CLI_DISABLE = $savedDisable
    $env:FILEDO_CLI_STATS_LOG = $savedStats
    $env:FILEDO_STATE_DIR = $savedState
    Reset-FileDoCliCache
    if (Test-Path -LiteralPath $work) { Remove-Item -LiteralPath $work -Recurse -Force } # native-guard: benchmark fixture and oracle
}

[IO.File]::WriteAllText($outPath, (ConvertTo-Json -InputObject @($entries) -Depth 4), $utf8) # native-guard: benchmark oracle
$entries | Format-Table operation, filedoEngine, filedoMs, nativeMs, filedoExit, nativeExit, sameAnswer -AutoSize | Out-String -Width 160 | Write-Host
Exit-Verdict 'bench-filedo' 0 "$($entries.Count) operations -> $outPath"
