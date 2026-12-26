<#
.SYNOPSIS
    Shared FileDO CLI wrapper with capability probing, friction detection, and native fallbacks.

.DESCRIPTION
    Dot-sourced helper library for doc-html-translate automation scripts (D2HTML-0245).
    Works under both PowerShell 7 (pwsh) and Windows PowerShell 5.1 (powershell).
    Probes `filedo commands --compact --json` once per process (falling back silently to
    `commands --json` on older builds), appends `nohist` only on operations that advertise
    it in the manifest, appends `--json`, detects unexpected exit codes or JSON/exitCode
    mismatches with concrete fix hints, and falls back cleanly to native PowerShell/.NET
    operations when `filedo.exe` is absent (e.g. CI runners) or lacks the requested operation.
    Set FILEDO_CLI_DISABLE=1 to force native fallback, or FILEDO_CLI_FRICTION_LOG to a
    JSONL path to capture structured friction records.
    Every wrapper call appends one row {timestampUtc, operation, engine, ms, exitCode,
    fallbackReason} to FILEDO_CLI_STATS_LOG (default temp/logs/filedo-stats.jsonl).
    Verified by: scripts/test-filedo-cli.ps1
#>

if (-not (Get-Variable -Name 'FileDoCliProbed' -Scope Script -ErrorAction SilentlyContinue)) {
    $script:FileDoCliProbed = $false
}
if (-not (Get-Variable -Name 'FileDoCliCache' -Scope Script -ErrorAction SilentlyContinue)) {
    $script:FileDoCliCache = $null
}

function Reset-FileDoCliCache {
    $script:FileDoCliCache = $null
    $script:FileDoCliProbed = $false
}

function Write-FileDoStatsRow {
    param([string]$Operation, [string]$Engine, [double]$Ms, [int]$ExitCode, [string]$FallbackReason)
    try {
        $logPath = $env:FILEDO_CLI_STATS_LOG
        if ([string]::IsNullOrWhiteSpace($logPath)) {
            $logPath = Join-Path $PSScriptRoot '../../temp/logs/filedo-stats.jsonl'
        }
        $logPath = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($logPath)
        [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($logPath))
        $row = [ordered]@{
            timestampUtc   = [DateTime]::UtcNow.ToString('o')
            operation      = $Operation
            engine         = $Engine
            ms             = [Math]::Round($Ms, 1)
            exitCode       = $ExitCode
            fallbackReason = $FallbackReason
        }
        [IO.File]::AppendAllText($logPath, (($row | ConvertTo-Json -Compress) + "`n"), [Text.UTF8Encoding]::new($false))
    } catch {
        # Never turn statistics into a caller failure.
    }
}

function Get-FileDoStatsFrame {
    # Dynamic scoping: the innermost measured wrapper call on the stack, if any.
    Get-Variable -Name 'fileDoStatsFrame' -ValueOnly -ErrorAction Ignore
}

function Set-FileDoStatsNative([string]$Reason = '') {
    # Marks that the current call was answered natively (after a FileDO attempt, or as a no-op).
    $frame = Get-FileDoStatsFrame
    if ($null -eq $frame) { return }
    if (-not $Reason -and $frame.Engine -eq 'filedo') { $Reason = "filedo-exit-$($frame.ExitCode)" }
    $frame.Engine = 'native'
    $frame.Reason = $Reason
}

function Invoke-FileDoMeasured {
    param([string]$StatsOperation, [scriptblock]$StatsBody, $StatsArguments)
    $fileDoStatsFrame = @{ Engine = ''; ExitCode = 0; Reason = '' }
    $watch = [Diagnostics.Stopwatch]::StartNew()
    $done = $false
    try {
        & $StatsBody @StatsArguments
        $done = $true
    } finally {
        $watch.Stop()
        $engine = $fileDoStatsFrame.Engine
        $reason = $fileDoStatsFrame.Reason
        $code = $fileDoStatsFrame.ExitCode
        if ($engine -ne 'filedo') {
            $engine = 'native'
            $code = if ($done) { 0 } else { 1 }
            if (-not $reason) {
                $reason = if ($env:FILEDO_CLI_DISABLE -eq '1') { 'disabled' }
                    elseif ($null -eq (Resolve-FileDoCli)) { 'filedo-absent' }
                    else { 'operation-unsupported' }
            }
        }
        Write-FileDoStatsRow -Operation $StatsOperation -Engine $engine -Ms $watch.Elapsed.TotalMilliseconds -ExitCode $code -FallbackReason $reason
    }
}

function Write-FileDoFrictionRecord {
    param(
        [Parameter(Mandatory)][string]$Operation,
        [Parameter(Mandatory)][string[]]$Arguments,
        [Parameter(Mandatory)][int]$ExitCode,
        [Parameter(Mandatory)][string]$Friction,
        [string]$FixHint = '',
        [string]$RawTail = ''
    )

    $logPath = $env:FILEDO_CLI_FRICTION_LOG
    if ([string]::IsNullOrWhiteSpace($logPath)) { return }

    try {
        $dir = Split-Path -Parent $logPath
        if ($dir -and -not [IO.Directory]::Exists($dir)) {
            [void][IO.Directory]::CreateDirectory($dir)
        }
        $tail = if ($RawTail.Length -gt 600) { $RawTail.Substring($RawTail.Length - 600) } else { $RawTail }
        $row = [ordered]@{
            timestampUtc = [DateTime]::UtcNow.ToString('o')
            operation    = $Operation
            arguments    = @($Arguments)
            exitCode     = $ExitCode
            friction     = $Friction
            fixHint      = $FixHint
            outputTail   = $tail
        }
        $line = ($row | ConvertTo-Json -Compress -Depth 4) + [Environment]::NewLine
        [IO.File]::AppendAllText($logPath, $line, [Text.UTF8Encoding]::new($false))
    } catch {
        # Never turn friction telemetry into a caller failure.
    }
}

function Get-FileDoFrictionFixHint {
    param(
        [string]$Operation,
        [int]$ExitCode,
        [string]$FrictionText,
        [string]$RawText
    )

    $combined = "$FrictionText $RawText"
    if ($combined -match 'nohist|Expected --name with one non-empty value') {
        return "Accept/ignore 'nohist' across all FileDO command families (query/vd) or filter by 'commands --json' options."
    }
    if ($combined -match 'non-JSON|JSON parse|empty output') {
        return "Ensure 'filedo $Operation --json' emits a single valid JSON object on stdout even on errors."
    }
    if ($combined -match 'ExitCode mismatch') {
        return "Align process exitCode with the JSON payload 'exitCode' field for 'filedo $Operation'."
    }
    if ($ExitCode -eq 10) {
        return "Verify CLI argument order/flags for 'filedo $Operation' against 'filedo commands --json' and consider accepting standard option aliases."
    }
    return "Inspect 'filedo $Operation' failure (exit $ExitCode) and log a FileDO fix ticket if unexpected."
}

