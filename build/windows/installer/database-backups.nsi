Unicode true

!ifndef APP_VERSION
  !define APP_VERSION "0.1.2"
!endif
!ifndef BIN_DIR
  !define BIN_DIR "..\..\bin"
!endif
!ifndef NSSM_EXE
  !define NSSM_EXE "..\..\..\.cache\nssm\extract\nssm-2.24\win64\nssm.exe"
!endif
!ifndef LICENSE_FILE
  !define LICENSE_FILE "..\..\..\LICENSE"
!endif
!ifndef ICON_FILE
  !define ICON_FILE "..\icon.ico"
!endif
!ifndef OUT_FILE
  !define OUT_FILE "..\..\..\dist\database-backups-${APP_VERSION}-windows-amd64-setup.exe"
!endif

!define APP_NAME "Database Backups"
!define APP_PUBLISHER "ManveruPL"
!define APP_URL "https://github.com/ManveruPL/Database-Backups"
!define APP_EXE "database-backups.exe"
!define CLI_EXE "dbbackup-cli.exe"
!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\DatabaseBackups"
!define START_MENU_DIR "Database Backups"

!include "MUI2.nsh"
!include "x64.nsh"
!include "FileFunc.nsh"
!include "Sections.nsh"

Name "${APP_NAME} ${APP_VERSION}"
OutFile "${OUT_FILE}"
InstallDir "$PROGRAMFILES64\${APP_NAME}"
InstallDirRegKey HKLM "${UNINSTALL_KEY}" "InstallLocation"
RequestExecutionLevel admin
SetCompressor /SOLID lzma

VIProductVersion "0.1.2.0"
VIAddVersionKey "ProductName" "${APP_NAME}"
VIAddVersionKey "CompanyName" "${APP_PUBLISHER}"
VIAddVersionKey "FileDescription" "${APP_NAME} Installer"
VIAddVersionKey "FileVersion" "${APP_VERSION}"
VIAddVersionKey "ProductVersion" "${APP_VERSION}"
VIAddVersionKey "LegalCopyright" "Copyright © 2026 Michał Świątek"

!define MUI_ABORTWARNING
!define MUI_ICON "${ICON_FILE}"
!define MUI_UNICON "${ICON_FILE}"

; Pages
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "${LICENSE_FILE}"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES

!define MUI_FINISHPAGE_RUN "$INSTDIR\${APP_EXE}"
!define MUI_FINISHPAGE_RUN_TEXT "Launch ${APP_NAME} now"
!insertmacro MUI_PAGE_FINISH

; Uninstaller pages
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

Var PowerShellExe

Function .onInit
  SetRegView 64
  ${IfNot} ${RunningX64}
    MessageBox MB_OK|MB_ICONSTOP "This installer requires 64-bit Windows."
    Abort
  ${EndIf}
  StrCpy $PowerShellExe "$SYSDIR\WindowsPowerShell\v1.0\powershell.exe"
FunctionEnd

Function un.onInit
  SetRegView 64
  StrCpy $PowerShellExe "$SYSDIR\WindowsPowerShell\v1.0\powershell.exe"
FunctionEnd

