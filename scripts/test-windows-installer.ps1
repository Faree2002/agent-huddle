# Updates a real Agent Huddle 1.0.0 to the given Setup.exe and uninstalls it, also deleting the data
# with the wizard. It changes the profile of the user who runs it, so it only runs on a disposable CI
# machine. Google's program is a stand-in: signing out of a real account is not covered.
# Usage: scripts/test-windows-installer.ps1 <old Setup.exe> <new Setup.exe> <new version>
param([string]$OldSetup, [string]$NewSetup, [string]$Version)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
if ($env:CI -ne 'true' -or $env:GITHUB_ACTIONS -ne 'true') { throw 'solo para la CI' }
Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;
public static class Win {
    delegate bool Each(IntPtr w, IntPtr l);
    [DllImport("user32.dll")] static extern bool EnumWindows(Each e, IntPtr l);
    [DllImport("user32.dll")] static extern bool EnumChildWindows(IntPtr w, Each e, IntPtr l);
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr w, out uint pid);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int InternalGetWindowText(IntPtr w, StringBuilder s, int n);
    [DllImport("user32.dll")] public static extern bool IsWindow(IntPtr w);
    [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr w);
    [DllImport("user32.dll")] static extern bool IsWindowEnabled(IntPtr w);
    [DllImport("user32.dll")] static extern IntPtr GetDlgItem(IntPtr w, int id);
    [DllImport("user32.dll")] static extern bool PostMessage(IntPtr w, uint m, IntPtr a, IntPtr b);
    [DllImport("user32.dll")] static extern IntPtr SendMessage(IntPtr w, uint m, IntPtr a, IntPtr b);
    static bool Usable(IntPtr w) { return w != IntPtr.Zero && IsWindowVisible(w) && IsWindowEnabled(w); }
    // A window with a message box in front is disabled, so it is left out.
    static List<IntPtr> Dialogs(int[] pids) {
        var found = new List<IntPtr>();
        EnumWindows((w, l) => {
            uint pid; GetWindowThreadProcessId(w, out pid);
            if (Array.IndexOf(pids, (int)pid) >= 0 && Usable(w)) found.Add(w);
            return true;
        }, IntPtr.Zero);
        return found;
    }
    // The dialog with these buttons ready to be pressed.
    public static IntPtr Dialog(int[] pids, int[] ids) {
        return Dialogs(pids).Find(w => Array.TrueForAll(ids, id => Usable(GetDlgItem(w, id))));
    }
    public static IntPtr Control(int[] pids, string text) {
        var found = IntPtr.Zero;
        foreach (var d in Dialogs(pids)) EnumChildWindows(d, (w, l) => {
            var s = new StringBuilder(256); InternalGetWindowText(w, s, 256);
            if (s.ToString() == text && Usable(w)) found = w;
            return true;
        }, IntPtr.Zero);
        return found;
    }
    public static void Press(IntPtr dialog, int id) { PostMessage(dialog, 0x111, (IntPtr)id, GetDlgItem(dialog, id)); } // WM_COMMAND
    public static void Click(IntPtr box) { SendMessage(box, 0xF5, IntPtr.Zero, IntPtr.Zero); } // BM_CLICK
    public static bool Checked(IntPtr box) { return SendMessage(box, 0xF0, IntPtr.Zero, IntPtr.Zero) == (IntPtr)1; } // BM_GETCHECK
}
'@

$Prog = "$env:LOCALAPPDATA\Programs\AgentHuddle"
$Data = "$env:LOCALAPPDATA\AgentHuddle"
$Key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\AgentHuddle'
$Claude = "$env:USERPROFILE\.claude\settings.json"
$Shortcut = "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Agent Huddle.lnk"
$Stub = "$env:RUNNER_TEMP\agy"