function Invoke-FileDoExe {
    # FileDO writes UTF-8; an OEM console (cp866) would damage non-ASCII paths in the answer.
    param(
        [Parameter(Mandatory)][string]$Exe,
        [Parameter(Mandatory)][string[]]$Arguments
    )
    $saved = $null
    try {
        $saved = [Console]::OutputEncoding
        [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
    } catch {
        $saved = $null
    }
    try {
        & $Exe @Arguments 2>&1
    } finally {
        if ($null -ne $saved) {
            try { [Console]::OutputEncoding = $saved } catch { }
        }
    }
}

function Resolve-FileDoCli {
    [CmdletBinding()]
    param()
    if ($env:FILEDO_CLI_DISABLE -eq '1') {
        return $null
    }
    if ($script:FileDoCliProbed) {
        return $script:FileDoCliCache
    }
    $script:FileDoCliProbed = $true

    $candidates = New-Object System.Collections.Generic.List[string]
    if (-not [string]::IsNullOrWhiteSpace($env:FILEDO_CLI_EXE)) {
        [void]$candidates.Add($env:FILEDO_CLI_EXE)
    }
    # An extensionless PATH 'filedo' (Git Bash shim) opens the "Select an app" dialog: keep an entry with an extension.
    $cmd = Get-Command filedo -CommandType Application -All -ErrorAction SilentlyContinue |
        Where-Object { $env:OS -ne 'Windows_NT' -or [IO.Path]::GetExtension($_.Source) } |
        Select-Object -First 1
    if ($cmd -and $cmd.Source) {
        [void]$candidates.Add($cmd.Source)
    }
    if (-not [string]::IsNullOrWhiteSpace($env:SZA_DELIVERY_ROOT)) {
        [void]$candidates.Add((Join-Path $env:SZA_DELIVERY_ROOT 'filedo.exe'))
    }
    [void]$candidates.Add('C:\GD\tc\SZA\_APP\filedo.exe')

    $exe = $null
    foreach ($c in $candidates) {
        if ($c -and (Test-Path -LiteralPath $c -PathType Leaf)) {
            $exe = $c
            break
        }
    }
    if (-not $exe) {
        $script:FileDoCliCache = $null
        return $null
    }

    $ops = New-Object 'System.Collections.Generic.HashSet[string]' ([System.StringComparer]::OrdinalIgnoreCase)
    $noHistOps = New-Object 'System.Collections.Generic.HashSet[string]' ([System.StringComparer]::OrdinalIgnoreCase)
    $opOptions = @{}
    $manifest = $null
    $probeArgs = @('commands', '--compact', '--json')
    try {
        $compactRaw = Invoke-FileDoExe -Exe $exe -Arguments $probeArgs
        $compactCode = $LASTEXITCODE
        $compactText = ($compactRaw | Out-String).Trim()
        if ($compactCode -eq 0 -and $compactText) {
            try {
                $candidate = $compactText | ConvertFrom-Json
                if ($candidate -and ($candidate.PSObject.Properties['families'] -or $candidate.PSObject.Properties['commands'])) {
                    $manifest = $candidate
                }
            } catch {
                $manifest = $null
            }
        }
        if ($null -eq $manifest) {
            $probeArgs = @('commands', '--json')
            $raw = Invoke-FileDoExe -Exe $exe -Arguments $probeArgs
            $code = $LASTEXITCODE
            $text = ($raw | Out-String).Trim()
            if ($code -ne 0 -or -not $text) {
                $friction = "friction on 'commands --json': exit=$code"
                $hint = "Ensure 'filedo commands --json' returns exit 0 and valid JSON."
                Write-Warning "[filedo-cli] $friction | fix: $hint"
                Write-FileDoFrictionRecord -Operation 'commands' -Arguments $probeArgs -ExitCode $code -Friction $friction -FixHint $hint -RawTail $text
                $script:FileDoCliCache = $null
                return $null
            }
            $manifest = $text | ConvertFrom-Json
        }
        if ($manifest.PSObject.Properties['families']) {
            foreach ($fam in @($manifest.families)) {
                foreach ($op in @($fam.operations)) {
                    if ($op.name) {
                        $opName = [string]$op.name
                        [void]$ops.Add($opName)
                        $optSet = New-Object 'System.Collections.Generic.HashSet[string]' ([System.StringComparer]::OrdinalIgnoreCase)
                        if ($op.PSObject.Properties['options']) {
                            foreach ($opt in @($op.options)) {
                                if ($null -ne $opt -and "$opt" -ne '') { [void]$optSet.Add([string]$opt) }
                            }
                            if ($optSet.Contains('nohist')) {
                                [void]$noHistOps.Add($opName)
                            }
                        }
                        $opOptions[$opName] = $optSet
                    }
                }
            }
        }
        if ($manifest.PSObject.Properties['commands']) {
            foreach ($c in @($manifest.commands)) {
                if ($c.name) {
                    $cName = [string]$c.name
                    [void]$ops.Add($cName)
                    if (-not $opOptions.ContainsKey($cName)) {
                        $cOptSet = New-Object 'System.Collections.Generic.HashSet[string]' ([System.StringComparer]::OrdinalIgnoreCase)
                        if ($c.PSObject.Properties['options']) {
                            foreach ($opt in @($c.options)) {
                                if ($null -ne $opt -and "$opt" -ne '') { [void]$cOptSet.Add([string]$opt) }
                            }
                        }
                        $opOptions[$cName] = $cOptSet
                    }
                }
            }
        }
    } catch {
        $probeCmd = $probeArgs -join ' '
        $friction = "friction probing '$exe $probeCmd': $($_.Exception.Message)"
        $hint = "Ensure 'filedo commands --json' outputs valid UTF-8 JSON."
        Write-Warning "[filedo-cli] $friction | fix: $hint"
        Write-FileDoFrictionRecord -Operation 'commands' -Arguments $probeArgs -ExitCode -1 -Friction $friction -FixHint $hint -RawTail $_.Exception.Message
        $script:FileDoCliCache = $null
        return $null
    }

    $script:FileDoCliCache = @{
        Exe        = $exe
        Ops        = $ops
        NoHistOps  = $noHistOps
        OpOptions  = $opOptions
        CliVersion = if ($manifest.PSObject.Properties['cliVersion']) { [string]$manifest.cliVersion } else { '' }
        Compact    = ($probeArgs -contains '--compact')
    }
    return $script:FileDoCliCache
}

function Test-FileDoCliOperation {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Name
    )
    $cli = Resolve-FileDoCli
    if ($null -eq $cli) { return $false }
    return $cli.Ops.Contains($Name)
}

function Test-FileDoCliOption {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Operation,
        [Parameter(Mandatory)][string]$Option
    )
    $cli = Resolve-FileDoCli
    if ($null -eq $cli -or -not $cli.OpOptions) { return $false }
    foreach ($k in $cli.OpOptions.Keys) {
        if ([string]::Equals($k, $Operation, [System.StringComparison]::OrdinalIgnoreCase)) {
            return $cli.OpOptions[$k].Contains($Option)
        }
    }
    return $false
}

function Invoke-FileDoJson {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Operation,
        [Parameter(Mandatory)][string[]]$Arguments,
        [int[]]$AllowExitCodes = @(0)
    )
    $cli = Resolve-FileDoCli
    if ($null -eq $cli -or -not $cli.Ops.Contains($Operation)) {
        return [pscustomobject]@{
            Available = $false
            Ok        = $false
            ExitCode  = -1
            Json      = $null
            Raw       = ''
            Friction  = $null
            FixHint   = $null
        }
    }

    $argv = New-Object System.Collections.Generic.List[string]
    foreach ($a in $Arguments) {
        if ($null -ne $a -and $a -ne '') { [void]$argv.Add([string]$a) }
    }
    if ($cli.NoHistOps.Contains($Operation) -and ($argv -notcontains 'nohist') -and ($argv -notcontains 'no_history')) {
        [void]$argv.Add('nohist')
    }
    if ($argv -notcontains '--json') {
        [void]$argv.Add('--json')
    }

    $callWatch = [Diagnostics.Stopwatch]::StartNew()
    $rawLines = @(Invoke-FileDoExe -Exe $cli.Exe -Arguments @($argv.ToArray()))
    $exitCode = $LASTEXITCODE
    $frame = Get-FileDoStatsFrame
    if ($null -ne $frame) {
        $frame.Engine = 'filedo'
        $frame.ExitCode = $exitCode
    } else {
        # A direct caller, outside the measured wrappers.
        Write-FileDoStatsRow -Operation $Operation -Engine 'filedo' -Ms $callWatch.Elapsed.TotalMilliseconds -ExitCode $exitCode -FallbackReason ''
    }
    $rawText = ($rawLines | ForEach-Object { [string]$_ }) -join "`n"
    $lastLine = @($rawLines | ForEach-Object { ([string]$_).Trim() } | Where-Object { $_ }) | Select-Object -Last 1

    $parsed = $null
    $parseErr = $null
    if ($lastLine -and $lastLine.StartsWith('{')) {
        try {
            $parsed = $lastLine | ConvertFrom-Json
        } catch {
            $parseErr = $_.Exception.Message
        }
    } elseif ($lastLine) {
        $parseErr = "non-JSON output: $lastLine"
    } else {
        $parseErr = 'empty output'
    }

    $friction = $null
    if ($parseErr) {
        $friction = "JSON parse friction on '$Operation' (exit $exitCode): $parseErr"
    } elseif ($parsed.PSObject.Properties['exitCode'] -and [int]$parsed.exitCode -ne $exitCode) {
        $friction = "ExitCode mismatch on '$Operation': process=$exitCode json=$($parsed.exitCode)"
    } elseif ($AllowExitCodes -notcontains $exitCode) {
        $msg = if ($parsed.PSObject.Properties['message'] -and $parsed.message) { [string]$parsed.message } else { $lastLine }
        $friction = "Command '$Operation' exited $($exitCode): $msg"
    }

    $fixHint = $null
    if ($friction) {
        $fixHint = Get-FileDoFrictionFixHint -Operation $Operation -ExitCode $exitCode -FrictionText $friction -RawText $rawText
        Write-Warning "[filedo-cli] $friction | fix: $fixHint"
        Write-FileDoFrictionRecord -Operation $Operation -Arguments $argv.ToArray() -ExitCode $exitCode -Friction $friction -FixHint $fixHint -RawTail $rawText
    }

    $ok = ($AllowExitCodes -contains $exitCode) -and ($null -ne $parsed)
    return [pscustomobject]@{
        Available = $true
        Ok        = $ok
        ExitCode  = $exitCode
        Json      = $parsed
        Raw       = $rawText
        Friction  = $friction
        FixHint   = $fixHint
    }
}

function ConvertTo-FileDoFullPath([string]$Path) {
    if ([IO.Path]::IsPathRooted($Path)) {
        return [IO.Path]::GetFullPath($Path)
    }
    return [IO.Path]::GetFullPath((Join-Path (Get-Location).Path $Path))
}

