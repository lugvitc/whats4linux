# Whats4Linux per-user Windows installer.
#
# Ported from the older Wails app's installer (amazingwhats) and adapted to
# the native GTK runtime bundle: instead of one WebView2-backed exe this
# installs the whole staged runtime (bin/, lib/, share/) that
# scripts/build-windows.sh produces.
#
# Build from the repository root (see scripts/build-installer.ps1):
#   powershell -File scripts/build-installer.ps1
#
# NSIS sets its compiler working directory to the folder of this script, so
# every relative path below is relative to packaging/windows/:
#   ..\..\build\bin\Whats4Linux  -> staged runtime (bin/Whats4Linux.exe, lib/, share/)
#   ..\..\build\appicon.ico      -> icon generated from build/appicon.png
#   ..\..\LICENSE               -> AGPL-3.0 text

Unicode true

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "Sections.nsh"
!include "FileFunc.nsh"
!include "x64.nsh"
!include "WinVer.nsh"

# ---------------------------------------------------------------------------
# Product identity.
# ---------------------------------------------------------------------------
!define PRODUCT_NAME "Whats4Linux"
!define PUBLISHER    "lugvitc"
!define APP_EXE_NAME "Whats4Linux.exe"
!define APP_DIR_NAME "Whats4Linux"
# Must match misc.APP_NAME in internal/misc/misc.go: the config dir is
# %APPDATA%\<name> and the cache dir is %LOCALAPPDATA%\<name>.
!define APP_DATA_NAME "whats4linux"

# APP_VERSION feeds VIProductVersion and must be four numeric components;
# scripts/build-installer.ps1 normalizes it. DISPLAY_VERSION is what users see.
!ifndef APP_VERSION
  !define APP_VERSION "1.0.0.0"
!endif
!ifndef DISPLAY_VERSION
  !define DISPLAY_VERSION "1.0.0"
!endif

# Compile-time inputs. The defaults resolve from packaging/windows/ to the
# repository root, so a plain `makensis packaging/windows/installer.nsi`
# works after scripts/build-windows.sh.
!ifndef PAYLOAD_DIR
  !define PAYLOAD_DIR "..\..\build\bin\Whats4Linux"
!endif
!ifndef OUT_FILE
  !define OUT_FILE "..\..\build\bin\Whats4Linux-Setup-x64.exe"
!endif

# Standard per-user Add/Remove Programs key (no custom/vendor registry keys).
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}"
# The app registers itself here for its notifications (internal/notify, appID).
!define TOAST_KEY "Software\Classes\AppUserModelId\Whats4Linux"

# Per-user install: no UAC prompt, no Program Files write.
RequestExecutionLevel user

VIProductVersion "${APP_VERSION}"
VIFileVersion    "${APP_VERSION}"
VIAddVersionKey "ProductName"     "${PRODUCT_NAME}"
VIAddVersionKey "CompanyName"     "${PUBLISHER}"
VIAddVersionKey "FileDescription" "${PRODUCT_NAME} Installer"
VIAddVersionKey "ProductVersion"  "${DISPLAY_VERSION}"
VIAddVersionKey "FileVersion"     "${DISPLAY_VERSION}"
VIAddVersionKey "LegalCopyright"  "Copyright (c) lugvitc. Licensed under AGPL-3.0."

ManifestDPIAware true
SetCompressor /SOLID lzma

Name "${PRODUCT_NAME} ${DISPLAY_VERSION}"
OutFile "${OUT_FILE}"
InstallDir "$LOCALAPPDATA\Programs\${APP_DIR_NAME}"
InstallDirRegKey HKCU "${UNINST_KEY}" "InstallLocation"
ShowInstDetails show
ShowUninstDetails show

# ---------------------------------------------------------------------------
# UI: the AGPL-3.0 text comes from the real repository-root LICENSE file.
# ---------------------------------------------------------------------------
!ifdef APP_ICON
  !define MUI_ICON "${APP_ICON}"
  !define MUI_UNICON "${APP_ICON}"
!endif
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_NOAUTOCLOSE
# Say which folders .onVerifyInstDir accepts, or a greyed-out Next is a riddle.
!define MUI_DIRECTORYPAGE_TEXT_TOP "Setup will install $(^NameDA) in the following folder. Choose a new or empty folder, or the folder of an earlier ${PRODUCT_NAME} installation: uninstalling removes the whole folder. $_CLICK"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "..\..\LICENSE"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

