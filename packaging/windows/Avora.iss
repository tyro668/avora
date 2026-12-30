; Inno Setup 6 安装脚本（UTF-8 带 BOM）。由 scripts/build-windows.ps1 -Package 调用：
;   iscc /DAppVersion=1.2.3 /DAppVersionNumeric=1.2.3 /DSourceDir=<Release目录> /DOutputDir=<dist> Avora.iss
#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef AppVersionNumeric
  #define AppVersionNumeric AppVersion
#endif
#ifndef SourceDir
  #define SourceDir "..\..\desktop\build\windows\x64\runner\Release"
#endif
#ifndef OutputDir
  #define OutputDir "..\..\dist"
#endif

[Setup]
AppId={{6F1D2B57-3C4A-4E8B-9A51-0D7C2E9F4B13}
AppMutex=Local\Avora.Desktop.SingleInstance
AppName=Avora
AppVersion={#AppVersion}
VersionInfoVersion={#AppVersionNumeric}
AppPublisher=dev.avora
DefaultDirName={autopf}\Avora
DefaultGroupName=Avora
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir={#OutputDir}
OutputBaseFilename=Avora-{#AppVersion}-windows-x64-setup
SetupIconFile=..\..\desktop\windows\runner\resources\app_icon.ico
UninstallDisplayIcon={app}\Avora.exe
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
CloseApplications=no
RestartApplications=no
UsePreviousAppDir=yes
UsePreviousTasks=yes

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "{#SourceDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\Avora"; Filename: "{app}\Avora.exe"
Name: "{autodesktop}\Avora"; Filename: "{app}\Avora.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\Avora.exe"; Description: "{cm:LaunchProgram,Avora}"; Flags: nowait postinstall skipifsilent

[Registry]
; Store scope in the hive selected by Setup, never in a caller-supplied path.
Root: HKA64; Subkey: "Software\dev.avora\Desktop"; ValueType: string; ValueName: "Scope"; ValueData: "{code:InstallScope}"; Flags: uninsdeletekey
Root: HKA64; Subkey: "Software\dev.avora\Desktop"; ValueType: string; ValueName: "Root"; ValueData: "{app}"
Root: HKA64; Subkey: "Software\dev.avora\Desktop"; ValueType: string; ValueName: "Version"; ValueData: "{#AppVersion}"

[Code]
const
  Registration = 'Software\dev.avora\Desktop';
  UninstallKey = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{6F1D2B57-3C4A-4E8B-9A51-0D7C2E9F4B13}_is1';

function InstallScope(Param: String): String;
begin
  if IsAdminInstallMode then Result := 'inno-machine'
  else Result := 'inno-user';
end;

function AvoraGetFileAttributes(Name: String): Cardinal;
  external 'GetFileAttributesW@kernel32.dll stdcall';

function PlainPath(Name: String): Boolean;
var
  Attr: Cardinal;
  Parent: String;
begin
  Result := False;
  if (Length(Name) < 4) or (Copy(Name, 2, 2) <> ':\') or
     (CompareText(Name, ExpandFileName(Name)) <> 0) then Exit;
  while Length(Name) > 3 do begin
    Attr := AvoraGetFileAttributes(Name);
    if (Attr = $FFFFFFFF) or ((Attr and $400) <> 0) then Exit;
    Parent := ExtractFileDir(Name);
    if Length(Parent) >= Length(Name) then Exit;
    Name := Parent;
  end;
  Result := True;
end;

{ Recheck below the target, not just the two marker paths. Setup runs in
  the selected privilege context and must not follow redirected subtrees. }
function PlainTree(Dir: String; Depth: Integer): Boolean;
var
  Item: TFindRec;
begin
  Result := False;
  if Depth > 24 then Exit;
  if not FindFirst(Dir + '\*', Item) then Exit;
  try
    repeat
      if (Item.Name <> '.') and (Item.Name <> '..') then begin
        if (Item.Attributes and FILE_ATTRIBUTE_REPARSE_POINT) <> 0 then Exit;
        if (Item.Attributes and FILE_ATTRIBUTE_DIRECTORY) <> 0 then
          if not PlainTree(Dir + '\' + Item.Name, Depth + 1) then Exit;
      end;
    until not FindNext(Item);
  finally
    FindClose(Item);
  end;
  Result := True;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Hive, Other: HKEY;
  Scope, TargetDir, Registered, AppPath, Location, PrevVersion, Version: String;
  I: Integer;
begin
  Result := '';
  Scope := ExpandConstant('{param:AVORAUPDATE|}');
  if Scope = '' then Exit;

  { Run in Setup's actual privilege context, including after a UAC prompt.
    Never accept a directory override from the unelevated caller. }
  Result := SysErrorMessage(13); { ERROR_INVALID_DATA, localized by Windows }
  if (not WizardSilent) or (Scope <> InstallScope('')) then Exit;
  for I := 1 to ParamCount do begin
    if (Pos('/DIR=', Uppercase(ParamStr(I))) = 1) or
       (Pos('/LOADINF=', Uppercase(ParamStr(I))) = 1) then Exit;
  end;
  if IsAdminInstallMode then begin
    Hive := HKLM64;
    Other := HKCU64;
  end else begin
    Hive := HKCU64;
    Other := HKLM64;
  end;
  if RegKeyExists(Other, Registration) or RegKeyExists(Other, UninstallKey) or
     RegKeyExists(HKLM32, Registration) or RegKeyExists(HKLM32, UninstallKey) then Exit;
  if not RegQueryStringValue(Hive, Registration, 'Scope', Registered) then Exit;
  if Registered <> Scope then Exit;
  if not RegQueryStringValue(Hive, Registration, 'Root', Registered) then Exit;
  if not RegQueryStringValue(Hive, Registration, 'Version', PrevVersion) then Exit;
  if not RegQueryStringValue(Hive, UninstallKey, 'Inno Setup: App Path', AppPath) then Exit;
  if not RegQueryStringValue(Hive, UninstallKey, 'InstallLocation', Location) then Exit;
  if not RegQueryStringValue(Hive, UninstallKey, 'DisplayVersion', Version) then Exit;
  TargetDir := ExpandConstant('{app}');
  if (PrevVersion <> Version) or (CompareText(Registered, TargetDir) <> 0) or
     (CompareText(AppPath, TargetDir) <> 0) or
     (CompareText(RemoveBackslashUnlessRoot(Location), TargetDir) <> 0) then Exit;
  if IsAdminInstallMode and
     (CompareText(TargetDir, ExpandConstant('{commonpf64}\Avora')) <> 0) then Exit;
  if not PlainPath(TargetDir + '\avora-install.json') then Exit;
  if not PlainPath(TargetDir + '\Avora.exe') then Exit;
  if not PlainTree(TargetDir, 0) then Exit;
  if CheckForMutexes('Local\Avora.Desktop.SingleInstance') then Exit;
  Result := '';
end;