function ConvertTo-FileDoQuotedArg([string]$Arg) {
    if ($null -eq $Arg -or $Arg.Length -eq 0) { return '""' }
    if ($Arg -notmatch '[\s"]') { return $Arg }
    $sb = New-Object System.Text.StringBuilder
    [void]$sb.Append('"')
    $bs = 0
    foreach ($ch in $Arg.ToCharArray()) {
        if ($ch -eq '\') {
            $bs++
        } elseif ($ch -eq '"') {
            [void]$sb.Append('\', $bs * 2 + 1)
            [void]$sb.Append('"')
            $bs = 0
        } else {
            if ($bs -gt 0) { [void]$sb.Append('\', $bs); $bs = 0 }
            [void]$sb.Append($ch)
        }
    }
    if ($bs -gt 0) { [void]$sb.Append('\', $bs * 2) }
    [void]$sb.Append('"')
    return $sb.ToString()
}

function Invoke-FileDoStdinJson {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Operation,
        [Parameter(Mandatory)][string[]]$Arguments,
        [Parameter(Mandatory)][AllowEmptyString()][string]$StdinText,
        [int[]]$AllowExitCodes = @(0)
    )
    $cli = Resolve-FileDoCli
    if ($null -eq $cli -or -not $cli.Ops.Contains($Operation)) {
        return [pscustomobject]@{
            Available = $false
            Ok        = $false
            ExitCode  = -1
            Json      = $null
            Raw       = ''
            Friction  = $null
            FixHint   = $null
        }
    }

    $argv = New-Object System.Collections.Generic.List[string]
    foreach ($a in $Arguments) {
        if ($null -ne $a -and $a -ne '') { [void]$argv.Add([string]$a) }
    }
    if ($cli.NoHistOps.Contains($Operation) -and ($argv -notcontains 'nohist') -and ($argv -notcontains 'no_history')) {
        [void]$argv.Add('nohist')
    }
    if ($argv -notcontains '--json') {
        [void]$argv.Add('--json')
    }

    $utf8 = New-Object System.Text.UTF8Encoding($false)
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $cli.Exe
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardInput = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    if ($psi.PSObject.Properties['StandardOutputEncoding']) { $psi.StandardOutputEncoding = $utf8 }
    if ($psi.PSObject.Properties['StandardErrorEncoding']) { $psi.StandardErrorEncoding = $utf8 }
    if ($psi.PSObject.Properties['ArgumentList']) {
        foreach ($a in $argv) { [void]$psi.ArgumentList.Add($a) }
    } else {
        $psi.Arguments = (@($argv | ForEach-Object { ConvertTo-FileDoQuotedArg $_ }) -join ' ')
    }

    $callWatch = [Diagnostics.Stopwatch]::StartNew()
    $proc = [System.Diagnostics.Process]::Start($psi)
    try {
        $outTask = $proc.StandardOutput.ReadToEndAsync()
        $errTask = $proc.StandardError.ReadToEndAsync()
        $bytes = $utf8.GetBytes($StdinText)
        if ($bytes.Length -gt 0) {
            $proc.StandardInput.BaseStream.Write($bytes, 0, $bytes.Length)
            $proc.StandardInput.BaseStream.Flush()
        }
        $proc.StandardInput.BaseStream.Close()
        $proc.WaitForExit()
        $stdOut = $outTask.GetAwaiter().GetResult()
        $stdErr = $errTask.GetAwaiter().GetResult()
        $exitCode = [int]$proc.ExitCode
    } finally {
        $proc.Dispose()
    }
    $callWatch.Stop()

    $frame = Get-FileDoStatsFrame
    if ($null -ne $frame) {
        $frame.Engine = 'filedo'
        $frame.ExitCode = $exitCode
    } else {
        Write-FileDoStatsRow -Operation $Operation -Engine 'filedo' -Ms $callWatch.Elapsed.TotalMilliseconds -ExitCode $exitCode -FallbackReason ''
    }

    $rawText = if ($stdErr) { "$stdOut`n$stdErr" } else { $stdOut }
    $lastLine = @($stdOut -split "`r?`n" | ForEach-Object { $_.Trim() } | Where-Object { $_ }) | Select-Object -Last 1

    $parsed = $null
    $parseErr = $null
    if ($lastLine -and $lastLine.StartsWith('{')) {
        try {
            $parsed = $lastLine | ConvertFrom-Json
        } catch {
            $parseErr = $_.Exception.Message
        }
    } elseif ($lastLine) {
        $parseErr = "non-JSON output: $lastLine"
    } else {
        $parseErr = 'empty output'
    }

    $friction = $null
    if ($parseErr) {
        $friction = "JSON parse friction on '$Operation' (exit $exitCode): $parseErr"
    } elseif ($parsed.PSObject.Properties['exitCode'] -and [int]$parsed.exitCode -ne $exitCode) {
        $friction = "ExitCode mismatch on '$Operation': process=$exitCode json=$($parsed.exitCode)"
    } elseif ($AllowExitCodes -notcontains $exitCode) {
        $msg = if ($parsed.PSObject.Properties['message'] -and $parsed.message) { [string]$parsed.message } else { $lastLine }
        $friction = "Command '$Operation' exited $($exitCode): $msg"
    }

    $fixHint = $null
    if ($friction) {
        $fixHint = Get-FileDoFrictionFixHint -Operation $Operation -ExitCode $exitCode -FrictionText $friction -RawText $rawText
        Write-Warning "[filedo-cli] $friction | fix: $fixHint"
        Write-FileDoFrictionRecord -Operation $Operation -Arguments $argv.ToArray() -ExitCode $exitCode -Friction $friction -FixHint $fixHint -RawTail $rawText
    }

    $ok = ($AllowExitCodes -contains $exitCode) -and ($null -ne $parsed)
    return [pscustomobject]@{
        Available = $true
        Ok        = $ok
        ExitCode  = $exitCode
        Json      = $parsed
        Raw       = $rawText
        Friction  = $friction
        FixHint   = $fixHint
    }
}

function ConvertFrom-FileDoModTime($Value) {
    if ($null -eq $Value -or "$Value" -eq '') {
        return @{
            Local = [datetime]::MinValue
            Utc   = [datetime]::SpecifyKind([datetime]::MinValue, [DateTimeKind]::Utc)
        }
    }
    # PowerShell 7 ConvertFrom-Json already yields [datetime] with full 100-ns ticks;
    # stringifying it first via [string] would drop fractional seconds.
    if ($Value -is [datetime]) {
        return @{ Local = $Value.ToLocalTime(); Utc = $Value.ToUniversalTime() }
    }
    if ($Value -is [datetimeoffset]) {
        return @{ Local = $Value.LocalDateTime; Utc = $Value.UtcDateTime }
    }
    $dto = [datetimeoffset]::Parse(
        [string]$Value,
        [System.Globalization.CultureInfo]::InvariantCulture,
        [System.Globalization.DateTimeStyles]::RoundtripKind
    )
    return @{ Local = $dto.LocalDateTime; Utc = $dto.UtcDateTime }
}

function ConvertFrom-FileDoTimeoutMs([string]$Timeout) {
    if ($Timeout -match '^(\d+(?:\.\d+)?)ms$') { return [int][Math]::Round([double]$Matches[1]) }
    if ($Timeout -match '^(\d+(?:\.\d+)?)s$') { return [int][Math]::Round([double]$Matches[1] * 1000) }
    if ($Timeout -match '^(\d+(?:\.\d+)?)m$') { return [int][Math]::Round([double]$Matches[1] * 60000) }
    return 10000
}

function Get-FileDoSha256 {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path,
        [switch]$Upper
    )
    $full = ConvertTo-FileDoFullPath $Path
    $res = Invoke-FileDoJson -Operation 'hash' -Arguments @('hash', $full)
    if ($res.Available) {
        if (-not $res.Ok -or -not $res.Json.data -or -not $res.Json.data.hash) {
            throw "filedo hash failed for '$Path' (exit $($res.ExitCode)): $($res.Friction)"
        }
        $hex = [string]$res.Json.data.hash
        if ($Upper) { return $hex.ToUpperInvariant() }
        return $hex.ToLowerInvariant()
    }
    $hex = (Get-FileHash -LiteralPath $full -Algorithm SHA256).Hash
    if ($Upper) { return $hex.ToUpperInvariant() }
    return $hex.ToLowerInvariant()
}

function Get-FileDoDirSha256Map {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path,
        [switch]$Upper
    )
    $full = ConvertTo-FileDoFullPath $Path
    $map = @{}
    $res = Invoke-FileDoJson -Operation 'hash' -Arguments @('hash', $full)
    if ($res.Available) {
        if (-not $res.Ok -or -not $res.Json.data) {
            throw "filedo hash failed for folder '$Path' (exit $($res.ExitCode)): $($res.Friction)"
        }
        foreach ($entry in @($res.Json.data.files)) {
            if (-not $entry -or -not $entry.path -or -not $entry.hash) { continue }
            $rel = ([string]$entry.path) -replace '\\', '/'
            $hex = [string]$entry.hash
            $hex = if ($Upper) { $hex.ToUpperInvariant() } else { $hex.ToLowerInvariant() }
            $map[$rel] = $hex
            $abs = [IO.Path]::GetFullPath((Join-Path $full ($rel -replace '/', '\')))
            $map[$abs] = $hex
        }
        return $map
    }

    if (Test-Path -LiteralPath $full -PathType Container) {
        $basePrefix = $full.TrimEnd('\', '/') + '\'
        foreach ($f in (Get-ChildItem -LiteralPath $full -Recurse -File)) {
            $rel = if ($f.FullName.StartsWith($basePrefix, [System.StringComparison]::OrdinalIgnoreCase)) {
                $f.FullName.Substring($basePrefix.Length) -replace '\\', '/'
            } else {
                $f.Name
            }
            $hex = (Get-FileHash -LiteralPath $f.FullName -Algorithm SHA256).Hash
            $hex = if ($Upper) { $hex.ToUpperInvariant() } else { $hex.ToLowerInvariant() }
            $map[$rel] = $hex
            $map[$f.FullName] = $hex
        }
    }
    return $map
}

function Copy-FileDoItem {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Source,
        [Parameter(Mandatory)][string]$Destination,
        [switch]$Replace,
        [switch]$Permanent
    )
    $srcFull = ConvertTo-FileDoFullPath $Source
    $dstFull = ConvertTo-FileDoFullPath $Destination

    if (Test-FileDoCliOperation 'copy') {
        $srcIsDir = Test-Path -LiteralPath $srcFull -PathType Container
        if ($srcIsDir) {
            if (-not (Test-Path -LiteralPath $dstFull -PathType Container)) {
                [void][IO.Directory]::CreateDirectory($dstFull)
            }
        } else {
            $dstParent = if (Test-Path -LiteralPath $dstFull -PathType Container) { $dstFull } else { Split-Path -Parent $dstFull }
            if ($dstParent -and -not (Test-Path -LiteralPath $dstParent -PathType Container)) {
                [void][IO.Directory]::CreateDirectory($dstParent)
            }
        }

        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('copy')
        [void]$argsList.Add($srcFull)
        [void]$argsList.Add($dstFull)
        if ($Replace) { [void]$argsList.Add('replace') }
        if ($Permanent) { [void]$argsList.Add('--permanent') }
        # Keep exit-12 fallback only for older FileDO builds (FILEDO-0476 verified exit 0 dry-run on 2612242211).
        $allow = if ($Replace) { @(0, 12) } else { @(0, 2, 12) }
        $res = Invoke-FileDoJson -Operation 'copy' -Arguments $argsList.ToArray() -AllowExitCodes $allow
        if ($res.ExitCode -eq 12) {
            $reason = if ($res.Json -and $res.Json.PSObject.Properties['message'] -and $res.Json.message) { [string]$res.Json.message } else { 'refusing protected target' }
            Write-Host "[filedo-cli] filedo copy refused protected target '$Destination' (exit 12: $reason); falling back to native Copy-Item" -ForegroundColor Yellow
        } elseif (-not $res.Ok) {
            throw "filedo copy failed '$Source' -> '$Destination' (exit $($res.ExitCode)): $($res.Friction)"
        } else {
            return
        }
    }

    if ((Get-FileDoStatsFrame) -and (Get-FileDoStatsFrame).Engine -eq 'filedo') { Set-FileDoStatsNative }
    if (Test-Path -LiteralPath $srcFull -PathType Container) {
        if (-not (Test-Path -LiteralPath $dstFull -PathType Container)) {
            [void][IO.Directory]::CreateDirectory($dstFull)
        }
        foreach ($item in @(Get-ChildItem -LiteralPath $srcFull -Force)) {
            Copy-Item -LiteralPath $item.FullName -Destination $dstFull -Recurse -Force:$Replace
        }
    } else {
        $dstParent = if (Test-Path -LiteralPath $dstFull -PathType Container) { $dstFull } else { Split-Path -Parent $dstFull }
        if ($dstParent -and -not (Test-Path -LiteralPath $dstParent -PathType Container)) {
            [void][IO.Directory]::CreateDirectory($dstParent)
        }
        Copy-Item -LiteralPath $srcFull -Destination $dstFull -Force:$Replace
    }
}

function Move-FileDoItem {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Source,
        [Parameter(Mandatory)][string]$Destination,
        [switch]$Replace,
        [switch]$Permanent
    )
    $srcFull = ConvertTo-FileDoFullPath $Source
    $dstFull = ConvertTo-FileDoFullPath $Destination

    $dstParent = Split-Path -Parent $dstFull
    if ($dstParent -and -not (Test-Path -LiteralPath $dstParent -PathType Container)) {
        [void][IO.Directory]::CreateDirectory($dstParent)
    }

    if (Test-FileDoCliOperation 'move') {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('move')
        [void]$argsList.Add($srcFull)
        [void]$argsList.Add($dstFull)
        [void]$argsList.Add('--yes')
        if ($Replace) { [void]$argsList.Add('--replace') }
        if ($Permanent) {
            [void]$argsList.Add('--permanent')
            if (Test-FileDoCliOption -Operation 'move' -Option '--no-undo') {
                [void]$argsList.Add('--no-undo')
            }
        }
        $res = Invoke-FileDoJson -Operation 'move' -Arguments $argsList.ToArray() -AllowExitCodes @(0)
        if (-not $res.Ok) {
            throw "filedo move failed '$Source' -> '$Destination' (exit $($res.ExitCode)): $($res.Friction)"
        }
        return
    }

    Move-Item -LiteralPath $srcFull -Destination $dstFull -Force:$Replace
}

function Remove-FileDoItem {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string[]]$Path,
        [switch]$Permanent,
        [switch]$IgnoreErrors
    )
    $existing = New-Object System.Collections.Generic.List[string]
    foreach ($p in $Path) {
        if ([string]::IsNullOrWhiteSpace($p)) { continue }
        $full = ConvertTo-FileDoFullPath $p
        if (Test-Path -LiteralPath $full) {
            [void]$existing.Add($full)
        }
    }
    if ($existing.Count -eq 0) {
        Set-FileDoStatsNative 'no-op'
        return
    }

    if (Test-FileDoCliOperation 'delete') {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('delete')
        foreach ($full in $existing) {
            [void]$argsList.Add($full)
        }
        [void]$argsList.Add('--yes')
        if ($Permanent) {
            [void]$argsList.Add('--permanent')
            if (Test-FileDoCliOption -Operation 'delete' -Option '--no-undo') {
                [void]$argsList.Add('--no-undo')
            }
        }
        $res = Invoke-FileDoJson -Operation 'delete' -Arguments $argsList.ToArray() -AllowExitCodes @(0, 11)
        $remaining = @($existing | Where-Object { Test-Path -LiteralPath $_ })
        if ($remaining.Count -eq 0 -and ($res.Ok -or $res.ExitCode -eq 11)) {
            return
        }
        if ($IgnoreErrors) {
            Set-FileDoStatsNative
            foreach ($rem in $remaining) {
                Remove-Item -LiteralPath $rem -Recurse -Force -ErrorAction SilentlyContinue
            }
            return
        }
        throw "filedo delete failed for '$($remaining -join ', ')' (exit $($res.ExitCode)): $($res.Friction)"
    }

    foreach ($full in $existing) {
        if ($IgnoreErrors) {
            Remove-Item -LiteralPath $full -Recurse -Force -ErrorAction SilentlyContinue
        } else {
            Remove-Item -LiteralPath $full -Recurse -Force
        }
    }
}

function Get-FileDoProcessIds {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Name
    )
    $exeName = if ($Name.EndsWith('.exe', [System.StringComparison]::OrdinalIgnoreCase)) { $Name } else { "$Name.exe" }
    $res = Invoke-FileDoJson -Operation 'query processes' -Arguments @('query', 'processes', '--name', $exeName)
    if ($res.Available -and $res.Ok -and $res.Json.data) {
        $pids = New-Object System.Collections.Generic.List[int]
        foreach ($proc in @($res.Json.data.processes)) {
            if ($proc -and $null -ne $proc.pid) {
                [void]$pids.Add([int]$proc.pid)
            }
        }
        return ,$pids.ToArray()
    }
    if ($res.Available) { Set-FileDoStatsNative }
    $short = [IO.Path]::GetFileNameWithoutExtension($Name)
    $native = @(Get-Process -Name $short -ErrorAction SilentlyContinue | ForEach-Object { [int]$_.Id })
    return ,$native
}

function Test-FileDoProcessRunning {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Name
    )
    return ((Get-FileDoProcessIds -Name $Name).Count -gt 0)
}

