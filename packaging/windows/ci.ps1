param(
    [ValidateSet('Build', 'Smoke')]
    [string]$Mode = 'Build',
    [switch]$VerifyPayload,
    [switch]$Cleanup
)
$ErrorActionPreference = 'Stop'
$name = 'ExpertAmpServer'
$rule = 'Expert Amp Server (Private)'
$install = Join-Path $env:ProgramFiles 'Expert Amp Server'
$data = Join-Path $env:ProgramData 'Expert Amp Server'
$version = if ($env:CI_COMMIT_TAG) { $env:CI_COMMIT_TAG } else { "ci-$env:CI_COMMIT_SHORT_SHA" }
# Keep in sync with packaging/tools/winversion: numeric semver core, else 0.0.0.0.
$numericVersion = '0.0.0.0'
if ($version -cmatch '^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)([-+].*)?$' -and
    @($Matches[1], $Matches[2], $Matches[3] | Where-Object { [uint64]$_ -gt 65535 }).Count -eq 0) {
    $numericVersion = "$($Matches[1]).$($Matches[2]).$($Matches[3]).0"
}
$url = 'http://localhost:8088/api/v1/version'

function Assert-Admin {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = New-Object Security.Principal.WindowsPrincipal($identity)
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw "BLOCKER: Windows runner account $($identity.Name) is not an elevated Administrator; service installation requires admin rights."
    }
    Write-Host "PASS runner elevated Administrator; PowerShell $($PSVersionTable.PSVersion)"
}

function Run-Installer($exe, $arguments) {
    $process = Start-Process -FilePath $exe -ArgumentList $arguments -Wait -PassThru
    if ($process.ExitCode -ne 0) { throw "Installer exited $($process.ExitCode): $exe" }
}

function Wait-Ready {
    for ($i = 0; $i -lt 60; $i++) {
        try {
            $response = Invoke-WebRequest -UseBasicParsing -Uri $url -TimeoutSec 2
            $body = $response.Content | ConvertFrom-Json
            if ($response.StatusCode -eq 200 -and $body.data.version -ceq $version -and (Get-Service $name).Status -eq 'Running') { return }
        } catch { }
        Start-Sleep -Seconds 1
    }
    throw "Service did not answer 200 with version $version"
}

