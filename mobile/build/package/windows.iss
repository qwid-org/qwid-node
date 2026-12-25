; The Windows setup of the QWIDChain wallet: for one user, without administrator
; rights. Built in .github/workflows/desktop.yml:
;   ISCC /DVersion=1.0.0 /DCrt=<folder of Microsoft.VC143.CRT, x64> windows.iss
; (Inno Setup 6). The result is mobile\app\build\package\QWIDChain-<version>-windows-x64-setup.exe.

#define App "..\..\app"

[Setup]
; Never changed: Windows knows the installed program by it.
AppId={{30628743-26EA-4BA3-9BFC-9A160D50D970}
AppName=QWIDChain
AppVersion={#Version}
AppVerName=QWIDChain {#Version}
AppPublisher=QWID Chain
AppPublisherURL=https://qwid.org
VersionInfoVersion={#Version}
PrivilegesRequired=lowest
DefaultDirName={localappdata}\Programs\QWIDChain
DisableDirPage=yes
DisableProgramGroupPage=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
; An update asks the running program to close. It refuses while it sends a
; payment, and is never forced.
CloseApplications=yes
RestartApplications=no
SetupIconFile={#App}\windows\runner\resources\app_icon.ico
UninstallDisplayIcon={app}\qwidchain.exe
WizardStyle=modern
Compression=lzma2
SolidCompression=yes
OutputDir={#App}\build\package
OutputBaseFilename=QWIDChain-{#Version}-windows-x64-setup

[InstallDelete]
; Nothing of an earlier version stays beside the program.
Type: filesandordirs; Name: "{app}\data"
Type: files; Name: "{app}\*.dll"

[Files]
; dartjni.dll serves Android code only and wants a Java machine.
Source: "{#App}\build\windows\x64\runner\Release\*"; DestDir: "{app}"; Excludes: "dartjni.dll,*.pdb,*.lib,*.exp"; Flags: recursesubdirs ignoreversion
; The Visual C++ runtime, which a new Windows does not have.
Source: "{#Crt}\msvcp140.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Crt}\vcruntime140.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Crt}\vcruntime140_1.dll"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\QWIDChain"; Filename: "{app}\qwidchain.exe"

[Run]
Filename: "{app}\qwidchain.exe"; Description: "{cm:LaunchProgram,QWIDChain}"; Flags: nowait postinstall skipifsilent

[Code]
// Windows lets nobody write to a program that runs.
function Running(): Boolean;
var
  Exe: String;
begin
  Result := False;
  Exe := ExpandConstant('{app}\qwidchain.exe');
  if FileExists(Exe) then
    try
      TFileStream.Create(Exe, fmOpenReadWrite or fmShareDenyNone).Free;
    except
      Result := True;
    end;
end;

function InitializeUninstall(): Boolean;
begin
  Result := True;
  while Result and Running() do
    Result := SuppressibleMsgBox('QWIDChain is running. Close it, then choose Retry.',
      mbError, MB_RETRYCANCEL, IDCANCEL) = IDRETRY;
end;

procedure CurUninstallStepChanged(Step: TUninstallStep);
var
  Data: String;
begin
  Data := ExpandConstant('{localappdata}\QWIDChain');
  if (Step = usPostUninstall) and DirExists(Data) then
    SuppressibleMsgBox('Your wallet was not deleted. It stays in this folder:' + #13#10#13#10 +
      Data + #13#10#13#10 +
      'Delete the folder yourself only if you have the 24 words of the wallet written down.',
      mbInformation, MB_OK, IDOK);
end;