function Get-FileDoProcessPath {
    [CmdletBinding()]
    param(
        [int]$ProcessId = $PID
    )
    if (Test-FileDoCliOperation 'query processes') {
        $res = Invoke-FileDoJson -Operation 'query processes' -Arguments @('query', 'processes', '--pid', [string]$ProcessId) -AllowExitCodes @(0, 10)
        if ($res.Available -and $res.ExitCode -eq 0 -and $res.Ok -and $res.Json.data) {
            $proc = @($res.Json.data.processes) | Where-Object { $_ -and [int]$_.pid -eq $ProcessId } | Select-Object -First 1
            if ($proc -and $proc.PSObject.Properties['path'] -and -not [string]::IsNullOrWhiteSpace([string]$proc.path)) {
                return [string]$proc.path
            }
        }
    }
    if ((Get-FileDoStatsFrame) -and (Get-FileDoStatsFrame).Engine -eq 'filedo') { Set-FileDoStatsNative }
    $p = Get-Process -Id $ProcessId -ErrorAction SilentlyContinue
    if ($p -and $p.Path) { return [string]$p.Path }
    return $null
}

function New-FileDoDirectory {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string[]]$Path
    )
    $missing = New-Object System.Collections.Generic.List[string]
    $seen = New-Object 'System.Collections.Generic.HashSet[string]' ([System.StringComparer]::OrdinalIgnoreCase)
    foreach ($p in $Path) {
        if ([string]::IsNullOrWhiteSpace($p)) { continue }
        $full = ConvertTo-FileDoFullPath $p
        if ($seen.Contains($full)) { continue }
        [void]$seen.Add($full)
        if (-not (Test-Path -LiteralPath $full -PathType Container)) {
            [void]$missing.Add($full)
        }
    }
    if ($missing.Count -eq 0) {
        Set-FileDoStatsNative 'no-op'
        return
    }

    if (Test-FileDoCliOperation 'mkdir') {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('mkdir')
        foreach ($m in $missing) { [void]$argsList.Add($m) }
        if (Test-FileDoCliOption -Operation 'mkdir' -Option '--permanent') {
            [void]$argsList.Add('--permanent')
        } elseif (Test-FileDoCliOption -Operation 'mkdir' -Option '--no-undo') {
            [void]$argsList.Add('--no-undo')
        }
        $res = Invoke-FileDoJson -Operation 'mkdir' -Arguments $argsList.ToArray() -AllowExitCodes @(0, 12)
        if ($res.ExitCode -eq 12) {
            $reason = if ($res.Json -and $res.Json.PSObject.Properties['message'] -and $res.Json.message) { [string]$res.Json.message } else { 'refusing protected target' }
            Write-Host "[filedo-cli] filedo mkdir refused protected target '$($missing -join ', ')' (exit 12: $reason); falling back to native CreateDirectory" -ForegroundColor Yellow
        } elseif (-not $res.Ok) {
            throw "filedo mkdir failed for '$($missing -join ', ')' (exit $($res.ExitCode)): $($res.Friction)"
        } else {
            return
        }
    }

    if ((Get-FileDoStatsFrame) -and (Get-FileDoStatsFrame).Engine -eq 'filedo') { Set-FileDoStatsNative }
    foreach ($m in $missing) {
        [void][IO.Directory]::CreateDirectory($m)
    }
}

