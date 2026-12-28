; Rıhtım's Windows installer (Inno Setup 6.3 or newer), next to the portable zip of a release:
;   iscc /DAppVersion=1.2.3 /DSource=<folder of the two executables> /DOutput=<folder> installer\windows\rihtim.iss
; It installs for the current user only and never asks for administrator rights. A newer setup run over
; an installed Rıhtım updates it. Settings and workspaces are not in the program's folder: the portable
; version uses the same ones, and uninstalling leaves them. CI installs, updates and uninstalls with it
; (test.ps1, wizard.ps1).

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef Source
  #define Source "..\..\bin"
#endif
#ifndef Output
  #define Output "..\..\bin"
#endif

[Setup]
; Never changes: Windows and the next setup know the installed Rıhtım by it.
AppId={{8F0B7C52-3E0D-4C7B-9C55-6B1E2F7D4A93}
AppName=Rıhtım
AppVersion={#AppVersion}
AppVerName=Rıhtım {#AppVersion}
AppPublisher=chtcngz
AppPublisherURL=https://github.com/chtcngz/rihtim
AppUpdatesURL=https://github.com/chtcngz/rihtim/releases/latest
VersionInfoVersion={#AppVersion}
PrivilegesRequired=lowest
DefaultDirName={userpf}\Rihtim
DisableProgramGroupPage=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
; Held while the app runs, in the tray too (SingleInstanceLock in cmd/rihtim-desktop/main.go, as Wails
; names it). The setup asks to quit rather than ending the app, which may be in the middle of a restore;
; the Restart Manager would only close the window to the tray.
AppMutex=wails-app-rihtim-desktop-7a3d91c2sim
CloseApplications=no
ChangesEnvironment=yes
SetupIconFile=..\..\cmd\rihtim-desktop\winres\icon.ico
UninstallDisplayIcon={app}\rihtim-desktop.exe
UninstallDisplayName=Rıhtım
WizardStyle=modern
; Rıhtım's logo in place of Inno Setup's box: at the top right, and beside the last page. Setup takes the
; one that fits the screen's scale. Drawn by cmd/rihtim-desktop/icons/make.py.
WizardSmallImageFile=images\logo-*.bmp
WizardImageFile=images\side-*.bmp
Compression=lzma2/max
SolidCompression=yes
OutputDir={#Output}
OutputBaseFilename=rihtim-windows-amd64-setup
ShowLanguageDialog=auto

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "tr"; MessagesFile: "compiler:Languages\Turkish.isl"

[Messages]
en.SetupAppRunningError=Rıhtım is running, maybe only in the tray next to the clock.%n%nRight-click its icon there, choose Quit Rıhtım, then click OK here. Your containers keep running.
en.UninstallAppRunningError=Rıhtım is running, maybe only in the tray next to the clock.%n%nRight-click its icon there, choose Quit Rıhtım, then click OK here. Your containers keep running.
tr.SetupAppRunningError=Rıhtım şu anda açık, belki yalnızca saatin yanındaki simge olarak.%n%nOradaki simgesine sağ tıklayıp Rıhtım'dan çık'ı seçin, sonra burada Tamam'a basın. Konteynerleriniz çalışmaya devam eder.
tr.UninstallAppRunningError=Rıhtım şu anda açık, belki yalnızca saatin yanındaki simge olarak.%n%nOradaki simgesine sağ tıklayıp Rıhtım'dan çık'ı seçin, sonra burada Tamam'a basın. Konteynerleriniz çalışmaya devam eder.

[CustomMessages]
en.AddToPath=Make the "rihtim" command available in terminals (adds it to your PATH)
tr.AddToPath="rihtim" komutu terminallerde kullanılabilsin (PATH'inize eklenir)
en.CommandLine=Command line:
tr.CommandLine=Komut satırı:

[Tasks]
Name: "path"; Description: "{cm:AddToPath}"; GroupDescription: "{cm:CommandLine}"
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
; ignoreversion: every build has the same version resource, so Windows' comparison would keep the old file.
Source: "{#Source}\rihtim-desktop.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Source}\rihtim.exe"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{userprograms}\Rıhtım"; Filename: "{app}\rihtim-desktop.exe"
Name: "{userdesktop}\Rıhtım"; Filename: "{app}\rihtim-desktop.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\rihtim-desktop.exe"; Description: "{cm:LaunchProgram,Rıhtım}"; Flags: nowait postinstall skipifsilent

[Code]
const
  EnvironmentKey = 'Environment';

{ The user's PATH, as written (its %VARIABLES% not expanded). False when it is there but not text:
  it is then left alone. }
function ReadPath(var Path: string): Boolean;
begin
  Path := '';
  Result := RegQueryStringValue(HKCU, EnvironmentKey, 'Path', Path)
    or not RegValueExists(HKCU, EnvironmentKey, 'Path');
end;

{ Path without the entries that are Dir; the others stay as they are, in their order. }
function WithoutDir(Path, Dir: string): string;
var
  Entry: string;
  P: Integer;
  First: Boolean;
begin
  Result := '';
  First := True;
  repeat
    P := Pos(';', Path);
    if P = 0 then
      P := Length(Path) + 1;
    Entry := Copy(Path, 1, P - 1);
    Delete(Path, 1, P);
    if CompareText(RemoveBackslashUnlessRoot(Trim(Entry)), Dir) <> 0 then
    begin
      if not First then
        Result := Result + ';';
      Result := Result + Entry;
      First := False;
    end;
  until Path = '';
end;

procedure SetOnPath(Wanted: Boolean);
var
  Old, New, Dir: string;
begin
  if not ReadPath(Old) then
    exit;
  Dir := RemoveBackslashUnlessRoot(ExpandConstant('{app}'));
  New := WithoutDir(Old, Dir);
  if Wanted then
  begin
    if (New <> '') and (New[Length(New)] <> ';') then
      New := New + ';';
    New := New + Dir;
  end
  else if New = Old then
    exit;
  if New <> Old then
    RegWriteExpandStringValue(HKCU, EnvironmentKey, 'Path', New);
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
    SetOnPath(WizardIsTaskSelected('path'));
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usUninstall then
    SetOnPath(False);
end;