function Uninstall {
    $uninstaller = Join-Path $install 'unins000.exe'
    if (Test-Path $uninstaller) {
        Run-Installer $uninstaller "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /LOG=`"$env:CI_PROJECT_DIR\dist\windows-uninstall.log`""
    }
}

if ($Cleanup) {
    if (-not (Test-Path '.inno/owns-install')) { exit 0 }
    if ((Get-Content '.inno/owns-install') -ne $env:CI_JOB_ID) { exit 0 }
    Assert-Admin
    try { Uninstall } finally {
        $service = Get-Service $name -ErrorAction SilentlyContinue
        if ($service) {
            Stop-Service $name -Force -ErrorAction Continue
            & sc.exe delete $name
        }
        Get-NetFirewallRule -DisplayName $rule -ErrorAction SilentlyContinue | Remove-NetFirewallRule
        if (Test-Path $install) { Remove-Item -Recurse -Force $install }
        if (Test-Path "$data\logs") { Copy-Item "$data\logs\*" dist -Force -ErrorAction Continue }
        # This is CI-owned data; the real uninstaller deliberately keeps it.
        if (Test-Path $data) { Remove-Item -Recurse -Force $data }
    }
    exit 0
}

if ($Mode -eq 'Build') {
    & "$PSScriptRoot/test-upload-policy.ps1"
    $tools = Join-Path $env:CI_PROJECT_DIR '.inno'
    New-Item -ItemType Directory -Force $tools | Out-Null
    $bootstrap = Join-Path $tools 'innosetup-6.7.4.exe'
    # SHA256 from the signed https://files.jrsoftware.org/is/6/innosetup-6.7.4.exe.issig
    Invoke-WebRequest -UseBasicParsing 'https://github.com/jrsoftware/issrc/releases/download/is-6_7_4/innosetup-6.7.4.exe' -OutFile $bootstrap
    if ((Get-FileHash $bootstrap -Algorithm SHA256).Hash -ne 'A549929319F9120716677C685535CA4671E4B937B5FDC87E2585F32D8EB30E8C') { throw 'Inno Setup SHA256 mismatch' }
    Run-Installer $bootstrap "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /CURRENTUSER /DIR=`"$tools\compiler`""
    $binary = (Resolve-Path "dist/expert-amp-server_${version}_windows_amd64.exe").Path
    & "$tools\compiler\ISCC.exe" "/DBuildVersion=$version" "/DNumericVersion=$numericVersion" "/DBinaryPath=$binary" packaging/windows/expert-amp-server.iss
    if ($LASTEXITCODE -ne 0) { throw 'ISCC failed' }
    $setup = Get-Item "dist/expert-amp-server_${version}_windows_setup.exe"
    foreach ($artifact in @($binary, $setup.FullName)) {
        $info = (Get-Item -LiteralPath $artifact).VersionInfo
        $fixedFileVersion = @($info.FileMajorPart, $info.FileMinorPart, $info.FileBuildPart, $info.FilePrivatePart) -join '.'
        $fixedProductVersion = @($info.ProductMajorPart, $info.ProductMinorPart, $info.ProductBuildPart, $info.ProductPrivatePart) -join '.'
        if ($info.ProductName.Trim() -cne 'Expert Amp Server' -or $info.CompanyName.Trim() -cne 'Ian Ferrell' -or
            $info.FileVersion.Trim() -cne $numericVersion -or $info.ProductVersion.Trim() -cne $version -or
            $fixedFileVersion -cne $numericVersion -or $fixedProductVersion -cne $numericVersion) {
            throw "Version resource mismatch in ${artifact}: $($info.ProductName) / $($info.CompanyName) / $($info.FileVersion) / $($info.ProductVersion); expected $numericVersion / $version"
        }
    }
    Write-Host "PASS version resources: $numericVersion / $version on executable and installer"
    Write-Host "PASS installer build: $($setup.Name) ($($setup.Length) bytes)"
    exit 0
}

Assert-Admin
if ((Get-Service $name -ErrorAction SilentlyContinue) -or (Test-Path $install) -or (Test-Path $data)) {
    throw 'Runner is not clean: existing Expert Amp Server install or data. Refusing to overwrite it.'
}
if (Get-NetTCPConnection -State Listen -LocalPort 8088 -ErrorAction SilentlyContinue) { throw 'Port 8088 is already occupied' }
if (Get-NetFirewallRule -DisplayName $rule -ErrorAction SilentlyContinue) { throw 'Existing firewall rule belongs to another install' }
$tools = Join-Path $env:CI_PROJECT_DIR '.inno'
New-Item -ItemType Directory -Force $tools | Out-Null
$setup = (Resolve-Path "dist/expert-amp-server_${version}_windows_setup.exe").Path
if ($VerifyPayload) {
    $standalone = "dist/expert-amp-server_${version}_windows_amd64.exe"
    $expectedHash = (Get-FileHash -LiteralPath $standalone -Algorithm SHA256).Hash
}
Set-Content -Path "$tools/owns-install" -Value $env:CI_JOB_ID
Run-Installer $setup "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /LOG=`"$env:CI_PROJECT_DIR\dist\windows-install.log`""
if ($VerifyPayload) {
    $installed = Join-Path $install 'expert-amp-server.exe'
    if ((Get-FileHash -LiteralPath $installed -Algorithm SHA256).Hash -ne $expectedHash) {
        throw 'Installed executable differs from standalone release executable'
    }
    Write-Host "PASS installed executable SHA256 $expectedHash"
}
Wait-Ready
$config = Get-Content "$data\config.json" -Raw | ConvertFrom-Json
if ($config.menuReportUploadsEnabled -cne $true) { throw 'Silent install must default diagnostic uploads to allowed (still requires per-report consent)' }
Write-Host 'PASS silent install: explicit default menuReportUploadsEnabled=true'
$service = Get-CimInstance Win32_Service -Filter "Name='$name'"
if ($service.StartName -ne 'NT AUTHORITY\LocalService') { throw 'Wrong service identity' }
$firewall = Get-NetFirewallRule -DisplayName $rule
if ($firewall.Profile -ne 'Private') { throw 'Firewall must allow Private only' }
Write-Host "PASS install: Running as LocalService, GET version 200 $version, firewall Private only"
$oldPID = $service.ProcessId
$restart = Invoke-RestMethod -Method Post -Uri 'http://localhost:8088/api/v1/runtime/restart'
if (-not $restart.success) { throw 'Restart API rejected request' }
for ($i = 0; $i -lt 60; $i++) {
    Start-Sleep -Seconds 1
    $newPID = (Get-CimInstance Win32_Service -Filter "Name='$name'").ProcessId
    if ($newPID -ne 0 -and $newPID -ne $oldPID) { break }
}
if ($newPID -eq 0 -or $newPID -eq $oldPID) { throw 'SCM did not restart with a new process' }
Wait-Ready
Write-Host "PASS API restart: PID $oldPID -> $newPID; GET version 200 $version"
Stop-Service $name
if ((Get-Service $name).Status -ne 'Stopped') { throw 'Stop-Service failed' }
Start-Service $name
Wait-Ready
Write-Host "PASS Stop-Service / Start-Service; GET version 200 $version"
Invoke-RestMethod -Method Post -Uri 'http://localhost:8088/api/v1/settings' -ContentType 'application/json' -Body '{"menuReportUploadsEnabled":false}' | Out-Null
$config = Get-Content "$data\config.json" -Raw | ConvertFrom-Json
if ($config.menuReportUploadsEnabled -cne $false) { throw 'Upload opt-out was not persisted' }
$savedConfig = (Get-FileHash "$data\config.json").Hash
Run-Installer $setup "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /LOG=`"$env:CI_PROJECT_DIR\dist\windows-upgrade.log`""
Wait-Ready
if ((Get-FileHash "$data\config.json").Hash -ne $savedConfig) { throw 'Upgrade changed config' }
Write-Host 'PASS upgrade: config preserved and service answers'
Uninstall
if (Get-Service $name -ErrorAction SilentlyContinue) { throw 'Service remains after uninstall' }
if (Get-NetTCPConnection -State Listen -LocalPort 8088 -ErrorAction SilentlyContinue) { throw 'Listener remains after uninstall' }
if (Get-NetFirewallRule -DisplayName $rule -ErrorAction SilentlyContinue) { throw 'Firewall rule remains after uninstall' }
if (-not (Test-Path "$data\config.json") -or -not (Test-Path "$data\logs\server.log")) { throw 'Uninstall did not preserve config and logs' }
Write-Host 'PASS uninstall: no service, listener, or firewall rule; config and logs preserved'
if ($VerifyPayload -and (Get-FileHash -LiteralPath $standalone -Algorithm SHA256).Hash -ne $expectedHash) {
    throw 'Standalone executable changed during smoke test'
}