function Get-FileDoFiles {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path,
        [string]$Name = '',
        [int]$Depth = 0,
        [ValidateSet('', 'name', 'size', 'mtime')][string]$Sort = '',
        [switch]$Descending
    )
    $full = ConvertTo-FileDoFullPath $Path
    if (-not (Test-Path -LiteralPath $full -PathType Container)) {
        Set-FileDoStatsNative 'no-op'
        return @()
    }

    if (Test-FileDoCliOperation 'list') {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('list')
        [void]$argsList.Add($full)
        if (-not [string]::IsNullOrWhiteSpace($Name)) {
            [void]$argsList.Add('--name')
            [void]$argsList.Add($Name)
        }
        if ($Depth -gt 0 -and (Test-FileDoCliOption -Operation 'list' -Option '--depth')) {
            [void]$argsList.Add('--depth')
            [void]$argsList.Add([string]$Depth)
        }
        if (-not [string]::IsNullOrWhiteSpace($Sort)) {
            [void]$argsList.Add('--sort')
            [void]$argsList.Add($Sort)
            if ($Descending) { [void]$argsList.Add('--desc') } else { [void]$argsList.Add('--asc') }
        }
        $res = Invoke-FileDoJson -Operation 'list' -Arguments $argsList.ToArray() -AllowExitCodes @(0)
        if ($res.Available -and $res.Ok -and $res.Json.data) {
            $items = New-Object System.Collections.Generic.List[object]
            $rawList = if ($res.Json.data.PSObject.Properties['files']) { @($res.Json.data.files) } elseif ($res.Json.data.PSObject.Properties['entries']) { @($res.Json.data.entries | Where-Object { -not $_.isDir }) } else { @() }
            foreach ($entry in $rawList) {
                if (-not $entry -or -not $entry.path) { continue }
                $rel = ([string]$entry.path) -replace '\\', '/'
                if ($Depth -gt 0 -and -not (Test-FileDoCliOption -Operation 'list' -Option '--depth')) {
                    if (($rel.Split('/')).Count -gt $Depth) { continue }
                }
                $abs = [IO.Path]::GetFullPath((Join-Path $full ($rel -replace '/', '\')))
                $mt = ConvertFrom-FileDoModTime $(if ($entry.PSObject.Properties['modTime']) { $entry.modTime } else { $null })
                [void]$items.Add([pscustomobject]@{
                    FullName         = $abs
                    RelativePath     = $rel
                    Name             = [IO.Path]::GetFileName($abs)
                    BaseName         = [IO.Path]::GetFileNameWithoutExtension($abs)
                    DirectoryName    = Split-Path -Parent $abs
                    SizeBytes        = if ($entry.PSObject.Properties['sizeBytes'] -and $null -ne $entry.sizeBytes) { [long]$entry.sizeBytes } else { 0L }
                    LastWriteTime    = $mt.Local
                    LastWriteTimeUtc = $mt.Utc
                })
            }
            return $items.ToArray()
        }
    }

    if ((Get-FileDoStatsFrame) -and (Get-FileDoStatsFrame).Engine -eq 'filedo') { Set-FileDoStatsNative }
    $basePrefix = $full.TrimEnd('\', '/') + '\'
    $gciParams = @{ LiteralPath = $full; File = $true; ErrorAction = 'SilentlyContinue' }
    if ($Depth -ne 1) { $gciParams['Recurse'] = $true }
    if (-not [string]::IsNullOrWhiteSpace($Name)) { $gciParams['Filter'] = $Name }
    $raw = @(Get-ChildItem @gciParams)
    $mapped = New-Object System.Collections.Generic.List[object]
    foreach ($f in $raw) {
        $rel = if ($f.FullName.StartsWith($basePrefix, [System.StringComparison]::OrdinalIgnoreCase)) {
            $f.FullName.Substring($basePrefix.Length) -replace '\\', '/'
        } else {
            $f.Name
        }
        if ($Depth -gt 0 -and ($rel.Split('/')).Count -gt $Depth) { continue }
        [void]$mapped.Add([pscustomobject]@{
            FullName         = $f.FullName
            RelativePath     = $rel
            Name             = $f.Name
            BaseName         = $f.BaseName
            DirectoryName    = $f.DirectoryName
            SizeBytes        = [long]$f.Length
            LastWriteTime    = $f.LastWriteTime
            LastWriteTimeUtc = $f.LastWriteTimeUtc
        })
    }
    $arr = $mapped.ToArray()
    switch ($Sort) {
        'size'  { $arr = @($arr | Sort-Object -Property SizeBytes -Descending:$Descending) }
        'mtime' { $arr = @($arr | Sort-Object -Property LastWriteTimeUtc -Descending:$Descending) }
        'name'  { $arr = @($arr | Sort-Object -Property RelativePath -Descending:$Descending) }
        default { $arr = @($arr | Sort-Object -Property RelativePath) }
    }
    return $arr
}

function Get-FileDoDirs {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path,
        [string]$Name = '',
        [int]$Depth = 1
    )
    $full = ConvertTo-FileDoFullPath $Path
    if (-not (Test-Path -LiteralPath $full -PathType Container)) {
        Set-FileDoStatsNative 'no-op'
        return @()
    }

    if ((Test-FileDoCliOperation 'list') -and (Test-FileDoCliOption -Operation 'list' -Option '--dirs')) {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('list')
        [void]$argsList.Add($full)
        [void]$argsList.Add('--dirs')
        if (-not [string]::IsNullOrWhiteSpace($Name)) {
            [void]$argsList.Add('--name')
            [void]$argsList.Add($Name)
        }
        if ($Depth -gt 0 -and (Test-FileDoCliOption -Operation 'list' -Option '--depth')) {
            [void]$argsList.Add('--depth')
            [void]$argsList.Add([string]$Depth)
        }
        $res = Invoke-FileDoJson -Operation 'list' -Arguments $argsList.ToArray() -AllowExitCodes @(0)
        if ($res.Available -and $res.Ok -and $res.Json.data) {
            $items = New-Object System.Collections.Generic.List[object]
            foreach ($entry in @($res.Json.data.entries)) {
                if (-not $entry -or -not $entry.path) { continue }
                $rel = ([string]$entry.path) -replace '\\', '/'
                if ($Depth -gt 0 -and ($rel.Split('/')).Count -gt $Depth) { continue }
                $abs = [IO.Path]::GetFullPath((Join-Path $full ($rel -replace '/', '\')))
                $mt = ConvertFrom-FileDoModTime $(if ($entry.PSObject.Properties['modTime']) { $entry.modTime } else { $null })
                [void]$items.Add([pscustomobject]@{
                    FullName         = $abs
                    RelativePath     = $rel
                    Name             = if ($entry.PSObject.Properties['name'] -and $entry.name) { [string]$entry.name } else { [IO.Path]::GetFileName($abs) }
                    LastWriteTime    = $mt.Local
                    LastWriteTimeUtc = $mt.Utc
                })
            }
            return $items.ToArray()
        }
    }

    if ((Get-FileDoStatsFrame) -and (Get-FileDoStatsFrame).Engine -eq 'filedo') { Set-FileDoStatsNative }
    $basePrefix = $full.TrimEnd('\', '/') + '\'
    $gciParams = @{ LiteralPath = $full; Directory = $true; ErrorAction = 'SilentlyContinue' }
    if ($Depth -ne 1) { $gciParams['Recurse'] = $true }
    if (-not [string]::IsNullOrWhiteSpace($Name)) { $gciParams['Filter'] = $Name }
    $mapped = New-Object System.Collections.Generic.List[object]
    foreach ($d in @(Get-ChildItem @gciParams)) {
        $rel = if ($d.FullName.StartsWith($basePrefix, [System.StringComparison]::OrdinalIgnoreCase)) {
            $d.FullName.Substring($basePrefix.Length) -replace '\\', '/'
        } else {
            $d.Name
        }
        if ($Depth -gt 0 -and ($rel.Split('/')).Count -gt $Depth) { continue }
        [void]$mapped.Add([pscustomobject]@{
            FullName         = $d.FullName
            RelativePath     = $rel
            Name             = $d.Name
            LastWriteTime    = $d.LastWriteTime
            LastWriteTimeUtc = $d.LastWriteTimeUtc
        })
    }
    return @($mapped.ToArray() | Sort-Object -Property RelativePath)
}

function Get-FileDoArchiveEntries {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path
    )
    $full = ConvertTo-FileDoFullPath $Path
    if (Test-FileDoCliOperation 'archive list') {
        $res = Invoke-FileDoJson -Operation 'archive list' -Arguments @('archive', 'list', $full) -AllowExitCodes @(0)
        if ($res.Available) {
            if (-not $res.Ok -or -not $res.Json.data) {
                throw "filedo archive list failed for '$Path' (exit $($res.ExitCode)): $($res.Friction)"
            }
            $items = New-Object System.Collections.Generic.List[object]
            foreach ($e in @($res.Json.data.entries)) {
                if (-not $e -or -not $e.path) { continue }
                $ep = ([string]$e.path) -replace '\\', '/'
                [void]$items.Add([pscustomobject]@{
                    Path      = $ep
                    IsDir     = [bool]$e.dir
                    SizeBytes = if ($e.PSObject.Properties['uncompressedSize'] -and $null -ne $e.uncompressedSize) { [long]$e.uncompressedSize } else { 0L }
                })
            }
            return $items.ToArray()
        }
    }

    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $items = New-Object System.Collections.Generic.List[object]
    $zip = [System.IO.Compression.ZipFile]::OpenRead($full)
    try {
        foreach ($e in $zip.Entries) {
            $p = $e.FullName -replace '\\', '/'
            [void]$items.Add([pscustomobject]@{
                Path      = $p
                IsDir     = $p.EndsWith('/')
                SizeBytes = [long]$e.Length
            })
        }
    } finally {
        $zip.Dispose()
    }
    return $items.ToArray()
}

function Expand-FileDoArchiveEntry {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Archive,
        [Parameter(Mandatory)][string]$Entry,
        [Parameter(Mandatory)][string]$Destination,
        [switch]$Replace
    )
    $arcFull = ConvertTo-FileDoFullPath $Archive
    $dstFull = ConvertTo-FileDoFullPath $Destination
    $dstParent = Split-Path -Parent $dstFull
    if ($dstParent -and -not (Test-Path -LiteralPath $dstParent -PathType Container)) {
        [void][IO.Directory]::CreateDirectory($dstParent)
    }

    if (Test-FileDoCliOperation 'archive extract') {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('archive')
        [void]$argsList.Add('extract')
        [void]$argsList.Add($arcFull)
        [void]$argsList.Add('--entry')
        [void]$argsList.Add($Entry)
        [void]$argsList.Add('--out')
        [void]$argsList.Add($dstFull)
        if ($Replace) { [void]$argsList.Add('--replace') }
        if (Test-FileDoCliOption -Operation 'archive extract' -Option '--no-undo') {
            [void]$argsList.Add('--no-undo')
        }
        $res = Invoke-FileDoJson -Operation 'archive extract' -Arguments $argsList.ToArray() -AllowExitCodes @(0)
        if ($res.Available) {
            if (-not $res.Ok -or -not (Test-Path -LiteralPath $dstFull -PathType Leaf)) {
                throw "filedo archive extract failed for '$Entry' from '$Archive' (exit $($res.ExitCode)): $($res.Friction)"
            }
            return
        }
    }

    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [System.IO.Compression.ZipFile]::OpenRead($arcFull)
    try {
        $item = $zip.GetEntry($Entry)
        if (-not $item) {
            $alt = $Entry -replace '/', '\'
            $item = $zip.GetEntry($alt)
        }
        if (-not $item) {
            throw "entry '$Entry' not found in '$Archive'"
        }
        if (-not $Replace -and (Test-Path -LiteralPath $dstFull)) {
            throw "destination '$Destination' already exists"
        }
        $inStream = $item.Open()
        try {
            $outStream = [IO.File]::Open($dstFull, [IO.FileMode]::Create, [IO.FileAccess]::Write)
            try { $inStream.CopyTo($outStream) } finally { $outStream.Dispose() }
        } finally {
            $inStream.Dispose()
        }
    } finally {
        $zip.Dispose()
    }
}

function New-FileDoZip {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Source,
        [Parameter(Mandatory)][string]$Destination,
        [switch]$IncludeRoot
    )
    $srcFull = ConvertTo-FileDoFullPath $Source
    $dstFull = ConvertTo-FileDoFullPath $Destination
    $dstParent = Split-Path -Parent $dstFull
    if ($dstParent -and -not (Test-Path -LiteralPath $dstParent -PathType Container)) {
        [void][IO.Directory]::CreateDirectory($dstParent)
    }
    if (Test-Path -LiteralPath $dstFull) {
        Remove-FileDoItem -Path $dstFull -Permanent
    }

    $canBackup = (Test-FileDoCliOperation 'backup') -and (-not $IncludeRoot -or (Test-FileDoCliOption -Operation 'backup' -Option '--include-root'))
    if ($canBackup) {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('backup')
        [void]$argsList.Add($srcFull)
        [void]$argsList.Add('to')
        [void]$argsList.Add($dstFull)
        if ($IncludeRoot) { [void]$argsList.Add('--include-root') }
        [void]$argsList.Add('y')
        $res = Invoke-FileDoJson -Operation 'backup' -Arguments $argsList.ToArray()
        if ($res.Ok -and (Test-Path -LiteralPath $dstFull -PathType Leaf)) {
            return
        }
        throw "filedo backup failed '$Source' -> '$Destination' (exit $($res.ExitCode)): $($res.Friction)"
    }

    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [System.IO.Compression.ZipFile]::CreateFromDirectory(
        $srcFull,
        $dstFull,
        [System.IO.Compression.CompressionLevel]::Optimal,
        [bool]$IncludeRoot
    )
}

function Wait-FileDoPid {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][int]$ProcessId,
        [string]$Timeout = '10s'
    )
    $hasAllowMissing = Test-FileDoCliOption -Operation 'wait' -Option '--allow-missing'
    $argsList = New-Object System.Collections.Generic.List[string]
    [void]$argsList.Add('wait')
    [void]$argsList.Add('--pid')
    [void]$argsList.Add([string]$ProcessId)
    if ($hasAllowMissing) {
        [void]$argsList.Add('--allow-missing')
    }
    [void]$argsList.Add('--timeout')
    [void]$argsList.Add($Timeout)
    # Older FileDO builds without --allow-missing exit 11 when the PID already exited.
    $allow = if ($hasAllowMissing) { @(0, 2) } else { @(0, 2, 11) }
    $res = Invoke-FileDoJson -Operation 'wait' -Arguments $argsList.ToArray() -AllowExitCodes $allow
    if ($res.Available) {
        if ($hasAllowMissing) { return ($res.ExitCode -eq 0) }
        return ($res.ExitCode -eq 0 -or $res.ExitCode -eq 11)
    }
    try {
        $p = Get-Process -Id $ProcessId -ErrorAction SilentlyContinue
        if (-not $p) { return $true }
        return $p.WaitForExit((ConvertFrom-FileDoTimeoutMs $Timeout))
    } catch {
        return $true
    }
}

function Wait-FileDoPath {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path,
        [Parameter(Mandatory)][ValidateSet('exists', 'absent', 'stable', 'unlocked')][string]$Condition,
        [string]$Timeout = '10s'
    )
    $full = ConvertTo-FileDoFullPath $Path
    $res = Invoke-FileDoJson -Operation 'wait' -Arguments @('wait', $full, "--$Condition", '--timeout', $Timeout) -AllowExitCodes @(0, 2)
    if ($res.Available) {
        return ($res.ExitCode -eq 0)
    }
    $deadline = [datetime]::UtcNow.AddMilliseconds((ConvertFrom-FileDoTimeoutMs $Timeout))
    while ([datetime]::UtcNow -lt $deadline) {
        $exists = Test-Path -LiteralPath $full
        if ($Condition -eq 'exists' -and $exists) { return $true }
        if ($Condition -eq 'absent' -and -not $exists) { return $true }
        if ($Condition -eq 'stable' -and $exists) { return $true }
        if ($Condition -eq 'unlocked' -and $exists) { return $true }
        Start-Sleep -Milliseconds 100
    }
    return $false
}