Section "Database Backups (App & CLI)" SecCore
  SectionIn RO

  SetOutPath "$INSTDIR"

  ; Stop running service or app cleanly before overwriting binaries during upgrades.
  nsExec::ExecToLog 'sc.exe stop DatabaseBackups'
  nsExec::ExecToLog 'taskkill.exe /F /IM "${APP_EXE}"'

  File "${BIN_DIR}\${APP_EXE}"
  File "${BIN_DIR}\${CLI_EXE}"
  File /oname=nssm.exe "${NSSM_EXE}"
  File "setup-helper.ps1"
  File /oname=LICENSE.txt "${LICENSE_FILE}"

  ; Start Menu shortcuts
  CreateDirectory "$SMPROGRAMS\${START_MENU_DIR}"
  CreateShortCut "$SMPROGRAMS\${START_MENU_DIR}\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\${APP_EXE}" 0
  CreateShortCut "$SMPROGRAMS\${START_MENU_DIR}\Uninstall ${APP_NAME}.lnk" "$INSTDIR\Uninstall.exe" "" "$INSTDIR\Uninstall.exe" 0

  ; Write uninstaller
  WriteUninstaller "$INSTDIR\Uninstall.exe"

  ; Add/Remove Programs metadata
  WriteRegStr HKLM "${UNINSTALL_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKLM "${UNINSTALL_KEY}" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKLM "${UNINSTALL_KEY}" "Publisher" "${APP_PUBLISHER}"
  WriteRegStr HKLM "${UNINSTALL_KEY}" "URLInfoAbout" "${APP_URL}"
  WriteRegStr HKLM "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\${APP_EXE}"
  WriteRegStr HKLM "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKLM "${UNINSTALL_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKLM "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNINSTALL_KEY}" "NoRepair" 1

  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKLM "${UNINSTALL_KEY}" "EstimatedSize" "$0"
SectionEnd

Section "Add CLI (dbbackup-cli) to System PATH" SecPath
  DetailPrint "Adding $INSTDIR to system PATH..."
  nsExec::ExecToLog '"$PowerShellExe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$INSTDIR\setup-helper.ps1" -Action add-path -InstallDir "$INSTDIR"'
  Pop $0
  ${If} $0 != 0
    MessageBox MB_OK|MB_ICONEXCLAMATION "Warning: Failed to update system PATH (exit code $0). You can add $INSTDIR manually."
  ${EndIf}
SectionEnd

Section "Create Desktop Shortcut" SecDesktop
  DetailPrint "Creating Desktop shortcut..."
  CreateShortCut "$DESKTOP\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\${APP_EXE}" 0
SectionEnd

Section "Install Background Scheduler Service (NSSM)" SecService
  DetailPrint "Installing DatabaseBackups background service via NSSM..."
  nsExec::ExecToLog '"$PowerShellExe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$INSTDIR\setup-helper.ps1" -Action install-service -InstallDir "$INSTDIR"'
  Pop $0
  ${If} $0 != 0
    MessageBox MB_OK|MB_ICONEXCLAMATION "Warning: Failed to install/start the DatabaseBackups background service (exit code $0). See %ProgramData%\DatabaseBackups\logs for details."
  ${EndIf}
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecCore} "Installs the Database Backups desktop UI, dbbackup-cli command-line tool, NSSM service helper, and Start Menu shortcuts."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecPath} "Adds the installation folder to the machine PATH so you can run 'dbbackup-cli' from any terminal without specifying its full path."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} "Creates a Database Backups shortcut on the Desktop."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecService} "Registers and starts the DatabaseBackups Windows service using NSSM so scheduled backups run automatically even when the UI is closed or no user is logged in. Data is stored in %ProgramData%\DatabaseBackups."
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Section "Uninstall"
  DetailPrint "Stopping Database Backups..."
  nsExec::ExecToLog 'taskkill.exe /F /IM "${APP_EXE}"'

  IfFileExists "$INSTDIR\setup-helper.ps1" 0 +5
    DetailPrint "Removing DatabaseBackups service..."
    nsExec::ExecToLog '"$PowerShellExe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$INSTDIR\setup-helper.ps1" -Action remove-service -InstallDir "$INSTDIR"'
    DetailPrint "Removing $INSTDIR from system PATH..."
    nsExec::ExecToLog '"$PowerShellExe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$INSTDIR\setup-helper.ps1" -Action remove-path -InstallDir "$INSTDIR"'

  Delete "$DESKTOP\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${START_MENU_DIR}\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${START_MENU_DIR}\Uninstall ${APP_NAME}.lnk"
  RMDir "$SMPROGRAMS\${START_MENU_DIR}"

  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\${CLI_EXE}"
  Delete "$INSTDIR\nssm.exe"
  Delete "$INSTDIR\setup-helper.ps1"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"

  DeleteRegKey HKLM "${UNINSTALL_KEY}"
SectionEnd
