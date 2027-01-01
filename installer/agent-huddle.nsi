; Agent Huddle: instalador para Windows (Setup.exe).
;
; Se compila con NSIS 3 (makensis), en Linux o en Windows, desde scripts/build-release.sh:
;   makensis -DVERSION=0.5.0 -DVERSION_QUAD=0.5.0.0 -DSRCDIR=<carpeta con los .exe> \
;            -DOUTFILE=<Setup.exe> installer/agent-huddle.nsi
;
; Instala para el usuario actual, sin permisos de administrador, en
; %LOCALAPPDATA%\Programs\AgentHuddle (la misma carpeta que "huddle setup", así que actualiza
; también una instalación hecha con el zip). Los hooks de Claude Code se muestran en un cuadro de
; diálogo y solo se registran si el usuario dice que sí (huddlew.exe install-hooks --gui). Si dice
; que no, se guarda HooksDeclined=1 y las instalaciones silenciosas (/S) y las actualizaciones
; (/UPDATE, /KEEPHOOKS) solo refrescan los hooks que ya existan: nunca los agregan.
; El desinstalador quita los hooks, los accesos directos y el programa. El historial y la
; configuración se conservan salvo que el usuario desmarque «Conservar mi historial y
; configuración»; en modo silencioso (/S) se conservan siempre. Si pide borrarlos y no se puede
; cerrar la sesión de Google de Gemini, avisa y se detiene antes de quitar nada.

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
!include "WordFunc.nsh"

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
Var KeepHooks
Var HooksDeclined
Var NoRun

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
  ; ...and whether the user said "No" to the hooks (written below after install-hooks --gui).
  ClearErrors
  ReadRegDWORD $HooksDeclined HKCU "${UNINSTKEY}" "HooksDeclined"
  ${If} ${Errors}
    StrCpy $HooksDeclined "0"
  ${EndIf}
  ; Command line: Setup.exe /S [/LAN] [/NODESKTOP] [/UPDATE] [/KEEPHOOKS] [/NORUN] [/ALLOWDOWNGRADE]
  ; /UPDATE is what the app passes when it updates itself: reopen it when done.
  ; /KEEPHOOKS (implied by /UPDATE): only refresh existing hooks, never add them.
  ; /NORUN: do not reopen it (huddle update-apply opens it after checking the new version).
  ${GetParameters} $1
  StrCpy $IsUpdate "0"
  StrCpy $KeepHooks "0"
  StrCpy $NoRun "0"
  ClearErrors
  ${GetOptions} $1 "/NORUN" $2
  ${IfNot} ${Errors}
    StrCpy $NoRun "1"
  ${EndIf}
  ClearErrors
  ${GetOptions} $1 "/UPDATE" $2
  ${IfNot} ${Errors}
    StrCpy $IsUpdate "1"
    StrCpy $KeepHooks "1"
  ${EndIf}
  ClearErrors
  ${GetOptions} $1 "/KEEPHOOKS" $2
  ${IfNot} ${Errors}
    StrCpy $KeepHooks "1"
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
  ; Downgrade guard: installing an older version than the installed one (DisplayVersion) asks
  ; first, since its database may be too new for it. /ALLOWDOWNGRADE skips the question; a silent
  ; install without it refuses (exit code 4). Pre-release suffixes (-rc1) are not compared.
  ReadRegStr $3 HKCU "${UNINSTKEY}" "DisplayVersion"
  ${If} $3 != ""
    ${WordFind} "$3" "-" "+1{" $4
    ${WordFind} "${VERSION}" "-" "+1{" $5
    ${VersionCompare} "$4" "$5" $6
    ${If} $6 == "1"
      ClearErrors
      ${GetOptions} $1 "/ALLOWDOWNGRADE" $2
      ${If} ${Errors}
        MessageBox MB_YESNO|MB_ICONEXCLAMATION|MB_DEFBUTTON2 "Ya está instalada la versión $3 de ${APPNAME}, más nueva que esta (${VERSION}).$\r$\n$\r$\nUna versión anterior puede no abrir el historial que guardó la nueva (la base de datos no se borra: vuelve a verse al reinstalar la versión nueva).$\r$\n$\r$\n¿Instalar la versión ${VERSION} de todos modos?" /SD IDNO IDYES downgrade_ok
        SetErrorLevel 4
        Quit
        downgrade_ok:
      ${EndIf}
    ${EndIf}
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