function Compare-FileDoDirs {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Source,
        [Parameter(Mandatory)][string]$Target,
        [switch]$ByHash
    )
    $srcFull = ConvertTo-FileDoFullPath $Source
    $dstFull = ConvertTo-FileDoFullPath $Target
    if (Test-FileDoCliOperation 'compare') {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('compare')
        [void]$argsList.Add($srcFull)
        [void]$argsList.Add($dstFull)
        [void]$argsList.Add('--strict')
        if ($ByHash) { [void]$argsList.Add('--by-hash') }
        $res = Invoke-FileDoJson -Operation 'compare' -Arguments $argsList.ToArray() -AllowExitCodes @(0, 1)
        if (-not $res.Ok) {
            throw "filedo compare failed '$Source' vs '$Target' (exit $($res.ExitCode)): $($res.Friction)"
        }
        return ($res.ExitCode -eq 0)
    }
    $a = Get-FileDoDirSha256Map -Path $srcFull
    $b = Get-FileDoDirSha256Map -Path $dstFull
    $aRel = @($a.Keys | Where-Object { -not [IO.Path]::IsPathRooted($_) } | Sort-Object)
    $bRel = @($b.Keys | Where-Object { -not [IO.Path]::IsPathRooted($_) } | Sort-Object)
    if ($aRel.Count -ne $bRel.Count) { return $false }
    for ($i = 0; $i -lt $aRel.Count; $i++) {
        if ($aRel[$i] -ne $bRel[$i] -or $a[$aRel[$i]] -ne $b[$bRel[$i]]) { return $false }
    }
    return $true
}

function Get-FileDoTextInfo {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path,
        [switch]$OnlyMixed,
        [switch]$OnlyIssues
    )
    $full = ConvertTo-FileDoFullPath $Path
    $argsList = New-Object System.Collections.Generic.List[string]
    [void]$argsList.Add('text-info')
    [void]$argsList.Add($full)
    if ($OnlyMixed) { [void]$argsList.Add('--only-mixed') }
    if ($OnlyIssues) { [void]$argsList.Add('--only-issues') }
    $res = Invoke-FileDoJson -Operation 'text-info' -Arguments $argsList.ToArray() -AllowExitCodes @(0)
    if ($res.Available) {
        if (-not $res.Ok) {
            throw "filedo text-info failed for '$Path' (exit $($res.ExitCode)): $($res.Friction)"
        }
        return $res.Json.data
    }

    $items = New-Object System.Collections.Generic.List[object]
    $targets = if (Test-Path -LiteralPath $full -PathType Container) {
        @(Get-ChildItem -LiteralPath $full -Recurse -File)
    } elseif (Test-Path -LiteralPath $full -PathType Leaf) {
        @(Get-Item -LiteralPath $full)
    } else {
        @()
    }
    foreach ($f in $targets) {
        $raw = [IO.File]::ReadAllText($f.FullName)
        $hasCrLf = $raw.Contains("`r`n")
        $hasBareLf = ($raw -replace "`r`n", '').Contains("`n")
        $mixed = ($hasCrLf -and $hasBareLf)
        $eol = if ($mixed) { 'mixed' } elseif ($hasCrLf) { 'crlf' } elseif ($hasBareLf) { 'lf' } else { 'none' }
        if ($OnlyMixed -and -not $mixed) { continue }
        [void]$items.Add([pscustomobject]@{
            path     = $f.FullName
            lineEnd  = $eol
            mixedEol = $mixed
        })
    }
    return [pscustomobject]@{ files = $items.ToArray() }
}

