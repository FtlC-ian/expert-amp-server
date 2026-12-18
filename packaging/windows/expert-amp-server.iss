#ifndef BuildVersion
  #define BuildVersion "dev"
#endif
#ifndef BinaryPath
  #error BinaryPath must name the cross-built Windows executable
#endif

[Setup]
AppId={{B587DD76-AC63-49AB-889C-99A4161F0380}
AppName=Expert Amp Server
AppVersion={#BuildVersion}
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

[Dirs]
Name: "{commonappdata}\Expert Amp Server"
Name: "{commonappdata}\Expert Amp Server\logs"

[Files]
Source: "{#BinaryPath}"; DestDir: "{app}"; DestName: "expert-amp-server.exe"; Flags: ignoreversion

[Icons]
Name: "{group}\Expert Amp Server Dashboard"; Filename: "http://localhost:8088/"

[Code]
const
  ServiceName = 'ExpertAmpServer';
  FirewallName = 'Expert Amp Server (Private)';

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
var Code: Integer; Bin: String;
begin
  if CurStep <> ssPostInstall then exit;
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
