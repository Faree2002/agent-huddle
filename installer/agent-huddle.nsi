; Agent Huddle: instalador para Windows (Setup.exe).
;
; Se compila con NSIS 3 (makensis), en Linux o en Windows, desde scripts/build-release.sh:
;   makensis -DVERSION=0.5.0 -DVERSION_QUAD=0.5.0.0 -DSRCDIR=<carpeta con los .exe> \
;            -DOUTFILE=<Setup.exe> installer/agent-huddle.nsi
;
; Instala para el usuario actual, sin permisos de administrador, en
; %LOCALAPPDATA%\Programs\AgentHuddle (la misma carpeta que "huddle setup", así que actualiza
; también una instalación hecha con el zip). Los hooks de Claude Code se muestran en un cuadro de
; diálogo y solo se registran si el usuario dice que sí (huddlew.exe install-hooks --gui).
; El desinstalador quita los hooks, los accesos directos y el programa. El historial y la
; configuración se conservan salvo que el usuario desmarque «Conservar mi historial y
; configuración»; en modo silencioso (/S) se conservan siempre.

Unicode true
ManifestDPIAware true
RequestExecutionLevel user
SetCompressor /SOLID lzma

!ifndef VERSION
  !error "Falta -DVERSION=X.Y.Z"
!endif
!ifndef VERSION_QUAD
  !define VERSION_QUAD "${VERSION}.0"
!endif
!ifndef SRCDIR
  !error "Falta -DSRCDIR=<carpeta con huddle.exe y huddlew.exe>"
!endif
!ifndef OUTFILE
  !define OUTFILE "AgentHuddle-Setup-${VERSION}.exe"
!endif

!define APPNAME "Agent Huddle"
!define APPEXE "huddlew.exe"
!define UNINSTKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\AgentHuddle"
!ifndef ICON
  !define ICON "${__FILEDIR__}/../assets/branding/agent-huddle.ico"
!endif

Name "${APPNAME}"
OutFile "${OUTFILE}"
InstallDir "$LOCALAPPDATA\Programs\AgentHuddle"
InstallDirRegKey HKCU "${UNINSTKEY}" "InstallLocation"
BrandingText "${APPNAME} ${VERSION}"

VIProductVersion "${VERSION_QUAD}"
VIAddVersionKey /LANG=1034 "ProductName" "${APPNAME}"
VIAddVersionKey /LANG=1034 "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=1034 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=1034 "FileDescription" "Instalador de Agent Huddle"
VIAddVersionKey /LANG=1034 "CompanyName" "Agent Huddle"
VIAddVersionKey /LANG=1034 "LegalCopyright" "Copyright (c) 2026 Fabricio Pereira. Licencia MIT."

!include "MUI2.nsh"
!include "nsDialogs.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"

!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_ABORTWARNING

!define MUI_WELCOMEPAGE_TITLE "Instalar ${APPNAME} ${VERSION}"
!define MUI_WELCOMEPAGE_TEXT "Agent Huddle es una consola local para supervisar en tiempo real a tus agentes de Claude Code, sin gastar tokens.$\r$\n$\r$\nEl instalador copia el programa a tu carpeta de usuario (no necesita permisos de administrador), crea el acceso directo y te muestra los cambios en la configuración de Claude Code antes de hacerlos.$\r$\n$\r$\nSi Agent Huddle está abierto, se va a cerrar para actualizarlo."
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "${SRCDIR}/LICENSE.txt"
!insertmacro MUI_PAGE_DIRECTORY
Page custom OptionsPage OptionsLeave
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TITLE "${APPNAME} está instalado"
!define MUI_FINISHPAGE_TEXT "Abrilo cuando quieras con el acceso directo «Agent Huddle». Al cerrar la ventana sigue funcionando en la bandeja del sistema (junto al reloj); para cerrarlo del todo usá «Salir» en su menú.$\r$\n$\r$\nLas sesiones nuevas de Claude Code ya envían eventos; si alguna abierta no aparece, reiniciala."
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "Abrir Agent Huddle"
!define MUI_FINISHPAGE_RUN_FUNCTION LaunchApp
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
UninstPage custom un.KeepDataPage un.KeepDataLeave
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "Spanish"

Var Dialog
Var DesktopCheck
Var LanCheck
Var WantDesktop
Var WantLan
Var AppArgs
Var IsUpdate
Var KeepDataCheck
Var KeepData