function Invoke-FileDoReplaceText {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string[]]$Path,
        [Parameter(Mandatory)][string]$OldFile,
        [Parameter(Mandatory)][string]$NewFile,
        [string]$Expect = '',
        [switch]$DryRun,
        [switch]$NoUndo
    )
    $oldFull = ConvertTo-FileDoFullPath $OldFile
    $newFull = ConvertTo-FileDoFullPath $NewFile

    if (Test-FileDoCliOperation 'replace-text') {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('replace-text')
        foreach ($p in $Path) {
            [void]$argsList.Add((ConvertTo-FileDoFullPath $p))
        }
        [void]$argsList.Add('--old-file')
        [void]$argsList.Add($oldFull)
        [void]$argsList.Add('--new-file')
        [void]$argsList.Add($newFull)
        if (-not [string]::IsNullOrWhiteSpace($Expect)) {
            [void]$argsList.Add('--expect')
            [void]$argsList.Add($Expect)
        }
        if ($DryRun) { [void]$argsList.Add('--dry-run') }
        if ($NoUndo -and (Test-FileDoCliOption -Operation 'replace-text' -Option '--no-undo')) {
            [void]$argsList.Add('--no-undo')
        }
        $res = Invoke-FileDoJson -Operation 'replace-text' -Arguments $argsList.ToArray() -AllowExitCodes @(0)
        if (-not $res.Ok) {
            throw "filedo replace-text failed (exit $($res.ExitCode)): $($res.Friction)"
        }
        return $res.Json.data
    }

    $oldText = [IO.File]::ReadAllText($oldFull)
    $newText = [IO.File]::ReadAllText($newFull)
    $total = 0
    foreach ($p in $Path) {
        $full = ConvertTo-FileDoFullPath $p
        $raw = [IO.File]::ReadAllText($full)
        $idx = 0
        $count = 0
        while (($idx = $raw.IndexOf($oldText, $idx, [System.StringComparison]::Ordinal)) -ge 0) {
            $count++
            $idx += $oldText.Length
        }
        if ($Expect -and $Expect -ne 'all') {
            $want = [int]$Expect
            if ($count -ne $want) {
                throw "replace-text expected $want match(es) in '$p', found $count"
            }
        } elseif ($count -eq 0) {
            throw "replace-text found 0 matches in '$p'"
        }
        $total += $count
        if (-not $DryRun) {
            $updated = $raw.Replace($oldText, $newText)
            [IO.File]::WriteAllText($full, $updated, [Text.UTF8Encoding]::new($false))
        }
    }
    return [pscustomobject]@{ replacements = $total; dryRun = [bool]$DryRun }
}

function Wait-FileDoDuration {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Duration
    )
    if ((Test-FileDoCliOperation 'wait') -and (Test-FileDoCliOption -Operation 'wait' -Option '--for')) {
        $res = Invoke-FileDoJson -Operation 'wait' -Arguments @('wait', '--for', $Duration) -AllowExitCodes @(0)
        if ($res.Available) {
            if (-not $res.Ok) {
                throw "filedo wait --for '$Duration' failed (exit $($res.ExitCode)): $($res.Friction)"
            }
            return
        }
    }
    Start-Sleep -Milliseconds (ConvertFrom-FileDoTimeoutMs $Duration)
}

function Stop-FileDoProcess {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][int]$ProcessId,
        [string]$Name = '',
        [switch]$Force,
        [switch]$DryRun
    )
    $canStop = (Test-FileDoCliOperation 'process stop') -and
        (-not $Force -or (Test-FileDoCliOption -Operation 'process stop' -Option '--force')) -and
        (-not $DryRun -or (Test-FileDoCliOption -Operation 'process stop' -Option '--dry-run'))
    if ($canStop) {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('process')
        [void]$argsList.Add('stop')
        [void]$argsList.Add('--pid')
        [void]$argsList.Add([string]$ProcessId)
        if (-not [string]::IsNullOrWhiteSpace($Name)) {
            [void]$argsList.Add('--name')
            [void]$argsList.Add($Name)
        }
        if ($Force) { [void]$argsList.Add('--force') }
        if ($DryRun) { [void]$argsList.Add('--dry-run') }
        $res = Invoke-FileDoJson -Operation 'process stop' -Arguments $argsList.ToArray() -AllowExitCodes @(0, 11)
        if ($res.Available) {
            if ($res.ExitCode -eq 11) { return $false }
            if (-not $res.Ok) {
                throw "filedo process stop failed for PID $ProcessId (exit $($res.ExitCode)): $($res.Friction)"
            }
            return $true
        }
    }

    $p = Get-Process -Id $ProcessId -ErrorAction SilentlyContinue
    if (-not $p) { return $false }
    if (-not [string]::IsNullOrWhiteSpace($Name)) {
        $want = [IO.Path]::GetFileNameWithoutExtension($Name)
        if (-not [string]::Equals($p.ProcessName, $want, [System.StringComparison]::OrdinalIgnoreCase)) {
            throw "process stop refused PID $ProcessId`: expected '$want', running '$($p.ProcessName)'"
        }
    }
    if ($DryRun) { return $true }
    try {
        Stop-Process -Id $ProcessId -Force:$Force -ErrorAction Stop
        return $true
    } catch {
        if (-not (Get-Process -Id $ProcessId -ErrorAction SilentlyContinue)) { return $false }
        throw
    }
}

function Get-FileDoListeningPorts {
    [CmdletBinding()]
    param(
        [int]$ProcessId = 0,
        [string]$Address = ''
    )
    $canPorts = (Test-FileDoCliOperation 'query ports') -and
        (Test-FileDoCliOption -Operation 'query ports' -Option '--listen') -and
        ($ProcessId -le 0 -or (Test-FileDoCliOption -Operation 'query ports' -Option '--pid')) -and
        ([string]::IsNullOrWhiteSpace($Address) -or (Test-FileDoCliOption -Operation 'query ports' -Option '--address'))
    if ($canPorts) {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('query')
        [void]$argsList.Add('ports')
        [void]$argsList.Add('--listen')
        if (Test-FileDoCliOption -Operation 'query ports' -Option '--protocol') {
            [void]$argsList.Add('--protocol')
            [void]$argsList.Add('tcp')
        }
        if ($ProcessId -gt 0) {
            [void]$argsList.Add('--pid')
            [void]$argsList.Add([string]$ProcessId)
        }
        if (-not [string]::IsNullOrWhiteSpace($Address)) {
            [void]$argsList.Add('--address')
            [void]$argsList.Add($Address)
        }
        $res = Invoke-FileDoJson -Operation 'query ports' -Arguments $argsList.ToArray() -AllowExitCodes @(0)
        if ($res.Available -and $res.Ok -and $res.Json.data) {
            $items = New-Object System.Collections.Generic.List[object]
            foreach ($entry in @($res.Json.data.ports)) {
                if (-not $entry) { continue }
                $proto = ([string]$entry.protocol).ToLowerInvariant()
                if ($proto -and $proto -ne 'tcp') { continue }
                [void]$items.Add([pscustomobject]@{
                    Protocol     = 'tcp'
                    LocalAddress = [string]$entry.localAddress
                    LocalPort    = [int]$entry.localPort
                    ProcessId    = [int]$entry.pid
                    State        = [string]$entry.state
                })
            }
            return @($items.ToArray() | Sort-Object -Property LocalPort, LocalAddress, ProcessId)
        }
    }

    if ((Get-FileDoStatsFrame) -and (Get-FileDoStatsFrame).Engine -eq 'filedo') { Set-FileDoStatsNative }
    $native = @(Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue)
    if ($ProcessId -gt 0) {
        $native = @($native | Where-Object { [int]$_.OwningProcess -eq $ProcessId })
    }
    if (-not [string]::IsNullOrWhiteSpace($Address)) {
        $native = @($native | Where-Object { [string]::Equals([string]$_.LocalAddress, $Address, [System.StringComparison]::OrdinalIgnoreCase) })
    }
    $mapped = New-Object System.Collections.Generic.List[object]
    foreach ($c in $native) {
        [void]$mapped.Add([pscustomobject]@{
            Protocol     = 'tcp'
            LocalAddress = [string]$c.LocalAddress
            LocalPort    = [int]$c.LocalPort
            ProcessId    = [int]$c.OwningProcess
            State        = 'LISTEN'
        })
    }
    return @($mapped.ToArray() | Sort-Object -Property LocalPort, LocalAddress, ProcessId)
}

function Test-FileDoPath {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path,
        [ValidateSet('Any', 'Leaf', 'Container')][string]$PathType = 'Any'
    )
    $full = ConvertTo-FileDoFullPath $Path
    if (Test-FileDoCliOperation 'exists') {
        $res = Invoke-FileDoJson -Operation 'exists' -Arguments @('exists', $full) -AllowExitCodes @(0)
        if ($res.Available) {
            if (-not $res.Ok -or -not $res.Json.data) {
                throw "filedo exists failed for '$Path' (exit $($res.ExitCode)): $($res.Friction)"
            }
            $entry = @($res.Json.data.paths) | Select-Object -First 1
            if (-not $entry -or -not [bool]$entry.exists) { return $false }
            switch ($PathType) {
                'Leaf'      { return ([string]$entry.kind -eq 'file') }
                'Container' { return ([string]$entry.kind -eq 'folder') }
                default     { return $true }
            }
        }
    }
    return [bool](Test-Path -LiteralPath $full -PathType $PathType)
}

