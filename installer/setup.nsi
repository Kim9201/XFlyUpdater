Unicode true
ManifestDPIAware true

!include "MUI2.nsh"
SetCompressor /SOLID lzma

!define APP_NAME "XFlyUpdater"
!define APP_VERSION "1.0.0"
!define APP_EXE "XFlyUpdater.exe"
!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\XFlyUpdater"

Name "${APP_NAME}"
OutFile "${__FILEDIR__}\..\release\XFlyUpdater-Setup-1.0.0.exe"
InstallDir "$LOCALAPPDATA\Programs\XFlyUpdater"
InstallDirRegKey HKCU "Software\XFlyUpdater" "InstallDir"
RequestExecutionLevel user
BrandingText "${APP_NAME} ${APP_VERSION}"
VIProductVersion "1.0.0.0"
VIAddVersionKey "ProductName" "${APP_NAME}"
VIAddVersionKey "FileVersion" "1.0.0"
VIAddVersionKey "ProductVersion" "1.0.0"
VIAddVersionKey "FileDescription" "${APP_NAME} 安装程序"
VIAddVersionKey "CompanyName" "XFlySim"
VIAddVersionKey "LegalCopyright" "XFlySim"

!define MUI_ICON "${__FILEDIR__}\..\build\windows\icon.ico"
!define MUI_UNICON "${__FILEDIR__}\..\build\windows\icon.ico"
!define MUI_ABORTWARNING
!define MUI_WELCOMEPAGE_TITLE "安装 ${APP_NAME}"
!define MUI_WELCOMEPAGE_TEXT "这个向导将引导你安装 ${APP_NAME}。$\r$\n$\r$\n安装包只包含更新中心，不包含 XVoice 或其他软件。安装完成后会显示 XVoice 的安装位置设置。$\r$\n$\r$\n点击“下一步”继续。"
!define MUI_FINISHPAGE_TITLE "安装完成"
!define MUI_FINISHPAGE_TEXT "${APP_NAME} 已安装。首次启动时会显示 XVoice 安装位置设置。"
!define MUI_FINISHPAGE_RUN "$INSTDIR\${APP_EXE}"
!define MUI_FINISHPAGE_RUN_TEXT "运行 ${APP_NAME}"
!define MUI_FINISHPAGE_NOREBOOTSUPPORT

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"

Function .onInit
  ; Prefer D drive on this workstation when it exists; otherwise use per-user LocalAppData.
  ; Do not override an explicit /D=... silent-install directory.
  StrCmp $INSTDIR "$LOCALAPPDATA\Programs\XFlyUpdater" 0 done
  IfFileExists "D:\*.*" 0 done
  StrCpy $INSTDIR "D:\XFlyUpdater"
done:
FunctionEnd

Section "XFlyUpdater" SecMain
  SectionIn RO
  SetOutPath "$INSTDIR"
  File "${__FILEDIR__}\payload\XFlyUpdater.exe"
  File "/oname=xflyupdater.mode" "${__FILEDIR__}\payload\xflyupdater.mode"
  WriteUninstaller "$INSTDIR\Uninstall.exe"

  WriteRegStr HKCU "Software\XFlyUpdater" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "Publisher" "XFlySim"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\${APP_EXE},0"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${UNINSTALL_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1

  CreateDirectory "$SMPROGRAMS\XFlyUpdater"
  CreateShortCut "$SMPROGRAMS\XFlyUpdater\XFlyUpdater.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\${APP_EXE}" 0 SW_SHOWNORMAL "" "XFlyUpdater"
  CreateShortCut "$DESKTOP\XFlyUpdater.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\${APP_EXE}" 0 SW_SHOWNORMAL "" "XFlyUpdater"
SectionEnd

Section "Uninstall"
  Delete "$DESKTOP\XFlyUpdater.lnk"
  Delete "$SMPROGRAMS\XFlyUpdater\XFlyUpdater.lnk"
  RMDir "$SMPROGRAMS\XFlyUpdater"

  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\xflyupdater.mode"
  Delete "$INSTDIR\Uninstall.exe"
  ; Wails/WebView2 runtime data created next to the installed executable.
  RMDir /r "$INSTDIR\data"
  RMDir "$INSTDIR"

  ; Configuration, downloaded official archives and other updater-owned data.
  RMDir /r "$LOCALAPPDATA\XFlyUpdater"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\XFlyUpdater"
  DeleteRegKey HKCU "Software\XFlyUpdater"
  ; Intentionally do not remove D:\XVoice or the shared .NET runtime.
  ; XVoice is a separately managed product; removing the updater keeps it usable.
SectionEnd
