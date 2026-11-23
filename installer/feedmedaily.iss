#define MyAppName "FeedMeDaily"
#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif

#define MyAppVersion AppVersion
#define MyAppPublisher "FeedMeDaily"
#define MyAppURL "https://github.com/yyngfive/feedmedaily/releases/latest"
#define MyTrayExeName "FeedMeDailyTray.exe"
#define MyDaemonExeName "feedmedailyd.exe"
#define MyShutdownExeName "FeedMeDailyShutdown.exe"
#define MyBuildDir "..\dist\FeedMeDaily"
#define MyIconFile "..\assets\branding\feedmedaily.ico"

[Setup]
AppId={{2F589BEE-CCAA-4ED0-9EB3-1A3D63FA447C}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
VersionInfoVersion={#MyAppVersion}
VersionInfoTextVersion={#MyAppVersion}
OutputBaseFilename=FeedMeDaily-v{#MyAppVersion}
AppPublisher={#MyAppPublisher}
AppPublisherURL={#MyAppURL}
AppSupportURL={#MyAppURL}
AppUpdatesURL={#MyAppURL}
DefaultDirName={autopf}\{#MyAppName}
DefaultGroupName={#MyAppName}
DisableDirPage=no
DisableProgramGroupPage=yes
AllowNoIcons=yes
OutputDir=..\dist\installer
Compression=lzma
SolidCompression=yes
WizardStyle=modern
SetupIconFile={#MyIconFile}
UninstallDisplayIcon={app}\feedmedaily.ico
CloseApplications=yes
RestartApplications=no

[Code]
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  ShutdownExe: String;
  DataRoot: String;
  Parameters: String;
  ResultCode: Integer;
  CheckResultCode: Integer;
  Choice: Integer;
begin
  Result := '';
  NeedsRestart := False;
  ShutdownExe := ExpandConstant('{app}\{#MyTrayExeName}');
  if not FileExists(ShutdownExe) then
    Exit;

  DataRoot := ExpandConstant('{param:FEEDMEDAILY_DATA_ROOT|}');
  if DataRoot = '' then
    DataRoot := ExpandConstant('{%FEEDMEDAILY_DATA_ROOT|{localappdata}\FeedMeDaily}');

  ExtractTemporaryFile('{#MyShutdownExeName}');
  ShutdownExe := ExpandConstant('{tmp}\{#MyShutdownExeName}');

  Parameters := '--check --root "' + ExpandConstant('{app}') +
    '" --data-root "' + DataRoot + '"';
  if not Exec(ShutdownExe, Parameters, ExpandConstant('{app}'), SW_HIDE, ewWaitUntilTerminated, CheckResultCode) then
  begin
    Result := 'FeedMeDaily could not be checked before the update. Please close FeedMeDaily manually and try again.';
    Exit;
  end;
  if (CheckResultCode <> 0) and (CheckResultCode <> 2) then
  begin
    Result := 'FeedMeDaily could not be checked before the update. Please close FeedMeDaily manually and try again.';
    Exit;
  end;
  if CheckResultCode = 0 then
    Exit;

  if WizardSilent then
    Choice := IDYES
  else
    Choice := TaskDialogMsgBox(
      'FeedMeDaily is running',
      'Setup needs to close FeedMeDaily before it can update the application files. Do you want Setup to close it automatically now?',
      mbInformation,
      MB_YESNO, ['Close automatically', 'Cancel installation'],
      IDYES);
  if Choice <> IDYES then
  begin
    Result := 'Please close FeedMeDaily manually before continuing with the update.';
    Exit;
  end;

  Parameters := '--shutdown --root "' + ExpandConstant('{app}') +
    '" --data-root "' + DataRoot + '"';
  if not Exec(ShutdownExe, Parameters, ExpandConstant('{app}'), SW_HIDE, ewWaitUntilTerminated, ResultCode) then
  begin
    Result := 'FeedMeDaily could not be prepared for update. Please close FeedMeDaily manually and try again.';
    Exit;
  end;
  if ResultCode <> 0 then
    Result := 'FeedMeDaily is still running. Please close FeedMeDaily manually and try again.';
end;

[InstallDelete]
Type: filesandordirs; Name: "{app}\_internal"
Type: filesandordirs; Name: "{app}\web"
Type: files; Name: "{app}\FeedMeDaily.exe"
Type: files; Name: "{app}\FeedMeDailyTray.exe"
Type: files; Name: "{app}\feedmedailyd.exe"
Type: files; Name: "{app}\FeedMeDailyVerifier.exe"
Type: filesandordirs; Name: "{app}\FeedMeDailyACSVerifier"
Type: filesandordirs; Name: "{app}\FeedMeDailyProtectedVerifier"
Type: files; Name: "{app}\feedmedaily.ico"
Type: files; Name: "{app}\tray-settings.json"

[UninstallDelete]
Type: files; Name: "{app}\FeedMeDaily.exe"
Type: files; Name: "{app}\tray-settings.json"

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut"; GroupDescription: "Additional shortcuts:"

[Files]
Source: "{#MyBuildDir}\FeedMeDailyTray.exe"; DestDir: "{tmp}"; DestName: "{#MyShutdownExeName}"; Flags: dontcopy
Source: "{#MyBuildDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\{#MyAppName}"; Filename: "{app}\{#MyTrayExeName}"; Parameters: "--root ""{app}"" --open-if-running"; IconFilename: "{app}\feedmedaily.ico"; IconIndex: 0
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyTrayExeName}"; Parameters: "--root ""{app}"" --open-if-running"; IconFilename: "{app}\feedmedaily.ico"; IconIndex: 0; Tasks: desktopicon

[Run]
Filename: "{app}\{#MyTrayExeName}"; Parameters: "--root ""{app}"" --open"; Description: "Launch {#MyAppName} tray and open Web UI"; Flags: nowait postinstall skipifsilent