function Resolve-FileDoPath {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path
    )
    $full = ConvertTo-FileDoFullPath $Path
    if ((Test-FileDoCliOperation 'exists') -and (Test-FileDoCliOption -Operation 'exists' -Option '--resolve')) {
        $res = Invoke-FileDoJson -Operation 'exists' -Arguments @('exists', $full, '--resolve') -AllowExitCodes @(0)
        if ($res.Available) {
            if (-not $res.Ok -or -not $res.Json.data) {
                throw "filedo exists --resolve failed for '$Path' (exit $($res.ExitCode)): $($res.Friction)"
            }
            $entry = @($res.Json.data.paths) | Select-Object -First 1
            if (-not $entry -or -not [bool]$entry.exists) { return $null }
            if ($entry.PSObject.Properties['finalPath'] -and -not [string]::IsNullOrWhiteSpace([string]$entry.finalPath)) {
                return [string]$entry.finalPath
            }
            return [string]$entry.path
        }
    }
    if (Test-Path -LiteralPath $full) {
        return (Resolve-Path -LiteralPath $full).ProviderPath
    }
    return $null
}

function Get-FileDoCommandPath {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Name
    )
    if (Test-FileDoCliOperation 'query path') {
        $res = Invoke-FileDoJson -Operation 'query path' -Arguments @('query', 'path', $Name) -AllowExitCodes @(0, 10)
        if ($res.Available -and $res.ExitCode -eq 0 -and $res.Ok -and $res.Json.data -and $res.Json.data.PSObject.Properties['matches']) {
            $matchesList = @($res.Json.data.matches)
            if ($matchesList.Count -eq 0) { return $null }
            $winner = @($matchesList | Where-Object { $_.PSObject.Properties['wins'] -and [bool]$_.wins }) | Select-Object -First 1
            if (-not $winner) { $winner = $matchesList[0] }
            if ($winner -and $winner.PSObject.Properties['path'] -and -not [string]::IsNullOrWhiteSpace([string]$winner.path)) {
                return [string]$winner.path
            }
            return $null
        }
    }
    if ((Get-FileDoStatsFrame) -and (Get-FileDoStatsFrame).Engine -eq 'filedo') { Set-FileDoStatsNative }
    $cmd = Get-Command -Name $Name -CommandType Application -All -ErrorAction SilentlyContinue |
        Where-Object { $env:OS -ne 'Windows_NT' -or [IO.Path]::GetExtension($_.Source) } |
        Select-Object -First 1
    if ($cmd -and $cmd.Source) { return [string]$cmd.Source }
    return $null
}

function Read-FileDoText {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path,
        [int]$Head = 0,
        [int]$Tail = 0,
        [string]$Lines = ''
    )
    $full = ConvertTo-FileDoFullPath $Path
    $canRead = (Test-FileDoCliOperation 'read-text') -and
        (Test-FileDoCliOption -Operation 'read-text' -Option '--keep-eol') -and
        (Test-FileDoCliOption -Operation 'read-text' -Option '--only') -and
        ($Head -le 0 -or (Test-FileDoCliOption -Operation 'read-text' -Option '--head')) -and
        ($Tail -le 0 -or (Test-FileDoCliOption -Operation 'read-text' -Option '--tail')) -and
        ([string]::IsNullOrWhiteSpace($Lines) -or (Test-FileDoCliOption -Operation 'read-text' -Option '--lines'))
    if ($canRead) {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('read-text')
        [void]$argsList.Add($full)
        [void]$argsList.Add('--keep-eol')
        [void]$argsList.Add('--only')
        [void]$argsList.Add('text')
        if ($Head -gt 0) {
            [void]$argsList.Add('--head')
            [void]$argsList.Add([string]$Head)
        } elseif ($Tail -gt 0) {
            [void]$argsList.Add('--tail')
            [void]$argsList.Add([string]$Tail)
        } elseif (-not [string]::IsNullOrWhiteSpace($Lines)) {
            [void]$argsList.Add('--lines')
            [void]$argsList.Add($Lines)
        }
        $res = Invoke-FileDoJson -Operation 'read-text' -Arguments $argsList.ToArray() -AllowExitCodes @(0)
        if ($res.Available) {
            if (-not $res.Ok -or -not $res.Json.data) {
                throw "filedo read-text failed for '$Path' (exit $($res.ExitCode)): $($res.Friction)"
            }
            return [string]$res.Json.data.text
        }
    }

    $raw = [IO.File]::ReadAllText($full, [Text.UTF8Encoding]::new($false))
    if ($Head -le 0 -and $Tail -le 0 -and [string]::IsNullOrWhiteSpace($Lines)) {
        return $raw
    }
    if ($raw.Length -eq 0) { return '' }
    $segments = New-Object System.Collections.Generic.List[string]
    foreach ($m in [regex]::Matches($raw, '[^\r\n]*(?:\r\n|\n|\r|$)')) {
        if ($m.Length -eq 0 -and $m.Index -ge $raw.Length) { break }
        [void]$segments.Add($m.Value)
    }
    if ($segments.Count -eq 0) { return '' }
    if ($Head -gt 0) {
        $take = [Math]::Min($Head, $segments.Count)
        return (($segments.GetRange(0, $take)) -join '')
    }
    if ($Tail -gt 0) {
        $take = [Math]::Min($Tail, $segments.Count)
        $start = $segments.Count - $take
        return (($segments.GetRange($start, $take)) -join '')
    }
    if ($Lines -match '^(\d+)(?:-(\d+))?$') {
        $s = [Math]::Max(1, [int]$Matches[1])
        $e = if ($Matches[2]) { [int]$Matches[2] } else { $s }
        if ($s -gt $segments.Count) { return '' }
        $e = [Math]::Min($e, $segments.Count)
        if ($e -lt $s) { return '' }
        return (($segments.GetRange($s - 1, $e - $s + 1)) -join '')
    }
    throw "Read-FileDoText: unsupported -Lines specification '$Lines' (expected N or N-M)"
}

function Write-FileDoText {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)][string]$Path,
        [Parameter(Mandatory)][AllowEmptyString()][string]$Content,
        [switch]$Replace,
        [switch]$Append
    )
    if ($Replace -and $Append) {
        throw 'Write-FileDoText: -Replace and -Append are mutually exclusive.'
    }
    $full = ConvertTo-FileDoFullPath $Path
    $parent = Split-Path -Parent $full
    if ($parent -and -not (Test-Path -LiteralPath $parent -PathType Container)) {
        [void][IO.Directory]::CreateDirectory($parent)
    }

    $canWrite = (Test-FileDoCliOperation 'write-text') -and
        (Test-FileDoCliOption -Operation 'write-text' -Option '--stdin') -and
        (-not $Replace -or (Test-FileDoCliOption -Operation 'write-text' -Option '--replace')) -and
        (-not $Append -or (Test-FileDoCliOption -Operation 'write-text' -Option '--append'))
    if ($canWrite) {
        $argsList = New-Object System.Collections.Generic.List[string]
        [void]$argsList.Add('write-text')
        [void]$argsList.Add($full)
        [void]$argsList.Add('--stdin')
        if ($Replace) { [void]$argsList.Add('--replace') }
        if ($Append) { [void]$argsList.Add('--append') }
        $res = Invoke-FileDoStdinJson -Operation 'write-text' -Arguments $argsList.ToArray() -StdinText $Content -AllowExitCodes @(0)
        if ($res.Available) {
            if (-not $res.Ok) {
                throw "filedo write-text failed for '$Path' (exit $($res.ExitCode)): $($res.Friction)"
            }
            return
        }
    }

    $utf8 = [Text.UTF8Encoding]::new($false)
    if ($Append) {
        [IO.File]::AppendAllText($full, $Content, $utf8)
    } elseif ($Replace -or -not (Test-Path -LiteralPath $full)) {
        [IO.File]::WriteAllText($full, $Content, $utf8)
    } else {
        throw "write-text refused '$Path': file already exists (pass -Replace or -Append)"
    }
}

# Wrap every public wrapper so one call writes one statistics row. Test-FileDoProcessRunning is
# not listed: it is Get-FileDoProcessIds, which writes the row.
foreach ($pair in @(
        @('Get-FileDoSha256', 'hash'), @('Get-FileDoDirSha256Map', 'hash-dir'), @('Copy-FileDoItem', 'copy'),
        @('Move-FileDoItem', 'move'), @('Remove-FileDoItem', 'delete'), @('Get-FileDoProcessIds', 'process-ids'),
        @('Get-FileDoProcessPath', 'process-path'), @('New-FileDoDirectory', 'mkdir'), @('Get-FileDoFiles', 'list-files'),
        @('Get-FileDoDirs', 'list-dirs'), @('Get-FileDoArchiveEntries', 'archive-list'),
        @('Expand-FileDoArchiveEntry', 'archive-extract'), @('New-FileDoZip', 'zip'), @('Wait-FileDoPid', 'wait-pid'),
        @('Wait-FileDoPath', 'wait-path'), @('Compare-FileDoDirs', 'compare'), @('Get-FileDoTextInfo', 'text-info'),
        @('Invoke-FileDoReplaceText', 'replace-text'), @('Wait-FileDoDuration', 'wait-duration'),
        @('Stop-FileDoProcess', 'process-stop'), @('Get-FileDoListeningPorts', 'query-ports'),
        @('Test-FileDoPath', 'exists'), @('Resolve-FileDoPath', 'resolve-path'),
        @('Get-FileDoCommandPath', 'query-path'), @('Read-FileDoText', 'read-text'),
        @('Write-FileDoText', 'write-text'))) {
    $wrapperName = $pair[0]
    Set-Item -Path "function:${wrapperName}__core" -Value (Get-Item -Path "function:$wrapperName").ScriptBlock
    Set-Item -Path "function:$wrapperName" -Value ([scriptblock]::Create("Invoke-FileDoMeasured '$($pair[1])' `${function:${wrapperName}__core} `$args"))
}
