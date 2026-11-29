# Guía completa

Detalle de instalación, configuración y datos. Lo esencial está en el [README](../README.md).

## Requisitos y compatibilidad

| | |
|---|---|
| Sistema | **Windows 10/11 x64** (objetivo principal). También compila y funciona en Linux y macOS. |
| Claude Code | Versión con hooks `async` y forma exec (`args`). Probado con **2.1.325** y **2.1.332**. |
| Git | Opcional. Sin Git, los proyectos se agrupan por carpeta. |
| Para instalar | Nada más: el zip de Releases trae el programa compilado. |
| Para compilar | [Go](https://go.dev/dl/) **1.26** o superior. Sin CGO ni compilador de C. |

Probado en Windows 11: instalador, actualización sobre una versión anterior, app, bandeja e «Ir a la sesión».

Dependencias (todas en Go puro): [`modernc.org/sqlite`](https://gitlab.com/cznic/sqlite) (base de datos), [`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys) (procesos y diálogos en Windows), [`go-webview2`](https://github.com/jchv/go-webview2) (ventana propia en Windows) y [`fyne.io/systray`](https://github.com/fyne-io/systray) (ícono en la bandeja). La interfaz es HTML/CSS/JS sin dependencias externas ni CDN.

## Instalación

### Windows (recomendado): `AgentHuddle-Setup-<versión>.exe`

Descargá **`AgentHuddle-Setup-<versión>.exe`** desde [Releases](https://github.com/Faree2002/agent-huddle/releases) y ejecutalo. Es un asistente clásico (Siguiente → Instalar → Finalizar) que **no pide permisos de administrador**:

1. Instala en `%LOCALAPPDATA%\Programs\AgentHuddle\` (solo tu usuario, fuera de OneDrive). Si Huddle está abierto, lo cierra para actualizarlo.
2. Te deja elegir el acceso directo del Escritorio y el acceso desde el celular.
3. Muestra en un cuadro de diálogo los cambios en `%USERPROFILE%\.claude\settings.json` y los hooks de otros programas que se conservan; recién con tu «Sí» los aplica, con copia de seguridad.
4. Crea **Agent Huddle** en el menú Inicio (y en el Escritorio) y lo registra en *Configuración → Aplicaciones*, con desinstalador.

Como el instalador no está firmado, Windows SmartScreen puede avisar: «Más información → Ejecutar de todas formas». Instalación desatendida: `AgentHuddle-Setup-<versión>.exe /S [/LAN] [/NODESKTOP]` (registra los hooks sin preguntar).

**La app:** el acceso directo abre Agent Huddle en **su propia ventana** (WebView2, incluido en Windows 10/11), sin navegador ni consola. Al cerrar la ventana sigue funcionando en la **bandeja del sistema** (junto al reloj) para no perder alertas; desde su menú podés volver a abrirla, ver la dirección y el código para el celular, buscar actualizaciones o **Salir**. Si abrís el acceso directo con Huddle ya abierto, trae la ventana al frente. En la PC no hay modo navegador: la interfaz es la app (el navegador solo lo usa el celular, con `--lan`).

**Actualizaciones automáticas:** la app busca versiones nuevas en Releases al abrirse y cada 6 horas. Si hay una, descarga el Setup.exe, verifica su SHA-256 con `SHA256SUMS.txt` y lo instala en silencio encima de la versión actual: conserva hooks, historial y opciones, y vuelve a abrir la app en unos segundos. No hace falta desinstalar nunca. Desde una versión final solo pasa a versiones finales; desde una prerelease (`-rc`) también toma prereleases nuevas. También podés forzarlo desde la bandeja («Buscar actualizaciones») o con `huddle.exe update`. Para apagarlo: `"auto_update": false` en `config.json`. Requiere que el repositorio sea público.

**Desinstalar:** *Configuración → Aplicaciones → Agent Huddle → Desinstalar*. Quita los hooks de Huddle (los de otros programas no se tocan), los accesos directos, el programa **y el historial** (`%LOCALAPPDATA%\AgentHuddle`).

### Windows: zip con instalador de consola

1. Descargá `AgentHuddle-<versión>-windows-amd64.zip` desde [Releases](https://github.com/Faree2002/agent-huddle/releases) y descomprimilo.
2. Hacé doble clic en **`huddle.exe`** (o corré `huddle.exe setup` en PowerShell).

El instalador de consola hace tres cosas y **pregunta antes de tocar tu configuración**:

1. Copia `huddle.exe` y `huddlew.exe` a `%LOCALAPPDATA%\Programs\AgentHuddle\` (carpeta solo de tu usuario, fuera de OneDrive).
2. Muestra los cambios en `%USERPROFILE%\.claude\settings.json` (equivale a `install-hooks --dry-run`), lista los hooks de otros programas que se conservan sin cambios, y recién con tu «sí» los aplica, con copia de seguridad.
3. Crea el acceso directo **Agent Huddle** en el Escritorio (el real, aunque esté en OneDrive) y en el menú Inicio. Te pregunta si querés habilitar el acceso desde el celular (`--lan`).

Para actualizar, repetí lo mismo con el zip nuevo (cerrá antes la ventana de Huddle). Opciones: `--yes` (no preguntar), `--lan`, `--no-shortcut`, `--dir RUTA`.

Cuando el repositorio sea público también va a funcionar en una línea de PowerShell, que baja la última versión, verifica su SHA-256 y ejecuta el instalador:

```powershell
irm https://raw.githubusercontent.com/Faree2002/agent-huddle/main/install.ps1 | iex
```

Con un zip ya descargado: `.\install.ps1 -Zip .\AgentHuddle-<versión>-windows-amd64.zip`.

**Sin ventanas que parpadeen:** `huddlew.exe` es el mismo programa compilado sin consola. Los hooks usan ese archivo, así que Windows no abre ninguna ventana con cada evento; el acceso directo también lo usa (`huddlew.exe app`). `huddle.exe` (con consola) es para los comandos (`status`, `serve`, `update`…).

**Desinstalar (instalación con el zip):** `huddle.exe uninstall` quita solo los hooks de Huddle y los accesos directos. Tus datos y el programa quedan; el comando te dice qué carpetas borrar si querés eliminarlos.

### Compilar desde el código

Requiere [Go](https://go.dev/dl/) 1.26+.

```powershell
git clone https://github.com/Faree2002/agent-huddle.git
cd agent-huddle
.\scripts\build-windows.ps1 0.5.0   # tests + huddle.exe + huddlew.exe
.\huddle.exe setup
```

En Linux o macOS: `go build -trimpath -ldflags "-s -w" -o huddle ./cmd/huddle` y después `./huddle setup` (instala en `~/.local/share/agent-huddle/bin`, sin accesos directos). El paquete de Windows (zip y `AgentHuddle-Setup-<versión>.exe`, este último con [NSIS](https://nsis.sourceforge.io/): `apt install nsis`) se arma desde cualquier sistema con `scripts/build-release.sh <versión>`; al subir un tag `vX.Y.Z`, GitHub Actions lo publica en Releases.

### Instalación manual de los hooks

`setup` usa estos mismos comandos, que siguen disponibles:

```powershell
huddle.exe install-hooks --dry-run   # muestra el resultado sin escribir nada
huddle.exe install-hooks
```

Modifican `~/.claude/settings.json` (o `$CLAUDE_CONFIG_DIR/settings.json`):

- crean un backup `settings.json.bak-huddle-<fecha>` (nunca pisan uno anterior);
- agregan una entrada por evento marcada con `--agent-huddle`;
- respetan todo lo demás (otros hooks, permisos, orden de las claves);
- si los corrés de nuevo no duplican nada. Si `huddlew.exe` está al lado de `huddle.exe`, los hooks apuntan a `huddlew.exe`.

Si movés el programa, repetí `setup` o `install-hooks`: los hooks guardan la ruta exacta. Para quitarlos: `huddle.exe uninstall-hooks`.

### Iniciar

Windows: abrí el acceso directo **Agent Huddle** (ventana propia + ícono en la bandeja), o `huddlew.exe app`. Linux y macOS: `huddle serve --open` (en el navegador).

Usá Claude Code como siempre: las sesiones aparecen solas. Diagnóstico: `huddle.exe status`. Si los hooks de Claude Code faltan, están incompletos o desactivados (`disableAllHooks`), la interfaz lo avisa arriba con el comando para arreglarlo.

**Idioma:** la interfaz, la página de acceso del celular y el menú de la bandeja están en español e inglés. Se usa inglés cuando el idioma del navegador (o de Windows, para la bandeja) empieza con `en`; en cualquier otro caso, español. Para forzar uno en la interfaz, guardá `huddle.lang` = `es` o `en` en el `localStorage` del navegador.

### Verlo desde el celular (opcional, misma red Wi-Fi)

En Windows, elegí «Permitir verlo desde el celular» en el instalador: la dirección y el código aparecen en el menú del ícono de la bandeja («Acceso desde el celular…»). Desde una consola, o en Linux y macOS:

```powershell
huddle.exe serve --lan
```

La consola muestra la dirección (`http://<IP-de-la-PC>:7357`) y un **código de acceso** de 8 caracteres. Abrí esa dirección en el celular e ingresá el código; cada dispositivo lo pide una vez cada 30 días y recibe su propia sesión. Si Windows pregunta por el firewall, permití el acceso solo en redes **privadas**.

Garantías del modo `--lan`:

- solo acepta direcciones de red privada;
- los hooks se siguen aceptando únicamente desde la propia PC;
- 5 códigos incorrectos bloquean esa IP 5 minutos; las demás IP no se ven afectadas (así nadie en la red puede dejar afuera al celular real);
- en la app de la PC, el botón **Celular** muestra el código, los dispositivos vinculados y permite **desconectar** uno (los demás siguen conectados) o **cambiar el código** (los ya vinculados siguen conectados; los nuevos necesitan el código nuevo). Esto solo funciona desde la PC, nunca desde el celular.

La conexión es **HTTP sin cifrar**: usalo solo en un Wi-Fi de confianza. Para cambiar el código usá el botón **Celular** de la app.

## Configuración

Opcional, en `config.json` dentro de la carpeta de datos (ver [`config.example.json`](../config.example.json)):

| Clave | Valor por defecto | Descripción |
|---|---|---|
| `port` | `7357` | Puerto local. |
| `listen` | `"127.0.0.1"` | Solo se admite `127.0.0.1`. Para la red local se usa `serve --lan`. |
| `retention_days` | `30` | Días que se guardan los eventos y las sesiones cerradas. |
| `auto_update` | `true` | Windows: la app instala sola las versiones nuevas. `false` lo apaga (seguís pudiendo usar `huddle.exe update`). |
| `ui` | — | Preferencias de la interfaz. `ui.hidden_providers` es la lista de proveedores ocultos (ver «Proveedores» abajo); `order` y `hidden` son de la interfaz anterior y la actual no los usa. |

Variables de entorno: `AGENT_HUDDLE_HOME` (otra carpeta de datos), `AGENT_HUDDLE_PORT` (otro puerto) y `CLAUDE_CONFIG_DIR` (la de Claude Code).

### Proveedores

El botón **Proveedores** de la cabecera (o **Proveedores…** en el menú de la bandeja) muestra los proveedores de agentes que esta versión sabe leer. Solo aparecen los que tienen un adaptador incluido; hoy es Claude Code. Para cada uno se ve el estado del adaptador, las versiones probadas, si los hooks están instalados, el último evento recibido y qué puede ver Agent Huddle, con la nota de cada limitación y dónde se verificó. Las funciones de control (aprobar, denegar, pausar, interrumpir, enviar mensajes) figuran como desactivadas. Si desmarcás **Mostrar en el panel**, las sesiones de ese proveedor dejan de aparecer en el panel, en «Te necesitan» y en la actividad, pero sus eventos se siguen recibiendo y guardando; al volver a marcarlo reaparecen. **Ver cómo instalar los hooks** solo muestra el comando `huddle install-hooks`: la interfaz nunca modifica `settings.json`. Un proveedor nuevo se agrega con un adaptador en el código (ver [`ARQUITECTURA.md`](ARQUITECTURA.md)).

## Datos y privacidad

Carpeta de datos: `%LOCALAPPDATA%\AgentHuddle` en Windows, o `~/.local/share/agent-huddle` en Linux y macOS.

| Archivo | Contenido |
|---|---|
| `huddle.db` | Base SQLite: **solo metadatos** (herramienta, archivo, comando recortado y redactado, resultado, duración). |
| `token` | Clave aleatoria que usan los hooks para enviar eventos. |
| `lan-code`, `lan-devices.json` | Código de acceso y dispositivos vinculados del modo `--lan`: por dispositivo, el hash SHA-256 de su sesión (nunca la cookie), la IP con la que ingresó, la fecha y una etiqueta corta del navegador (por ejemplo «Android · Chrome»). `lan-secret`, de versiones anteriores, ya no se usa. |
| `spool/` | Eventos pendientes mientras Huddle estaba cerrado (como máximo 50.000). Los que no se pueden cargar tras 3 intentos pasan a `spool/bad/`. |
| `logs/` | Registro de la app (`huddle.log`, hasta 5 archivos de 1 MB). Solo mensajes del sistema: nunca prompts, comandos ni contenido. Es lo primero que conviene mirar si algo falla. |
| `backups/` | Copia de `huddle.db` hecha antes de cada actualización del esquema de la base (se guardan las 3 últimas). |
| `huddle.corrupt-<fecha>.db` | Solo si la base estaba dañada: Huddle la aparta (no la borra), empieza una nueva y te avisa. |
| `updates/` | Instalador descargado por la actualización automática (se borra después de usarlo). |
| `webview2/` | Perfil de la ventana de la app (WebView2). |

Huddle **nunca** guarda el contenido de archivos ni las salidas de las herramientas: el hook los descarta antes de enviar el evento. Además intenta redactar claves, tokens y contraseñas. La redacción es por patrones y puede no detectarlo todo. Los datos se borran pasados `retention_days`. Nada sale de tu PC.

## Cómo funciona

```
Claude Code ──hook async (exec, sin shell)──► huddle hook ──► 127.0.0.1:7357 ──► SQLite + reglas ──► UI (SSE)
                                                  └── si Huddle está cerrado ──► spool ──┘
```

- **Cero tokens adicionales**: no usa hooks `prompt` ni `agent`, ni llama a ningún modelo.
- **No altera a Claude**: los hooks son asíncronos, no producen salida y siempre terminan con `exit 0`.
- **Confirmado vs. inferido**: por ejemplo, la relación padre→subagente se muestra *inferida* hasta que Claude Code la confirma.

Arquitectura: [docs/ARQUITECTURA.md](ARQUITECTURA.md) · Decisiones: [docs/ADR.md](ADR.md) · Seguridad: [SECURITY.md](../SECURITY.md) · Contribuir: [CONTRIBUTING.md](../CONTRIBUTING.md)

## Ícono

El ícono (agentes de distintos colores reunidos en ronda) está en [`assets/branding/`](../assets/branding/) en SVG, PNG e ICO. En Windows va embebido en `huddle.exe` y `huddlew.exe` junto con los datos de versión y el manifiesto de la app (`cmd/huddle/winres/huddle.manifest`: escalado DPI `PerMonitorV2` y controles comunes v6); para regenerarlo: `scripts/gen-winres.sh` (necesita `windres` de MinGW, por ejemplo `apt install binutils-mingw-w64-x86-64`). Después de cambiar el `.rc`, el manifiesto o el ícono hay que regenerar y subir `cmd/huddle/rsrc_windows_amd64.syso`; si no, el ejecutable sigue con los recursos anteriores.