function Assert($ok, [string]$what) {
    if (-not $ok) { throw "FALLA: $what" }
    Write-Host "  ok: $what"
}
function Wait-For([scriptblock]$test, [string]$what, [int]$seconds = 60) {
    $end = (Get-Date).AddSeconds($seconds)
    while ((Get-Date) -lt $end) {
        $r = & $test
        if ($r) { return $r }
        Start-Sleep -Milliseconds 300
    }
    throw "FALLA: no pasó a tiempo: $what"
}
function Get-AppVersion {
    try { (Invoke-RestMethod http://127.0.0.1:7357/api/health -TimeoutSec 2).version } catch { $null }
}
function Invoke-Setup([string]$exe, [string[]]$arguments) {
    $p = Start-Process $exe -ArgumentList $arguments -Wait -PassThru
    Assert ($p.ExitCode -eq 0) "$(Split-Path $exe -Leaf) $arguments termina bien (código $($p.ExitCode))"
}
function Get-Reg([string]$name) { (Get-ItemProperty $Key).$name }
function Test-Hooks { (Get-Content $Claude -Raw) -match 'huddlew\.exe' }
function Get-Status { (& "$Prog\huddle.exe" status) -join "`n" }

# The uninstaller's windows. NSIS runs it from a copy in the temporary folder, called Un*.exe.
function Get-Wizard {
    @(Get-Process | Where-Object { $_.ProcessName -match '^(Un|Au_|uninstall)' -and $_.Path -and ($_.Path -like "$Prog\*" -or $_.Path -match '\\~nsu') })
}
# Dialog buttons: 1 = Next/Uninstall/Close, 2 = Cancel, 4 = Retry (only in the message box).
function Push-Button([int]$id, [string]$what, [int[]]$with = @()) {
    $dialog = Wait-For {
        $w = [Win]::Dialog([int[]]@(Get-Wizard | ForEach-Object Id), [int[]](@($id) + $with))
        if ($w -ne [IntPtr]::Zero) { $w }
    } $what 90
    [Win]::Press($dialog, $id)
    $dialog
}
function Start-DeletingUninstall {
    Start-Process "$Prog\uninstall.exe"
    Push-Button 1 'la primera página del desinstalador' | Out-Null
    $box = Wait-For {
        $w = [Win]::Control([int[]]@(Get-Wizard | ForEach-Object Id), 'Conservar mi historial y configuración')
        if ($w -ne [IntPtr]::Zero) { $w }
    } 'la casilla de conservar los datos'
    Assert ([Win]::Checked($box)) 'la casilla de conservar los datos viene marcada'
    [Win]::Click($box)
    Assert (-not [Win]::Checked($box)) 'la casilla se puede desmarcar'
    Push-Button 1 'el botón Desinstalar' | Out-Null
}
# The stand-in has the size of Google's program, which is what Agent Huddle checks before running it.
function Install-Stub {
    New-Item -ItemType Directory -Force $Stub, "$Data\gemini" | Out-Null
    $src = Get-Content "$PSScriptRoot\..\internal\gemini\gemini.go" -Raw
    if ($src -notmatch '(?m)^\s*size\s*=\s*(\d+)') { throw 'no se encontró el tamaño de agy.exe' }
    $size = [long]$Matches[1]
    Set-Content "$Stub\main.go" @"
package main

import "os"

func main() {
	_, err := os.Stat(``$Stub\fail``)
	fails := err == nil
	if len(os.Args) == 2 && os.Args[1] == "logout" {
		if fails {
			os.Exit(1)
		}
		_ = os.WriteFile(``$Stub\signed-out``, nil, 0o600)
	}
}
"@
    & go build -o "$Data\gemini\agy.exe" "$Stub\main.go"
    if ($LASTEXITCODE) { throw 'no se pudo compilar el programa de prueba' }
    $f = [IO.File]::OpenWrite("$Data\gemini\agy.exe")
    try { $f.SetLength($size) } finally { $f.Dispose() }
}

Write-Host '1. Instalar la 1.0.0 y usarla'
New-Item -ItemType Directory -Force (Split-Path $Claude) | Out-Null
Set-Content $Claude '{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"otro-programa"}]}]}}'
Invoke-Setup $OldSetup '/S', '/LAN'
Assert ((Get-Reg DisplayVersion) -eq '1.0.0') 'queda registrada la 1.0.0'
Assert (Test-Hooks) 'hooks registrados'
Start-Process $Shortcut
Wait-For { (Get-AppVersion) -eq '1.0.0' } 'abrir la 1.0.0' | Out-Null
'{"session_id":"win-1","hook_event_name":"UserPromptSubmit","cwd":"C:\\","prompt":"hola"}' | & "$Prog\huddle.exe" hook --provider claude-code
Wait-For { (Get-Status) -match '1 sesiones' } 'guardar un evento' | Out-Null

Write-Host "2. Actualizar a la $Version como lo hace la app"
New-Item -ItemType Directory -Force "$Data\updates" | Out-Null
Copy-Item "$Prog\huddlew.exe" "$Data\updates\huddle-update.exe"
$token = Get-Content "$Data\token" -Raw
Start-Process "$Data\updates\huddle-update.exe" -ArgumentList 'update-apply', '--setup', "`"$NewSetup`"", '--install-dir', "`"$Prog`"", '--reopen'
Wait-For { (Get-AppVersion) -eq $Version } "abrir la $Version" 180 | Out-Null
Assert ((Get-Reg DisplayVersion) -eq $Version) 'queda registrada la versión nueva'
Assert ((Get-Reg LanAccess) -eq '1') 'sigue activado el acceso desde el celular'
Assert ((Get-Status) -match '1 sesiones') 'se conserva el historial'
Assert ((Get-Content "$Data\token" -Raw) -eq $token) 'se conserva la clave de acceso'
Assert ((Get-Content $Claude -Raw) -match 'otro-programa') 'se conservan los hooks de otros programas'
Assert (Test-Hooks) 'siguen los hooks de Agent Huddle'
Wait-For { -not (Test-Path "$Prog\*.old") } 'limpiar la versión anterior' | Out-Null

Write-Host '3. Desinstalar sin preguntas conserva los datos'
Start-Process "$Prog\uninstall.exe" -ArgumentList '/S'
Wait-For { -not (Test-Path $Key) -and -not (Get-Wizard) } 'desinstalar' | Out-Null
Assert (-not (Test-Path "$Prog\huddle.exe")) 'se quitó el programa'
Assert (Test-Path "$Data\huddle.db") 'se conserva el historial'
Assert (-not (Test-Hooks)) 'se quitaron los hooks'

Write-Host '4. Borrar los datos se detiene si no se cierra la sesión de Google'
Invoke-Setup $NewSetup '/S'
Assert (Test-Hooks) 'hooks registrados otra vez'
Install-Stub
New-Item "$Stub\fail" -Force | Out-Null
Start-DeletingUninstall
$box = Push-Button 4 'el aviso con Reintentar'
Wait-For { -not [Win]::IsWindow($box) } 'cerrar el primer aviso' | Out-Null
$box = Push-Button 2 'el aviso después de reintentar' 4
Wait-For { -not [Win]::IsWindow($box) } 'cerrar el segundo aviso' | Out-Null
Push-Button 2 'cerrar el desinstalador detenido' | Out-Null
Wait-For { -not (Get-Wizard) } 'cerrar el desinstalador' | Out-Null
foreach ($p in "$Prog\huddle.exe", "$Prog\huddlew.exe", "$Prog\uninstall.exe", "$Data\huddle.db", "$Data\token", "$Data\gemini\agy.exe", $Shortcut, $Key) {
    Assert (Test-Path $p) "sigue $p"
}
Assert (Test-Hooks) 'siguen los hooks'

Write-Host '5. Borrar los datos con la sesión cerrada y dos archivos en uso por un momento'
Remove-Item "$Stub\fail"
$held = "$Prog\LICENSE.txt", "$Data\huddle.db" | ForEach-Object { [IO.File]::Open($_, 'Open', 'Read', 'Read') }
Start-DeletingUninstall
Start-Sleep 5
$held | ForEach-Object Dispose
Wait-For { -not (Test-Path $Key) } 'desinstalar' | Out-Null
Push-Button 1 'cerrar el desinstalador' | Out-Null
Wait-For { -not (Get-Wizard) } 'cerrar el desinstalador' | Out-Null
Assert (Test-Path "$Stub\signed-out") 'se pidió cerrar la sesión de Google'
foreach ($p in $Prog, $Data, $Shortcut, "$env:USERPROFILE\Desktop\Agent Huddle.lnk") {
    if (Test-Path $p) { Get-ChildItem $p -Recurse -Force | ForEach-Object { Write-Host "  quedó $($_.FullName)" } }
    Assert (-not (Test-Path $p)) "no queda $p"
}
Assert (-not (Test-Hooks)) 'se quitaron los hooks de Agent Huddle'
Assert ((Get-Content $Claude -Raw) -match 'otro-programa') 'se conservan los hooks de otros programas'
Write-Host 'Windows: actualizar y desinstalar: OK'