Function .onInit
  StrCpy $WantDesktop ${BST_CHECKED}
  StrCpy $WantLan ${BST_UNCHECKED}
  ; Keep the phone-access choice of a previous Setup.exe install.
  ReadRegStr $0 HKCU "${UNINSTKEY}" "LanAccess"
  ${If} $0 == "1"
    StrCpy $WantLan ${BST_CHECKED}
  ${EndIf}
  ; ...and the desktop-shortcut choice (an update must not bring back a removed shortcut).
  ReadRegStr $0 HKCU "${UNINSTKEY}" "DesktopShortcut"
  ${If} $0 == "0"
    StrCpy $WantDesktop ${BST_UNCHECKED}
  ${EndIf}
  ; Command line: Setup.exe /S [/LAN] [/NODESKTOP] [/UPDATE]
  ; /UPDATE is what the app passes when it updates itself: reopen it when done.
  ${GetParameters} $1
  StrCpy $IsUpdate "0"
  ClearErrors
  ${GetOptions} $1 "/UPDATE" $2
  ${IfNot} ${Errors}
    StrCpy $IsUpdate "1"
  ${EndIf}
  ClearErrors
  ${GetOptions} $1 "/LAN" $2
  ${IfNot} ${Errors}
    StrCpy $WantLan ${BST_CHECKED}
  ${EndIf}
  ClearErrors
  ${GetOptions} $1 "/NODESKTOP" $2
  ${IfNot} ${Errors}
    StrCpy $WantDesktop ${BST_UNCHECKED}
  ${EndIf}
FunctionEnd

Function OptionsPage
  !insertmacro MUI_HEADER_TEXT "Opciones" "Elegí cómo querés usar Agent Huddle."
  nsDialogs::Create 1018
  Pop $Dialog
  ${If} $Dialog == error
    Abort
  ${EndIf}
  ${NSD_CreateCheckbox} 0 0 100% 12u "Crear un acceso directo en el Escritorio"
  Pop $DesktopCheck
  ${NSD_SetState} $DesktopCheck $WantDesktop
  ${NSD_CreateLabel} 12u 14u 95% 12u "El menú Inicio siempre tiene el acceso directo «Agent Huddle»."
  Pop $0
  ${NSD_CreateCheckbox} 0 36u 100% 12u "Permitir verlo desde el celular (misma red Wi-Fi, con código de acceso)"
  Pop $LanCheck
  ${NSD_SetState} $LanCheck $WantLan
  ${NSD_CreateLabel} 12u 50u 95% 36u "La dirección y el código aparecen en el menú del ícono de la bandeja. La conexión no está cifrada: activalo solo si usás una red Wi-Fi de confianza. Windows puede preguntar por el firewall: permití solo redes privadas."
  Pop $0
  nsDialogs::Show
FunctionEnd

Function OptionsLeave
  ${NSD_GetState} $DesktopCheck $WantDesktop
  ${NSD_GetState} $LanCheck $WantLan
FunctionEnd

; Uninstaller: keep the data unless the user unticks the box. With /S the page is skipped, so
; the default (keep) always applies.
Function un.onInit
  StrCpy $KeepData ${BST_CHECKED}
FunctionEnd

Function un.KeepDataPage
  !insertmacro MUI_HEADER_TEXT "Tus datos" "Elegí si querés conservar el historial de Agent Huddle."
  nsDialogs::Create 1018
  Pop $Dialog
  ${If} $Dialog == error
    Abort
  ${EndIf}
  ${NSD_CreateCheckbox} 0 0 100% 12u "Conservar mi historial y configuración"
  Pop $KeepDataCheck
  ${NSD_SetState} $KeepDataCheck $KeepData
  ${NSD_CreateLabel} 12u 16u 95% 48u "Quedan en $LOCALAPPDATA\AgentHuddle: el historial, la configuración, las copias de seguridad y los logs. Si volvés a instalar Agent Huddle, los usa de nuevo.$\r$\n$\r$\nDesmarcala para borrarlos también (no se puede deshacer)."
  Pop $0
  nsDialogs::Show
FunctionEnd

Function un.KeepDataLeave
  ${NSD_GetState} $KeepDataCheck $KeepData
FunctionEnd

; Closes Agent Huddle (the app and any "huddle serve" console) so its files can be replaced.
!macro CloseHuddle
  nsExec::Exec 'taskkill /IM huddlew.exe /F'
  Pop $0
  nsExec::Exec 'taskkill /IM huddle.exe /F'
  Pop $0
  Sleep 800
!macroend

