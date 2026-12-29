<#
.SYNOPSIS
  Read the SIBLING-INVOCATION section 4 record on the leased release test machine.
.DESCRIPTION
  Compare the four HKCU strings with the expected channel and the test executable's
  version response, or assert that setup uninstall removed the whole key.
  Exit 0 PASS, 1 FAIL, 2 COULD NOT VERIFY.
#>
[CmdletBinding(DefaultParameterSetName = 'Present')]
param(
    [Parameter(Mandatory, ParameterSetName = 'Present')]
    [string]$Exe,
    [Parameter(Mandatory, ParameterSetName = 'Present')]
    [ValidateSet('installer', 'winget', 'copy')]
    [string]$Channel,
    [Parameter(Mandatory, ParameterSetName = 'Present')]
    [string]$Version,
    [Parameter(Mandatory, ParameterSetName = 'Absent')]
    [switch]$Absent
)

$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/lib/verdict.ps1"
. "$PSScriptRoot/lib/filedo-cli.ps1"
$check = 'sibling-install-record'
$registryPath = 'HKCU:\Software\SZA\Programs\SerZhyAle.DocHtmlTranslate'

try {
    # native-guard: a registry key, not a file; the handle and its typed values are read below
    $key = Get-Item -LiteralPath $registryPath
} catch [System.Management.Automation.ItemNotFoundException] {
    if ($Absent) { Exit-Verdict $check 0 'record absent' }
    Exit-Verdict $check 1 'record missing'
} catch {
    Exit-Verdict $check 2 "registry read failed: $($_.Exception.Message)"
}
if ($Absent) {
    $key.Close()
    Exit-Verdict $check 1 'record remains'
}

if (-not [IO.Path]::IsPathFullyQualified($Exe) -or -not (Test-FileDoPath -Path $Exe -PathType Leaf)) {
    $key.Close()
    Exit-Verdict $check 2 'expected executable must be an existing absolute path'
}

try {
    $actual = @{}
    foreach ($name in 'Exe', 'Channel', 'Version', 'ManifestVersion') {
        if ($name -notin $key.GetValueNames() -or $key.GetValueKind($name) -ne [Microsoft.Win32.RegistryValueKind]::String) {
            Exit-Verdict $check 1 "$name missing or not REG_SZ"
        }
        $actual[$name] = $key.GetValue($name)
    }
} finally {
    $key.Close()
}

if (-not [IO.Path]::IsPathFullyQualified($actual.Exe) -or $actual.Exe -ne [IO.Path]::GetFullPath($Exe)) {
    Exit-Verdict $check 1 'Exe differs from the expected absolute executable path'
}
if ($actual.Channel -cne $Channel) {
    Exit-Verdict $check 1 "Channel differs from $Channel"
}
if ($actual.Version -cne $Version) {
    Exit-Verdict $check 1 "Version differs from $Version"
}

try {
    $response = & $Exe version --json
    if ($LASTEXITCODE -ne 0) { Exit-Verdict $check 2 "version --json exited $LASTEXITCODE" }
    $identity = $response | ConvertFrom-Json
} catch {
    Exit-Verdict $check 2 "version --json failed: $($_.Exception.Message)"
}
if ($identity.product -cne 'doc-html-translate' -or $identity.version -cne $Version) {
    Exit-Verdict $check 1 'the expected executable did not report the release identity'
}
if ($identity.cliVersion -notmatch '^\d+\.\d+$' -or $actual.ManifestVersion -cne $identity.cliVersion) {
    Exit-Verdict $check 1 'ManifestVersion differs from the command manifest'
}

Exit-Verdict $check 0 "$Channel $Version, four matching REG_SZ values"
