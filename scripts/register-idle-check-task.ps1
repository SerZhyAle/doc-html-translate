#requires -Version 7.0
<#
.SYNOPSIS
  Register, inspect, or remove the Windows Scheduled Task for the daily idle slow check (D2HTML-0279).

.DESCRIPTION
  Registers the per-user scheduled task "SZA doc-html-translate idle slow check" that runs
  scripts/idle-slow-check.ps1 headlessly (conhost.exe --headless pwsh ...) at most once per day while
  the PC is idle (RunOnlyIfIdle, 10-minute idle duration, Below Normal priority, StartWhenAvailable,
  MultipleInstances IgnoreNew).

.PARAMETER Status
  Print the current registration and last run status of the scheduled task without modifying it.

.PARAMETER Unregister
  Remove the scheduled task if present.

.PARAMETER DryRun
  Print the planned task settings without modifying Windows Task Scheduler.

.PARAMETER At
  Daily earliest start time (default 02:00). With StartWhenAvailable + RunOnlyIfIdle, Windows runs
  the task during the first idle window after this time each day.

.PARAMETER IdleMinutes
  Minimum idle duration in minutes (default 10), passed both to Task Scheduler IdleDuration and
  scripts/idle-slow-check.ps1 -MinIdleMinutes.
#>
param(
    [switch]$Status,
    [switch]$Unregister,
    [switch]$DryRun,
    [string]$At = '02:00',
    [int]$IdleMinutes = 10
)

$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/lib/filedo-cli.ps1"
$taskName = 'SZA doc-html-translate idle slow check'
$repoRoot = Split-Path -Parent $PSScriptRoot
$scriptPath = Join-Path $repoRoot 'scripts\idle-slow-check.ps1'

if (-not (Test-FileDoPath -Path $scriptPath -PathType Leaf)) {
    throw "Missing $scriptPath"
}

if ($Status) {
    # native-guard: task show reports state and run times differently, which would change this printout (filedo:FILEDO-1726)
    $existing = Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue
    if (-not $existing) {
        Write-Host "task '$taskName': not registered" -ForegroundColor Yellow
        exit 0
    }
    $info = Get-ScheduledTaskInfo -TaskName $taskName -ErrorAction SilentlyContinue
    Write-Host "task '$taskName': $($existing.State)" -ForegroundColor Green
    Write-Host "  Execute : $($existing.Actions[0].Execute)"
    Write-Host "  Args    : $($existing.Actions[0].Arguments)"
    Write-Host "  WorkDir : $($existing.Actions[0].WorkingDirectory)"
    if ($info) {
        Write-Host "  LastRun : $($info.LastRunTime) (result $($info.LastTaskResult))"
        Write-Host "  NextRun : $($info.NextRunTime)"
    }
    exit 0
}

if ($Unregister) {
    $existing = Get-FileDoTask -Name $taskName
    if (-not $existing) {
        Write-Host "task '$taskName': already absent" -ForegroundColor Yellow
        exit 0
    }
    if ($DryRun) {
        Write-Host "DryRun: would unregister '$taskName'" -ForegroundColor Cyan
        exit 0
    }
    [void](Remove-FileDoTask -Name $taskName)
    Write-Host "task '$taskName': unregistered" -ForegroundColor Green
    exit 0
}

$pwshExe = (Get-Command pwsh -ErrorAction Stop).Source
$conhost = Join-Path $env:SystemRoot 'System32\conhost.exe'
$taskArgs = "--headless `"$pwshExe`" -NoProfile -File `"$scriptPath`" -OncePerDay -MinIdleMinutes $IdleMinutes -SkipIfBusy -Quiet"

if ($DryRun) {
    Write-Host "DryRun: would register '$taskName'" -ForegroundColor Cyan
    Write-Host "  Execute : $conhost"
    Write-Host "  Args    : $taskArgs"
    Write-Host "  WorkDir : $repoRoot"
    Write-Host "  Trigger : Daily at $At (StartWhenAvailable, RunOnlyIfIdle, IdleDuration ${IdleMinutes}m, Priority 7)"
    exit 0
}

# native-guard: task register cannot set the idle conditions, time limit, priority or principal (filedo:FILEDO-1726)
$action = New-ScheduledTaskAction -Execute $conhost -Argument $taskArgs -WorkingDirectory $repoRoot
$trigger = New-ScheduledTaskTrigger -Daily -At $At
$settings = New-ScheduledTaskSettingsSet `
    -RunOnlyIfIdle `
    -IdleDuration (New-TimeSpan -Minutes $IdleMinutes) `
    -IdleWaitTimeout (New-TimeSpan -Hours 23) `
    -StartWhenAvailable `
    -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries `
    -MultipleInstances IgnoreNew `
    -ExecutionTimeLimit (New-TimeSpan -Hours 1) `
    -Priority 7
$settings.IdleSettings.StopOnIdleEnd = $false
$settings.IdleSettings.RestartOnIdle = $false

$principal = New-ScheduledTaskPrincipal -UserId ([System.Security.Principal.WindowsIdentity]::GetCurrent().Name) -LogonType Interactive -RunLevel Limited
$description = 'Daily idle-time slow checks (Go suite, extension suite, lint) for doc-html-translate; writes temp/logs/idle-check-latest.json and files a Draft ticket on red (D2HTML-0279).'

Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $trigger -Settings $settings -Principal $principal -Description $description -Force | Out-Null
Write-Host "task '$taskName': registered (Daily $At, idle >= ${IdleMinutes}m, Priority 7)" -ForegroundColor Green
exit 0
