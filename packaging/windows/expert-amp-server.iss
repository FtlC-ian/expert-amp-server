#ifndef BuildVersion
  #define BuildVersion "dev"
#endif
#ifndef NumericVersion
  #define NumericVersion "0.0.0.0"
#endif
#ifndef BinaryPath
  #error BinaryPath must name the cross-built Windows executable
#endif

[Setup]
AppId={{B587DD76-AC63-49AB-889C-99A4161F0380}
AppName=Expert Amp Server
AppVersion={#BuildVersion}
VersionInfoVersion={#NumericVersion}
VersionInfoProductVersion={#NumericVersion}
VersionInfoProductTextVersion={#BuildVersion}
VersionInfoProductName=Expert Amp Server
VersionInfoCompany=Ian Ferrell
VersionInfoDescription=Expert Amp Server Setup
VersionInfoCopyright=Copyright (c) Ian Ferrell
DefaultDirName={autopf}\Expert Amp Server
DefaultGroupName=Expert Amp Server
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=..\..\dist
OutputBaseFilename=expert-amp-server_{#BuildVersion}_windows_setup
Compression=lzma2
SolidCompression=yes
UninstallDisplayIcon={app}\expert-amp-server.exe
CloseApplications=no

[Tasks]
Name: "privatefirewall"; Description: "Allow other devices on my home network (Private networks only)"
Name: "diagnosticuploads"; Description: "Allow optional diagnostic report uploads (nothing is sent unless you choose to send a report)"; Check: OfferUploadChoice

[Dirs]
Name: "{commonappdata}\Expert Amp Server"
Name: "{commonappdata}\Expert Amp Server\logs"

[Files]
Source: "{#BinaryPath}"; DestDir: "{app}"; DestName: "expert-amp-server.exe"; Flags: ignoreversion
Source: "set-upload-policy.ps1"; Flags: dontcopy

[Icons]
Name: "{group}\Expert Amp Server Dashboard"; Filename: "http://localhost:8088/"

[Code]
const
  ServiceName = 'ExpertAmpServer';
  FirewallName = 'Expert Amp Server (Private)';

var
  SavedUploadPolicy: Boolean;
  UploadPolicyInspected: Boolean;

procedure InspectUploadPolicy();
var Code: Integer;
begin
  if UploadPolicyInspected then exit;
  ExtractTemporaryFile('set-upload-policy.ps1');
  if not Exec(ExpandConstant('{sys}\WindowsPowerShell\v1.0\powershell.exe'),
    '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "' + ExpandConstant('{tmp}\set-upload-policy.ps1') +
    '" -ConfigPath "' + ExpandConstant('{commonappdata}\Expert Amp Server\config.json') + '" -Inspect',
    '', SW_HIDE, ewWaitUntilTerminated, Code) then
    RaiseException('Could not read the saved diagnostic upload choice.');
  if (Code <> 0) and (Code <> 10) then
    RaiseException('Could not read the saved diagnostic upload choice (' + IntToStr(Code) + ').');
  SavedUploadPolicy := Code = 10;
  UploadPolicyInspected := True;
end;

function OfferUploadChoice(): Boolean;
begin
  InspectUploadPolicy();
  Result := not SavedUploadPolicy;
end;

procedure PrivacyLinkClick(Sender: TObject; const Link: String; LinkType: TSysLinkType);
var ErrorCode: Integer;
begin
  ShellExec('open', Link, '', '', SW_SHOWNORMAL, ewNoWait, ErrorCode);
end;

procedure InitializeWizard();
var Page: TWizardPage; Notice: TNewMemo; Link: TNewLinkLabel; UpgradeText: String;
begin
  InspectUploadPolicy();
  if SavedUploadPolicy then
    UpgradeText := 'Your upload choice is already saved. This update keeps it, so the upload task is not shown. To change it, open Settings > Advanced Serial in the dashboard and save your diagnostic upload choice.'
  else
    UpgradeText := 'On the next page, clear "Allow optional diagnostic report uploads" if you want this function switched off completely. When you update an existing install, the installer keeps the choice already saved in your settings.';
  Page := CreateCustomPage(wpWelcome, 'Privacy and optional diagnostics',
    'Dashboard update checks and optional report uploads');
  Notice := TNewMemo.Create(Page);
  Notice.Parent := Page.Surface;
  Notice.SetBounds(0, 0, Page.SurfaceWidth, Page.SurfaceHeight - ScaleY(36));
  Notice.ReadOnly := True;
  Notice.ScrollBars := ssVertical;
  Notice.WordWrap := True;
  Notice.Text :=
    'Expert Amp Server does not collect automatic telemetry. The dashboard can check GitHub for a new version once a day from your browser. This shares your browser''s IP address with GitHub, not amplifier data. Nothing is downloaded or installed automatically. To turn checks off, open Settings > Advanced Serial, clear "Check GitHub for new versions (once a day)" and save.' + #13#10 + #13#10 +
    'It has one optional feature for troubleshooting amplifier menus. It is off until you turn on "Menu Debug" in the dashboard''s advanced settings. If you run it and then check the consent box and press "Upload Report", the server sends a report to the project''s receive-only collector (a Cloudflare service). The report contains your amplifier model and firmware, the menu settings that were tested, and copies of the amplifier''s display text with times. Like any web service, the collector can see your internet (IP) address. Reports may contain details that identify your station, so review the preview first.' + #13#10 + #13#10 +
    'You can save and view reports on your own computer without sending them.' + #13#10 + #13#10 +
    UpgradeText + #13#10 + #13#10 +
    'Full privacy policy: https://github.com/FtlC-ian/expert-amp-server/blob/main/docs/PRIVACY.md';
  Link := TNewLinkLabel.Create(Page);
  Link.Parent := Page.Surface;
  Link.Top := Notice.Top + Notice.Height + ScaleY(8);
  Link.Width := Page.SurfaceWidth;
  Link.Caption := '<a href="https://github.com/FtlC-ian/expert-amp-server/blob/main/docs/PRIVACY.md">Read the full privacy policy</a>';
  Link.UseVisualStyle := True;
  Link.OnLinkClick := @PrivacyLinkClick;
end;

procedure Command(const ProgramName, Arguments: String; Required: Boolean);
var Code: Integer;
begin
  if not Exec(ExpandConstant('{sys}\') + ProgramName, Arguments, '', SW_HIDE, ewWaitUntilTerminated, Code) then
    Code := -1;
  if Required and (Code <> 0) then
    RaiseException(ProgramName + ' failed (' + IntToStr(Code) + '): ' + Arguments);
end;

function StopService(): Boolean;
var Code, I: Integer;
begin
  Result := True;
  if not Exec(ExpandConstant('{sys}\sc.exe'), 'query ' + ServiceName, '', SW_HIDE, ewWaitUntilTerminated, Code) then begin
    Result := False;
    exit;
  end;
  if Code = 1060 then exit;
  Command('sc.exe', 'stop ' + ServiceName, False);
  for I := 1 to 30 do begin
    if Exec(ExpandConstant('{sys}\sc.exe'), 'query ' + ServiceName, '', SW_HIDE, ewWaitUntilTerminated, Code) then begin
      { sc query exit code does not expose the state; use the registry-independent PowerShell service controller. }
      if Exec(ExpandConstant('{sys}\WindowsPowerShell\v1.0\powershell.exe'),
        '-NoProfile -NonInteractive -Command "if ((Get-Service ' + ServiceName + ').Status -eq ''Stopped'') { exit 0 } else { exit 1 }"',
        '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0) then exit;
    end;
    Sleep(1000);
  end;
  Result := False;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  if not StopService() then Result := 'Could not stop Expert Amp Server. Close its dashboard and try again.';
end;

procedure CurStepChanged(CurStep: TSetupStep);
var Code: Integer; Bin, UploadChoice: String;
begin
  if CurStep <> ssPostInstall then exit;
  ExtractTemporaryFile('set-upload-policy.ps1');
  if WizardIsTaskSelected('diagnosticuploads') then UploadChoice := 'true' else UploadChoice := 'false';
  Command('WindowsPowerShell\v1.0\powershell.exe',
    '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "' + ExpandConstant('{tmp}\set-upload-policy.ps1') +
    '" -ConfigPath "' + ExpandConstant('{commonappdata}\Expert Amp Server\config.json') + '" -Enabled ' + UploadChoice, True);
  Bin := '"' + ExpandConstant('{app}\expert-amp-server.exe') + '" -config "' + ExpandConstant('{commonappdata}\Expert Amp Server\config.json') + '"';
  StringChangeEx(Bin, '"', '\"', True);
  Command('icacls.exe', '"' + ExpandConstant('{commonappdata}\Expert Amp Server') + '" /grant *S-1-5-19:(OI)(CI)M', True);
  Exec(ExpandConstant('{sys}\sc.exe'), 'query ' + ServiceName, '', SW_HIDE, ewWaitUntilTerminated, Code);
  if Code = 1060 then
    Command('sc.exe', 'create ' + ServiceName + ' binPath= "' + Bin + '" start= delayed-auto obj= "NT AUTHORITY\LocalService" DisplayName= "Expert Amp Server"', True)
  else
    Command('sc.exe', 'config ' + ServiceName + ' binPath= "' + Bin + '" start= delayed-auto obj= "NT AUTHORITY\LocalService"', True);
  Command('sc.exe', 'failure ' + ServiceName + ' reset= 86400 actions= restart/2000/restart/2000/restart/2000', True);
  Command('sc.exe', 'failureflag ' + ServiceName + ' 1', True);
  Command('netsh.exe', 'advfirewall firewall delete rule name="' + FirewallName + '"', False);
  if WizardIsTaskSelected('privatefirewall') then
    Command('netsh.exe', 'advfirewall firewall add rule name="' + FirewallName + '" dir=in action=allow program="' + ExpandConstant('{app}\expert-amp-server.exe') + '" profile=private enable=yes', True);
  Command('sc.exe', 'start ' + ServiceName, True);
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep <> usUninstall then exit;
  if not StopService() then RaiseException('Could not stop Expert Amp Server. Uninstall canceled.');
  Command('sc.exe', 'delete ' + ServiceName, True);
  Command('netsh.exe', 'advfirewall firewall delete rule name="' + FirewallName + '"', False);
end;