# ---------------------------------------------------------------------------
# Install: the runtime bundle (required) + optional shortcuts.
# ---------------------------------------------------------------------------
Section "!${PRODUCT_NAME} (required)" SEC_MAIN
  SetShellVarContext current

  # The folder page already refuses such a folder (.onVerifyInstDir); this
  # also covers an install that never shows that page (/S, /D=...).
  Call CheckInstallDir
  ${If} $R9 == 0
    Abort "$INSTDIR holds other files. Choose a new or empty folder."
  ${EndIf}

  SetOutPath "$INSTDIR"

  DetailPrint "Installing ${PRODUCT_NAME} ${DISPLAY_VERSION} to $INSTDIR"

  # Remove the previous bundle first: File /r overwrites but never deletes,
  # and stale GTK DLLs or plugins from an older version can break startup.
  # Account data lives outside $INSTDIR, so this is safe for upgrades.
  RMDir /r "$INSTDIR\bin"
  RMDir /r "$INSTDIR\lib"
  RMDir /r "$INSTDIR\libexec"
  RMDir /r "$INSTDIR\share"

  # bin/Whats4Linux.exe plus the GTK runtime it discovers relative to it
  # (lib/, share/, ffmpeg.exe when the toolchain had one) and LICENSE.
  File /r "${PAYLOAD_DIR}\*"

  WriteUninstaller "$INSTDIR\uninstall.exe"

  CreateDirectory "$SMPROGRAMS\${PRODUCT_NAME}"
  CreateShortcut "$SMPROGRAMS\${PRODUCT_NAME}\${PRODUCT_NAME}.lnk" \
      "$INSTDIR\bin\${APP_EXE_NAME}" "" "$INSTDIR\bin\${APP_EXE_NAME}" 0
  DetailPrint "Start Menu shortcut: $SMPROGRAMS\${PRODUCT_NAME}\${PRODUCT_NAME}.lnk"

  # Add/Remove Programs entry under HKCU (per-user, no admin rights needed).
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "${PRODUCT_NAME}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${DISPLAY_VERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "Publisher" "${PUBLISHER}"
  WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" "$\"$INSTDIR\uninstall.exe$\""
  WriteRegStr HKCU "${UNINST_KEY}" "QuietUninstallString" "$\"$INSTDIR\uninstall.exe$\" /S"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$\"$INSTDIR\bin\${APP_EXE_NAME},0$\""
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKCU "${UNINST_KEY}" "EstimatedSize" "$0"

  DetailPrint "Installed executable: $INSTDIR\bin\${APP_EXE_NAME}"
SectionEnd

Section /o "Desktop shortcut" SEC_DESKTOP
  SetShellVarContext current
  CreateShortcut "$DESKTOP\${PRODUCT_NAME}.lnk" \
      "$INSTDIR\bin\${APP_EXE_NAME}" "" "$INSTDIR\bin\${APP_EXE_NAME}" 0
  DetailPrint "Desktop shortcut: $DESKTOP\${PRODUCT_NAME}.lnk"
SectionEnd

Function .onInit
  SetShellVarContext current

  ${IfNot} ${AtLeastWin10}
    MessageBox MB_OK|MB_ICONSTOP "${PRODUCT_NAME} requires Windows 10 or later."
    Abort
  ${EndIf}
  # The payload is x64: native on x64 Windows, emulated on Windows 11 ARM64.
  ${IfNot} ${RunningX64}
    ${IfNot} ${IsNativeARM64}
      MessageBox MB_OK|MB_ICONSTOP "${PRODUCT_NAME} requires 64-bit Windows (x64 or ARM64)."
      Abort
    ${EndIf}
  ${EndIf}

  # Core install is mandatory; only the desktop shortcut is optional.
  IntOp $0 ${SF_SELECTED} | ${SF_RO}
  SectionSetFlags ${SEC_MAIN} $0
FunctionEnd