; Closes the Agent Huddle app installed in $INSTDIR so its files can be replaced, with
; "huddle close-app": it asks the app to quit (event Local\AgentHuddle.Quit) and waits for the
; mutex Local\AgentHuddle.App, up to 30 s. Only as a last resort it ends huddlew.exe of this
; folder, by full path. Never by image name: hooks in progress, "huddle serve" and copies in other
; folders are left alone. EXE is the huddle.exe that runs it.
!macro CloseHuddle EXE
  ${If} ${FileExists} "${EXE}"
    nsExec::ExecToLog '"${EXE}" close-app --dir "$INSTDIR"'
    Pop $0
    ${If} $0 != 0
      DetailPrint "No se pudo cerrar Agent Huddle (código $0)."
    ${EndIf}
  ${EndIf}
!macroend

Section "Agent Huddle" SecMain
  SectionIn RO
  ${If} $WantLan == ${BST_CHECKED}
    StrCpy $AppArgs "app --lan"
  ${Else}
    StrCpy $AppArgs "app"
  ${EndIf}

  DetailPrint "Cerrando Agent Huddle si está abierto..."
  ; The huddle.exe being installed closes it (an installed older one has no close-app).
  InitPluginsDir
  File "/oname=$PLUGINSDIR\huddle-close.exe" "${SRCDIR}/huddle.exe"
  !insertmacro CloseHuddle "$PLUGINSDIR\huddle-close.exe"

  ; Installed by the user, not by huddle update-apply (/NORUN): this version replaces whatever an
  ; interrupted update left, so its rescue must not run afterwards. If that update (or its rescue)
  ; is still working on these files, stop.
  ${If} $NoRun != "1"
    nsExec::ExecToLog '"$PLUGINSDIR\huddle-close.exe" update-discard'
    Pop $0
    ${If} $0 != 0
      MessageBox MB_OK|MB_ICONSTOP "No se puede instalar ahora: Agent Huddle se está actualizando. Esperá un momento y volvé a abrir este instalador." /SD IDOK
      SetErrorLevel 5
      Abort "Agent Huddle se está actualizando (código $0)."
    ${EndIf}
  ${EndIf}

  ; huddle.exe may be in use (a hook in progress, "huddle serve"): a running .exe can be renamed
  ; but not overwritten. The app removes *.old at its next start. An existing huddle.exe.old is
  ; huddle update-apply's way back and is left alone.
  ${IfNot} ${FileExists} "$INSTDIR\huddle.exe.old"
    Rename "$INSTDIR\huddle.exe" "$INSTDIR\huddle.exe.old"
  ${EndIf}

  SetOutPath "$INSTDIR"
  SetOverwrite on
  File "${SRCDIR}/huddle.exe"
  File "${SRCDIR}/huddlew.exe"
  File "${SRCDIR}/LICENSE.txt"
  File "${SRCDIR}/THIRD_PARTY_NOTICES.txt"
  WriteUninstaller "$INSTDIR\uninstall.exe"

  DetailPrint "Hooks de Claude Code..."
  ${If} ${Silent}
    ${If} $HooksDeclined == "1"
    ${OrIf} $KeepHooks == "1"
      ; The user said "No" before, or this is an update: never add hooks, only refresh ours.
      ExecWait '"$INSTDIR\${APPEXE}" install-hooks --only-existing' $0
    ${Else}
      ExecWait '"$INSTDIR\${APPEXE}" install-hooks' $0
    ${EndIf}
  ${Else}
    ExecWait '"$INSTDIR\${APPEXE}" install-hooks --gui' $0
    ; 3 = the user answered "No" (cmd/huddle exitHooksDeclined); 0 = registered or already there.
    ${If} $0 == 3
      WriteRegDWORD HKCU "${UNINSTKEY}" "HooksDeclined" 1
    ${ElseIf} $0 == 0
      DeleteRegValue HKCU "${UNINSTKEY}" "HooksDeclined"
    ${EndIf}
  ${EndIf}
  ${If} $0 != 0
  ${AndIf} $0 != 3
    DetailPrint "No se pudieron registrar los hooks (código $0). Probá después con: cmd /c $\"$INSTDIR\huddle.exe$\" install-hooks"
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
  ${AndIf} $NoRun != "1"
    Exec '"$INSTDIR\${APPEXE}" $AppArgs'
  ${EndIf}
SectionEnd

Function LaunchApp
  Exec '"$INSTDIR\${APPEXE}" $AppArgs'
FunctionEnd

