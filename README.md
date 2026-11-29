<p align="center"><img src="assets/branding/agent-huddle-512.png" alt="" width="96" height="96"></p>

<h1 align="center">Agent Huddle</h1>

<p align="center">
Consola local para supervisar en tiempo real a tus agentes de IA (hoy <b>Claude Code</b>) <b>sin gastar ni un token extra</b>.
</p>

<p align="center">
<a href="https://github.com/Faree2002/agent-huddle/actions/workflows/ci.yml"><img src="https://github.com/Faree2002/agent-huddle/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/licencia-MIT-blue.svg" alt="Licencia MIT"></a>
<img src="https://img.shields.io/badge/Go-1.26-00ADD8.svg" alt="Go 1.26">
<img src="https://img.shields.io/badge/Windows%20%C2%B7%20Linux%20%C2%B7%20macOS-lightgrey.svg" alt="Windows, Linux, macOS">
</p>

<p align="center"><a href="README.en.md">English</a> · <a href="CHANGELOG.md">Cambios</a> · <a href="docs/ARQUITECTURA.md">Arquitectura</a></p>

![Agent Huddle: arriba, en una frase, cuántas sesiones te necesitan; abajo, una tarjeta por sesión que explica qué está haciendo, con el botón «Ir a la sesión»](docs/media/consola.png)

<sub>Capturas hechas con datos de demostración enviados por el hook real.</sub>

Cuando tenés varias sesiones de Claude Code abiertas (con subagentes, worktrees y tareas en segundo plano) es fácil no ver que una está esperando permiso hace diez minutos o que otra repite el mismo test fallido. Agent Huddle lo junta todo en una sola pantalla, en la PC o en el celular.

