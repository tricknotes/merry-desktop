; Installs for the current user only: no administrator rights are needed.
;   makensis -DVERSION=0.1.0 -DBIN=<folder with the exe files> -DOUT=<setup.exe> installer.nsi
; /S installs and uninstalls without questions.
Unicode true
!include "MUI2.nsh"
!define KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\merry-desktop"

Name "Merry Desktop"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\Merry Desktop"
InstallDirRegKey HKCU "${KEY}" "InstallLocation"
RequestExecutionLevel user
SetCompressor /SOLID lzma

!define MUI_ICON "${BIN}\icon.ico"
!define MUI_UNICON "${BIN}\icon.ico"
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\merry-desktop.exe"
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
; The first one is for a Windows in any other language.
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "Japanese"

Section "Install"
  ; An update replaces the exe, which a running app would block.
  nsExec::Exec 'taskkill /IM merry-desktop.exe /F'
  Pop $0
  Sleep 500
  SetOutPath "$INSTDIR"
  File "${BIN}\merry-desktop.exe"
  File "${BIN}\merry.exe"
  File "${BIN}\LICENSE"
  File "${BIN}\THIRD_PARTY_NOTICES.txt"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Merry Desktop.lnk" "$INSTDIR\merry-desktop.exe"
  WriteRegStr HKCU "${KEY}" "DisplayName" "Merry Desktop"
  WriteRegStr HKCU "${KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${KEY}" "Publisher" "merry-desktop"
  WriteRegStr HKCU "${KEY}" "DisplayIcon" "$INSTDIR\merry-desktop.exe"
  WriteRegStr HKCU "${KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${KEY}" "NoRepair" 1
SectionEnd

; The settings and the VM stay: they can hold data of the user.
Section "Uninstall"
  nsExec::Exec 'taskkill /IM merry-desktop.exe /F'
  Pop $0
  Sleep 500
  Delete "$INSTDIR\merry-desktop.exe"
  Delete "$INSTDIR\merry.exe"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\Merry Desktop.lnk"
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "merry-desktop"
  DeleteRegKey HKCU "${KEY}"
SectionEnd
