$ErrorActionPreference = 'Stop'
$dir = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString())
New-Item -ItemType Directory $dir | Out-Null
try {
    $path = Join-Path $dir 'config.json'
    $label = "Station $([char]0x00e9) $([char]0x65e5)$([char]0x672c)"
    $utf8 = New-Object Text.UTF8Encoding($false)
    $original = "  {`r`n `"panelModelLabel`": `"$label <>&'`",`r`n `"serialPort`": `"COM3`",`r`n `"fanPolicyState`": {`"manualOverride`":`"normal`",`"manualOverrideUntil`":`"2026-12-19T10:00:00Z`",`"lastVerifiedAt`":`"2026-12-18T10:00:00Z`"}`r`n } `r`n"
    foreach ($fixture in @($original, '{}', "{ `r`n }", ([string][char]0xFEFF + $original))) {
        [IO.File]::WriteAllBytes($path, $utf8.GetBytes($fixture))
        $before = (Get-FileHash $path).Hash
        powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$PSScriptRoot/set-upload-policy.ps1" -ConfigPath $path -Inspect
        if ($LASTEXITCODE -ne 0 -or (Get-FileHash $path).Hash -ne $before) { throw 'Inspect must report absent policy without changing config' }
        & "$PSScriptRoot/set-upload-policy.ps1" -ConfigPath $path -Enabled false
        $bytes = [IO.File]::ReadAllBytes($path)
        $actual = $utf8.GetString($bytes)
        $opening = $fixture.IndexOf('{')
        $empty = $fixture.Substring($opening + 1) -match '^\s*}'
        $insertion = "`n  `"menuReportUploadsEnabled`": false" + $(if ($empty) { '' } else { ',' })
        $expected = $fixture.Substring(0, $opening + 1) + $insertion + $fixture.Substring($opening + 1)
        if ([Convert]::ToBase64String($bytes) -cne [Convert]::ToBase64String($utf8.GetBytes($expected))) {
            throw 'Migration changed bytes outside the inserted upload-policy member'
        }
        $saved = (Get-FileHash $path).Hash
        powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$PSScriptRoot/set-upload-policy.ps1" -ConfigPath $path -Inspect
        if ($LASTEXITCODE -ne 10 -or (Get-FileHash $path).Hash -ne $saved) { throw 'Inspect must report saved policy without changing config' }
        & "$PSScriptRoot/set-upload-policy.ps1" -ConfigPath $path -Enabled true
        if ((Get-FileHash $path).Hash -ne $saved) { throw 'Explicit opt-out was overwritten' }
    }
    [IO.File]::WriteAllBytes($path, $utf8.GetBytes($original))
    $locked = [IO.File]::Open($path, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::Read)
    try {
        $failed = $false
        try { & "$PSScriptRoot/set-upload-policy.ps1" -ConfigPath $path -Enabled false } catch { $failed = $true }
        if (-not $failed) { throw 'Expected atomic replacement to fail on a locked destination' }
        if ([Convert]::ToBase64String([IO.File]::ReadAllBytes($path)) -cne [Convert]::ToBase64String($utf8.GetBytes($original))) {
            throw 'Failed replacement changed the original file'
        }
    } finally { $locked.Dispose() }
    if (@(Get-ChildItem $dir).Count -ne 1) { throw 'Temporary file left after failed replacement' }
    Remove-Item $path
    & "$PSScriptRoot/set-upload-policy.ps1" -ConfigPath $path -Enabled true
    if ((Get-Content $path -Raw | ConvertFrom-Json).menuReportUploadsEnabled -cne $true) { throw 'New-install default incorrect' }
    Write-Output 'PASS byte-preserving timestamp/Unicode/BOM migration, explicit opt-out, empty/new configs and atomic failure preservation'
} finally {
    Remove-Item -Recurse -Force $dir
}