No usa modelos de IA para supervisar: escucha los [hooks](https://code.claude.com/docs/en/hooks) que Claude Code ya ejecuta, aplica reglas locales y muestra el estado en `http://127.0.0.1:7357`. Es un solo ejecutable en Go, sin servicios en la nube y sin dependencias de C.

> **Estado: observación (v0.4).** Huddle muestra lo que hacen tus agentes, pero no aprueba permisos ni pausa ni cancela: esas funciones están desactivadas hasta pasar una auditoría propia. Hoja de ruta: [docs/ETAPAS.md](docs/ETAPAS.md).

## Qué hace

- **Una frase arriba de todo** dice si está todo en orden o cuántas sesiones te necesitan.
- **Te necesitan**: permisos y preguntas pendientes, herramientas que fallan en bucle, errores de API y sesiones que **se cerraron sin avisar**, cada una explicada en palabras («Pide permiso para ejecutar un comando») y con el botón **Ir a la sesión**, que trae al frente la terminal o VS Code donde corre (Windows).
- **Una tarjeta por sesión**, agrupadas por repositorio Git (los worktrees quedan juntos): qué está haciendo ahora («Ejecutando un comando: npm test»), sus ayudantes (subagentes y teammates) y cuánto lleva.
- **Confirmado vs. inferido**: cada dato dice de dónde sale. La relación padre → subagente, por ejemplo, se marca *inferida* hasta que Claude Code la confirma.
- **Detalle de cada sesión**: quiénes trabajan en ella, el historial de cada agente, alias y roles propios de Huddle (no tocan a Claude) y los datos técnicos. El panel **Qué pasó recién** muestra la actividad en vivo y los errores.
- **Celular en la red local** con código de acceso (`--lan`).
- **No pierde eventos**: si Huddle está cerrado, el hook los guarda y se cargan al abrirlo, marcados como *diferidos*.
- **Preparado para varios proveedores**: el núcleo trabaja con eventos canónicos y cada IA entra por un adaptador con su kit de pruebas de conformidad. Claude Code es el primero; el estado de Codex, Gemini CLI, Cursor y Copilot está en [docs/AI_PROVIDER_COMPATIBILITY.md](docs/AI_PROVIDER_COMPATIBILITY.md).

<table>
<tr>
<td width="68%"><img src="docs/media/detalle.png" alt="Detalle de una sesión: quiénes trabajan en ella, qué hace cada uno y su historial"></td>
<td><img src="docs/media/celular.png" alt="Vista de celular con lo que te necesita"></td>
</tr>
<tr>
<td align="center"><sub>Detalle de una sesión y sus ayudantes</sub></td>
<td align="center"><sub>Vista de celular</sub></td>
</tr>
</table>

## Requisitos y compatibilidad

| | |
|---|---|
| Sistema | **Windows 10/11 x64** (objetivo principal). También compila y funciona en Linux y macOS. |
| Claude Code | Versión con hooks `async` y forma exec (`args`). Probado con **2.1.325** y **2.1.332**. |
| Git | Opcional. Sin Git, los proyectos se agrupan por carpeta. |
| Para instalar | Nada más: el zip de Releases trae el programa compilado. |
| Para compilar | [Go](https://go.dev/dl/) **1.26** o superior. Sin CGO ni compilador de C. |

Estado de validación en Windows: el ejecutable se compila para Windows, pero las pruebas de integración se hicieron en Linux. La validación manual en Windows está pendiente (ver [docs/ETAPAS.md](docs/ETAPAS.md)).

Dependencias (todas en Go puro): [`modernc.org/sqlite`](https://gitlab.com/cznic/sqlite) (base de datos), [`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys) (procesos y diálogos en Windows), [`go-webview2`](https://github.com/jchv/go-webview2) (ventana propia en Windows) y [`fyne.io/systray`](https://github.com/fyne-io/systray) (ícono en la bandeja). La interfaz es HTML/CSS/JS sin dependencias externas ni CDN.

## Instalación

### Windows (recomendado): `AgentHuddle-Setup-<versión>.exe`

Descargá **`AgentHuddle-Setup-<versión>.exe`** desde [Releases](https://github.com/Faree2002/agent-huddle/releases) y ejecutalo. Es un asistente clásico (Siguiente → Instalar → Finalizar) que **no pide permisos de administrador**:

1. Instala en `%LOCALAPPDATA%\Programs\AgentHuddle\` (solo tu usuario, fuera de OneDrive). Si Huddle está abierto, lo cierra para actualizarlo.
2. Te deja elegir el acceso directo del Escritorio y el acceso desde el celular.
3. Muestra en un cuadro de diálogo los cambios en `%USERPROFILE%\.claude\settings.json` y los hooks de otros programas que se conservan; recién con tu «Sí» los aplica, con copia de seguridad.
4. Crea **Agent Huddle** en el menú Inicio (y en el Escritorio) y lo registra en *Configuración → Aplicaciones*, con desinstalador.

Como el instalador no está firmado, Windows SmartScreen puede avisar: «Más información → Ejecutar de todas formas». Instalación desatendida: `AgentHuddle-Setup-<versión>.exe /S [/LAN] [/NODESKTOP]` (registra los hooks sin preguntar).

**La app:** el acceso directo abre Agent Huddle en **su propia ventana** (WebView2, incluido en Windows 10/11), sin navegador ni consola. Al cerrar la ventana sigue funcionando en la **bandeja del sistema** (junto al reloj) para no perder alertas; desde su menú podés volver a abrirla, ver la dirección y el código para el celular, o **Salir**. Si abrís el acceso directo con Huddle ya abierto, trae la ventana al frente. En la PC no hay modo navegador: la interfaz es la app (el navegador solo lo usa el celular, con `--lan`).

**Actualizaciones automáticas:** la app busca versiones nuevas en Releases al abrirse y cada 6 horas. Si hay una, descarga el Setup.exe, verifica su SHA-256 con `SHA256SUMS.txt` y lo instala en silencio encima de la versión actual: conserva hooks, historial y opciones, y vuelve a abrir la app en unos segundos. No hace falta desinstalar nunca. Desde una versión final solo pasa a versiones finales; desde una prerelease (`-rc`) también toma prereleases nuevas. También podés forzarlo desde la bandeja («Buscar actualizaciones») o con `huddle.exe update`. Para apagarlo: `"auto_update": false` en `%LOCALAPPDATA%\AgentHuddle\config.json`. Requiere que el repositorio sea público.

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

**Sin ventanas que parpadeen:** `huddlew.exe` es el mismo programa compilado sin consola. Los hooks usan ese archivo, así que Windows no abre ninguna ventana con cada evento; el acceso directo también lo usa (`huddlew.exe app`). `huddle.exe` (con consola) es para los comandos (`status`, `serve`, …).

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

Usá Claude Code como siempre: las sesiones aparecen solas. Diagnóstico: `huddle.exe status`.

### Verlo desde el celular (opcional, misma red Wi-Fi)

```powershell
huddle.exe serve --lan
```

La consola muestra la dirección (`http://<IP-de-la-PC>:7357`) y un **código de acceso** de 8 caracteres. Abrí esa dirección en el celular e ingresá el código; cada dispositivo lo pide una vez cada 30 días. Si Windows pregunta por el firewall, permití el acceso solo en redes **privadas**.

Garantías del modo `--lan`:

- solo acepta direcciones de red privada;
- los hooks se siguen aceptando únicamente desde la propia PC;
- 5 códigos incorrectos bloquean ese dispositivo 5 minutos, y 30 fallos en total pausan todos los ingresos.

La conexión es **HTTP sin cifrar**: usalo solo en un Wi-Fi de confianza. Para cambiar el código, borrá `lan-code` en la carpeta de datos y reiniciá Huddle.

## Configuración

Opcional, en `config.json` dentro de la carpeta de datos (ver [`config.example.json`](config.example.json)):

| Clave | Valor por defecto | Descripción |
|---|---|---|
| `port` | `7357` | Puerto local. |
| `listen` | `"127.0.0.1"` | Solo se admite `127.0.0.1`. Para la red local se usa `serve --lan`. |
| `retention_days` | `30` | Días que se guardan los eventos y las sesiones cerradas. |
| `ui` | todos visibles | Paneles de la interfaz: `order` (orden de `attention`, `agents`, `alerts`) y `hidden` (cuáles ocultar, incluidos `projects` y `activity`). Se edita desde el botón **Ajustes** de la web. |

Variables de entorno: `AGENT_HUDDLE_HOME` (otra carpeta de datos), `AGENT_HUDDLE_PORT` (otro puerto) y `CLAUDE_CONFIG_DIR` (la de Claude Code).

## Datos y privacidad

Carpeta de datos: `%LOCALAPPDATA%\AgentHuddle` en Windows, o `~/.local/share/agent-huddle` en Linux y macOS.

| Archivo | Contenido |
|---|---|
| `huddle.db` | Base SQLite: **solo metadatos** (herramienta, archivo, comando recortado y redactado, resultado, duración). |
| `token` | Clave aleatoria que usan los hooks para enviar eventos. |
| `lan-code`, `lan-secret` | Código de acceso y clave de sesión del modo `--lan`. |
| `spool/` | Eventos pendientes mientras Huddle estaba cerrado. |

Huddle **nunca** guarda el contenido de archivos ni las salidas de las herramientas: el hook los descarta antes de enviar el evento. Además intenta redactar claves, tokens y contraseñas. La redacción es por patrones y puede no detectarlo todo. Los datos se borran pasados `retention_days`. Nada sale de tu PC.

## Cómo funciona

```
Claude Code ──hook async (exec, sin shell)──► huddle hook ──► 127.0.0.1:7357 ──► SQLite + reglas ──► UI (SSE)
                                                  └── si Huddle está cerrado ──► spool ──┘
```

- **Cero tokens adicionales**: no usa hooks `prompt` ni `agent`, ni llama a ningún modelo.
- **No altera a Claude**: los hooks son asíncronos, no producen salida y siempre terminan con `exit 0`.
- **Confirmado vs. inferido**: por ejemplo, la relación padre→subagente se muestra *inferida* hasta que Claude Code la confirma.

Arquitectura: [docs/ARQUITECTURA.md](docs/ARQUITECTURA.md) · Decisiones: [docs/ADR.md](docs/ADR.md) · Seguridad: [SECURITY.md](SECURITY.md) · Contribuir: [CONTRIBUTING.md](CONTRIBUTING.md)

## Calidad y seguridad

- Tests con el detector de carreras (`go test -race ./...`), `go vet` y staticcheck en cada push (GitHub Actions, con las acciones fijadas por hash). Incluye un kit de conformidad que cualquier adaptador nuevo tiene que pasar.
- La ingesta solo acepta conexiones desde la propia PC, con token, chequeo de `Host` y una CSP estricta en la web.
- Auditoría de seguridad y de preparación para código abierto: [SECURITY.md](SECURITY.md) y [docs/historial/](docs/historial/).

## Licencia

[MIT](LICENSE) © 2026 Fabricio Pereira. Las dependencias tienen licencias BSD y MIT; el zip de Windows incluye sus avisos en `THIRD_PARTY_NOTICES.txt`.

## Ícono

El ícono (agentes de distintos colores reunidos en ronda, como los distintos proveedores de IA) está en [`assets/branding/`](assets/branding/) en SVG, PNG e ICO. En Windows va embebido en `huddle.exe` y `huddlew.exe` junto con los datos de versión; para regenerarlo después de cambiarlo: `scripts/gen-winres.sh`.