# The install wipes bin/, lib/, libexec/ and share/ under $INSTDIR and the
# uninstaller removes $INSTDIR as a whole, so the folder must be ours alone.
# Sets $R9 to 1 when $INSTDIR is new, empty or an earlier install, else to 0.
Function CheckInstallDir
  StrCpy $R9 1
  ${IfNot} ${FileExists} "$INSTDIR\bin\${APP_EXE_NAME}"
    # DirState: 0 = empty, 1 = holds files, -1 = does not exist.
    ${DirState} "$INSTDIR" $R9
    ${If} $R9 == 1
      StrCpy $R9 0
    ${Else}
      StrCpy $R9 1
    ${EndIf}
  ${EndIf}
FunctionEnd

# Called for every change on the folder page: Abort greys out Next.
Function .onVerifyInstDir
  Call CheckInstallDir
  ${If} $R9 == 0
    Abort
  ${EndIf}
FunctionEnd

# ---------------------------------------------------------------------------
# Uninstall: shortcuts, ARP key, install dir. Account data is offered, never
# silently deleted: reinstalling keeps chats when the user chooses to keep it.
# ---------------------------------------------------------------------------
Function un.onInit
  SetShellVarContext current

  # $INSTDIR in an uninstaller is just where uninstall.exe happens to lie, so
  # a copied uninstaller could delete an arbitrary tree. Trust only the
  # registered install location, and only if it holds our executable.
  ReadRegStr $0 HKCU "${UNINST_KEY}" "InstallLocation"
  ${If} $0 == ""
  ${OrIfNot} ${FileExists} "$0\bin\${APP_EXE_NAME}"
    IfSilent un_abort 0
    MessageBox MB_OK|MB_ICONSTOP \
      "${PRODUCT_NAME} is not registered as installed for this user. Aborting."
    un_abort:
    SetErrorLevel 2
    Abort
  ${EndIf}
  StrCpy $INSTDIR $0

  IfSilent un_skip_warning 0
  MessageBox MB_YESNO|MB_ICONEXCLAMATION \
    "Close ${PRODUCT_NAME} before uninstalling.$\r$\n$\r$\nContinue?" \
    IDYES un_skip_warning
  Abort
  un_skip_warning:
FunctionEnd

Section "Uninstall"
  SetShellVarContext current
  DetailPrint "Uninstalling ${PRODUCT_NAME} ${DISPLAY_VERSION}"

  DetailPrint "Removing Start Menu shortcut: $SMPROGRAMS\${PRODUCT_NAME}\${PRODUCT_NAME}.lnk"
  Delete /REBOOTOK "$SMPROGRAMS\${PRODUCT_NAME}\${PRODUCT_NAME}.lnk"
  RMDir /REBOOTOK "$SMPROGRAMS\${PRODUCT_NAME}"

  DetailPrint "Removing desktop shortcut: $DESKTOP\${PRODUCT_NAME}.lnk"
  Delete /REBOOTOK "$DESKTOP\${PRODUCT_NAME}.lnk"

  DetailPrint "Removing Add/Remove Programs entry: HKCU\${UNINST_KEY}"
  DeleteRegKey HKCU "${UNINST_KEY}"
  DetailPrint "Removing notification registration: HKCU\${TOAST_KEY}"
  DeleteRegKey HKCU "${TOAST_KEY}"

  DetailPrint "Removing install directory: $INSTDIR"
  RMDir /r /REBOOTOK "$INSTDIR"

  IfSilent keep_data
  MessageBox MB_YESNO|MB_ICONEXCLAMATION|MB_DEFBUTTON2 \
    "Also delete your local ${PRODUCT_NAME} session and message history?$\r$\n$\r$\nThis permanently removes:$\r$\n  $APPDATA\${APP_DATA_NAME} (session, messages, settings)$\r$\n  $LOCALAPPDATA\${APP_DATA_NAME} (media and thumbnail cache)$\r$\n$\r$\nChoose No to keep them for a future reinstall." \
    IDNO keep_data

  DetailPrint "Removing account data: $APPDATA\${APP_DATA_NAME}"
  RMDir /r /REBOOTOK "$APPDATA\${APP_DATA_NAME}"
  DetailPrint "Removing account cache: $LOCALAPPDATA\${APP_DATA_NAME}"
  RMDir /r /REBOOTOK "$LOCALAPPDATA\${APP_DATA_NAME}"

  keep_data:
  DetailPrint "Uninstall complete."
SectionEnd
