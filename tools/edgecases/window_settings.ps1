param([string]$Variant)
$fileDoLib = Join-Path $PSScriptRoot '..\..\scripts\lib\filedo-cli.ps1'
if (Test-Path -LiteralPath $fileDoLib -PathType Leaf) { . $fileDoLib } # native-guard: loads the library itself
$sp = Join-Path $env:LOCALAPPDATA 'doc-html-translate\ui-settings.json'
$spDir = Split-Path $sp
if (Get-Command New-FileDoDirectory -ErrorAction SilentlyContinue) {
    New-FileDoDirectory -Path $spDir
} else {
    New-Item -ItemType Directory -Force $spDir | Out-Null
}
foreach ($name in 'doc-html-ui', 'msedge') {
    if ((Get-Command Get-FileDoProcessIds -ErrorAction SilentlyContinue) -and (Get-Command Stop-FileDoProcess -ErrorAction SilentlyContinue)) {
        foreach ($procId in (Get-FileDoProcessIds -Name $name)) {
            try { [void](Stop-FileDoProcess -ProcessId $procId -Name "$name.exe" -Force) } catch { }
        }
    } else {
        Get-Process $name -ErrorAction SilentlyContinue | Stop-Process -Force
    }
}
if (Get-Command Wait-FileDoDuration -ErrorAction SilentlyContinue) { Wait-FileDoDuration -Duration '2s' } else { Start-Sleep 2 }
$data = if ($Variant -eq 'garbage') { '{{not json' } else { '{"lang":17,"ocr":"yes","splitSize":{"a":1},"recent":"x","size":[1],"theme":{}}' }
if (Get-Command Write-FileDoText -ErrorAction SilentlyContinue) {
    Write-FileDoText -Path $sp -Content $data -Replace
} else {
    [IO.File]::WriteAllText($sp, $data)
}
Start-Process (Join-Path $PSScriptRoot '..\bin\doc-html-ui.exe')
if (Get-Command Wait-FileDoDuration -ErrorAction SilentlyContinue) { Wait-FileDoDuration -Duration '9s' } else { Start-Sleep 9 }
$isRunning = if (Get-Command Test-FileDoProcessRunning -ErrorAction SilentlyContinue) {
    Test-FileDoProcessRunning -Name 'doc-html-ui'
} else {
    [bool](Get-Process doc-html-ui -ErrorAction SilentlyContinue)
}
"running=$isRunning"