Section "Agent Huddle" SecMain
  SectionIn RO
  ${If} $WantLan == ${BST_CHECKED}
    StrCpy $AppArgs "app --lan"
  ${Else}
    StrCpy $AppArgs "app"
  ${EndIf}

  DetailPrint "Cerrando Agent Huddle si está abierto..."
  !insertmacro CloseHuddle

  SetOutPath "$INSTDIR"
  SetOverwrite on
  File "${SRCDIR}/huddle.exe"
  File "${SRCDIR}/huddlew.exe"
  File "${SRCDIR}/LICENSE.txt"
  File "${SRCDIR}/THIRD_PARTY_NOTICES.txt"
  WriteUninstaller "$INSTDIR\uninstall.exe"

  DetailPrint "Hooks de Claude Code..."
  ${If} ${Silent}
    ExecWait '"$INSTDIR\${APPEXE}" install-hooks' $0
  ${Else}
    ExecWait '"$INSTDIR\${APPEXE}" install-hooks --gui' $0
  ${EndIf}
  ${If} $0 != 0
    DetailPrint "No se pudieron registrar los hooks (código $0). Probá después con: huddle install-hooks"
  ${EndIf}

  DetailPrint "Accesos directos..."
  CreateShortcut "$SMPROGRAMS\${APPNAME}.lnk" "$INSTDIR\${APPEXE}" "$AppArgs" "$INSTDIR\${APPEXE}" 0 SW_SHOWNORMAL "" "Agent Huddle: consola local de agentes de IA"
  ${If} $WantDesktop == ${BST_CHECKED}
    CreateShortcut "$DESKTOP\${APPNAME}.lnk" "$INSTDIR\${APPEXE}" "$AppArgs" "$INSTDIR\${APPEXE}" 0 SW_SHOWNORMAL "" "Agent Huddle: consola local de agentes de IA"
  ${Else}
    Delete "$DESKTOP\${APPNAME}.lnk"
  ${EndIf}
  ; Refresh Explorer's icon cache so the shortcuts show the current icon.
  nsExec::Exec 'ie4uinit.exe -show'
  Pop $0

  ; "Aplicaciones instaladas" / "Agregar o quitar programas".
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayName" "${APPNAME}"
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTKEY}" "Publisher" "Agent Huddle"
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayIcon" "$INSTDIR\${APPEXE},0"
  WriteRegStr HKCU "${UNINSTKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTKEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNINSTKEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegStr HKCU "${UNINSTKEY}" "URLInfoAbout" "https://github.com/Faree2002/agent-huddle"
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoRepair" 1
  ${If} $WantLan == ${BST_CHECKED}
    WriteRegStr HKCU "${UNINSTKEY}" "LanAccess" "1"
  ${Else}
    WriteRegStr HKCU "${UNINSTKEY}" "LanAccess" "0"
  ${EndIf}
  ${If} $WantDesktop == ${BST_CHECKED}
    WriteRegStr HKCU "${UNINSTKEY}" "DesktopShortcut" "1"
  ${Else}
    WriteRegStr HKCU "${UNINSTKEY}" "DesktopShortcut" "0"
  ${EndIf}
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKCU "${UNINSTKEY}" "EstimatedSize" "$0"

  ; Automatic update: the app closed itself to be replaced; open the new version.
  ${If} $IsUpdate == "1"
    Exec '"$INSTDIR\${APPEXE}" $AppArgs'
  ${EndIf}
SectionEnd

Function LaunchApp
  Exec '"$INSTDIR\${APPEXE}" $AppArgs'
FunctionEnd

Section "Uninstall"
  DetailPrint "Cerrando Agent Huddle..."
  !insertmacro CloseHuddle

  DetailPrint "Quitando los hooks de Agent Huddle de Claude Code (los de otros programas no se tocan)..."
  ${If} ${FileExists} "$INSTDIR\${APPEXE}"
    ExecWait '"$INSTDIR\${APPEXE}" uninstall-hooks' $0
  ${EndIf}

  Delete "$SMPROGRAMS\${APPNAME}.lnk"
  Delete "$DESKTOP\${APPNAME}.lnk"

  Delete "$INSTDIR\huddle.exe"
  Delete "$INSTDIR\huddlew.exe"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"

  ; History, configuration, access codes, backups, logs and the WebView2 profile: only when the
  ; user unticked "Conservar mi historial y configuración" (never with /S).
  ${If} $KeepData == ${BST_UNCHECKED}
    DetailPrint "Borrando el historial y la configuración de Agent Huddle..."
    RMDir /r "$LOCALAPPDATA\AgentHuddle"
  ${Else}
    DetailPrint "Se conservan el historial y la configuración en $LOCALAPPDATA\AgentHuddle."
  ${EndIf}

  DeleteRegKey HKCU "${UNINSTKEY}"
SectionEnd
