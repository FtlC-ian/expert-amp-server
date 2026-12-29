param(
    [Parameter(Mandatory = $true)][string]$ConfigPath,
    [ValidateSet('true', 'false')][string]$Enabled = 'true',
    [switch]$Inspect
)
$ErrorActionPreference = 'Stop'
$utf8 = New-Object System.Text.UTF8Encoding($false, $true)
$exists = Test-Path -LiteralPath $ConfigPath
$raw = if ($exists) { $utf8.GetString([IO.File]::ReadAllBytes($ConfigPath)) } else { '{}' }
$config = $raw.TrimStart([char]0xFEFF) | ConvertFrom-Json
if ($null -eq $config -or $config -isnot [pscustomobject]) { throw 'Config must be a JSON object' }
if ($config.PSObject.Properties.Name -contains 'menuReportUploadsEnabled') {
    if ($config.menuReportUploadsEnabled -isnot [bool]) { throw 'menuReportUploadsEnabled must be a boolean' }
    if ($Inspect) { exit 10 }
    exit 0
}
if ($Inspect) { exit 0 }
$opening = $raw.IndexOf('{')
$separator = if ($raw.Substring($opening + 1) -match '^\s*}') { '' } else { ',' }
$member = "`n  `"menuReportUploadsEnabled`": " + $Enabled.ToLowerInvariant() + $separator
$updated = $raw.Insert($opening + 1, $member)
$temporary = Join-Path ([IO.Path]::GetDirectoryName($ConfigPath)) ([IO.Path]::GetRandomFileName())
try {
    [IO.File]::WriteAllBytes($temporary, $utf8.GetBytes($updated))
    if ($exists) {
        $backup = Join-Path ([IO.Path]::GetDirectoryName($ConfigPath)) ([IO.Path]::GetRandomFileName())
        [IO.File]::Replace($temporary, $ConfigPath, $backup)
        Remove-Item -LiteralPath $backup
    } else {
        [IO.File]::Move($temporary, $ConfigPath)
    }
} finally {
    if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary }
}