Section "Uninstall"
  DetailPrint "Cerrando Agent Huddle..."
  ; The uninstaller comes with the installed huddle.exe, which has close-app.
  !insertmacro CloseHuddle "$INSTDIR\huddle.exe"

  ; Google's session is kept by Windows, not in the data folder deleted below, and only Google's
  ; program in that folder can close it. So this goes before removing anything, and if it fails the
  ; uninstaller stops: the user can try again later or uninstall keeping the data.
  ${If} $KeepData == ${BST_UNCHECKED}
  ${AndIf} ${FileExists} "$LOCALAPPDATA\AgentHuddle\gemini\agy.exe"
    DetailPrint "Cerrando la sesión de Google que usa Gemini..."
    gemini_remove:
    StrCpy $0 "" ; not a code: it stays if the program cannot be started
    ExecWait '"$INSTDIR\${APPEXE}" gemini-remove' $0
    ; 4 = the session is closed and only files are left (cmd/huddle exitGeminiLeftovers): they are
    ; deleted below.
    ${If} $0 != "0"
    ${AndIf} $0 != "4"
      MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "No se pudo confirmar que se cerró la sesión de Google que usa Gemini.$\r$\n$\r$\nWindows la guarda aparte: si se borran los datos ahora, podría quedar abierta en esta PC.$\r$\n$\r$\nRevisá tu conexión a Internet y elegí «Reintentar». Si cancelás, la desinstalación se detiene: Agent Huddle, tu historial y tu configuración quedan como estaban, y Gemini queda apagado.$\r$\n$\r$\nSi sigue fallando, podés desinstalar conservando tus datos y revisar los accesos de tu cuenta en myaccount.google.com." /SD IDCANCEL IDRETRY gemini_remove
      Abort "Desinstalación detenida: no se pudo cerrar la sesión de Google (código $0)."
    ${EndIf}
  ${EndIf}

  ; An interrupted update must not bring the program back at the next sign-in.
  Delete "$LOCALAPPDATA\AgentHuddle\updates\apply.json"
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\RunOnce" "!AgentHuddleUpdate"

  DetailPrint "Quitando los hooks de Agent Huddle (los de otros programas no se tocan)..."
  ${If} ${FileExists} "$INSTDIR\${APPEXE}"
    ExecWait '"$INSTDIR\${APPEXE}" uninstall-hooks' $0
  ${EndIf}

  Delete "$SMPROGRAMS\${APPNAME}.lnk"
  Delete "$DESKTOP\${APPNAME}.lnk"

  ; Something else (an antivirus, a hook that is ending) can hold a file for a moment: try for up to
  ; 10 s before leaving anything behind.
  StrCpy $1 0
  ${Do}
    Delete "$INSTDIR\huddle.exe"
    Delete "$INSTDIR\huddlew.exe"
    ; Left by an update until the next start of the app.
    Delete "$INSTDIR\huddle.exe.old"
    Delete "$INSTDIR\huddlew.exe.old"
    Delete "$INSTDIR\LICENSE.txt"
    Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
    Delete "$INSTDIR\uninstall.exe"
    RMDir "$INSTDIR"
    ${IfNot} ${FileExists} "$INSTDIR\*.*"
    ${OrIf} $1 >= 20
      ${ExitDo}
    ${EndIf}
    Sleep 500
    IntOp $1 $1 + 1
  ${Loop}

  ; History, configuration, access codes, backups, logs and the WebView2 profile: only when the
  ; user unticked "Conservar mi historial y configuración" (never with /S).
  ${If} $KeepData == ${BST_UNCHECKED}
    DetailPrint "Borrando el historial y la configuración de Agent Huddle..."
    StrCpy $1 0
    ${Do}
      RMDir /r "$LOCALAPPDATA\AgentHuddle"
      ${IfNot} ${FileExists} "$LOCALAPPDATA\AgentHuddle\*.*"
      ${OrIf} $1 >= 20
        ${ExitDo}
      ${EndIf}
      Sleep 500
      IntOp $1 $1 + 1
    ${Loop}
    ; The user asked to delete it: say so if something stays.
    ${If} ${FileExists} "$LOCALAPPDATA\AgentHuddle\*.*"
      MessageBox MB_OK|MB_ICONEXCLAMATION "No se pudieron borrar todos tus datos: otro programa está usando alguno de esos archivos.$\r$\n$\r$\nReiniciá la PC y borrá esta carpeta:$\r$\n$LOCALAPPDATA\AgentHuddle" /SD IDOK
    ${EndIf}
    ; Hooks run by a packaged app (the Claude desktop app) leave events in that app's private copy.
    FindFirst $0 $1 "$LOCALAPPDATA\Packages\*"
    ${DoWhile} $1 != ""
      ${If} $1 != "."
      ${AndIf} $1 != ".."
        RMDir /r "$LOCALAPPDATA\Packages\$1\LocalCache\Local\AgentHuddle"
      ${EndIf}
      FindNext $0 $1
    ${Loop}
    FindClose $0
  ${Else}
    DetailPrint "Se conservan el historial y la configuración en $LOCALAPPDATA\AgentHuddle."
  ${EndIf}

  DeleteRegKey HKCU "${UNINSTKEY}"
SectionEnd
