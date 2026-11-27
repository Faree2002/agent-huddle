# Agent Huddle

Centro de operaciones local para supervisar agentes de **Claude Code** en tiempo real, **sin consumir tokens adicionales**.

Huddle no usa modelos para supervisar: escucha los [hooks](https://code.claude.com/docs/en/hooks) que Claude Code ya ejecuta, aplica reglas locales y muestra el estado en una web en `http://127.0.0.1:7357`.

> **Estado: etapa 1, observación.** Huddle muestra lo que hacen tus agentes, pero todavía **no** aprueba permisos, no pausa ni cancela. Hoja de ruta: [docs/ETAPAS.md](docs/ETAPAS.md).

## Qué hace hoy

- Lista en vivo de sesiones y agentes (principal, subagentes y teammates), agrupados por repositorio Git (worktrees juntos) o por carpeta.
- Estados por reglas: trabajando, ejecutando herramienta, esperando permiso, esperando respuesta, finalizado, error de API, cerrada y **proceso perdido** (Claude terminó sin avisar).
- Panel **Necesita tu atención** arriba de todo: permisos y preguntas pendientes, procesos perdidos, errores de API y herramientas que fallan en bucle (solo lectura: se responden en la terminal o con Remote Control). Cuando no hay nada, muestra «Todo en orden»; si hay algo, el ícono de la pestaña se pone naranja.
- Paneles plegables y **Ajustes** para elegir qué paneles ver y en qué orden (se guarda en `config.json`).
- Historial de errores, actividad en vivo y detalle de cada agente, con alias y roles propios de Huddle.
- Vista para celular en la red local, con código de acceso (`serve --lan`).
- Si Huddle está cerrado, los eventos no se pierden: se guardan y se cargan al abrirlo (marcados como **diferidos**).

## Requisitos y compatibilidad

| | |
|---|---|
| Sistema | **Windows 10/11 x64** (objetivo principal). También compila y funciona en Linux y macOS. |
| Claude Code | Versión con hooks `async` y forma exec (`args`). Probado con **2.1.325**. |
| Git | Opcional. Sin Git, los proyectos se agrupan por carpeta. |
| Para instalar | Nada más: el zip de Releases trae el programa compilado. |
| Para compilar | [Go](https://go.dev/dl/) **1.26** o superior. Sin CGO ni compilador de C. |

Estado de validación en Windows: el ejecutable se compila para Windows, pero las pruebas de integración se hicieron en Linux. La validación manual en Windows está pendiente (ver [docs/ETAPAS.md](docs/ETAPAS.md)).

Dependencias (todas en Go puro): [`modernc.org/sqlite`](https://gitlab.com/cznic/sqlite) (base de datos) y [`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys) (chequeo de procesos en Windows). La interfaz es HTML/CSS/JS sin dependencias externas ni CDN.

## Instalación

### Windows (recomendado): instalador guiado

1. Descargá `AgentHuddle-<versión>-windows-amd64.zip` desde [Releases](https://github.com/Faree2002/agent-huddle/releases) y descomprimilo.
2. Hacé doble clic en **`huddle.exe`** (o corré `huddle.exe setup` en PowerShell).

El instalador hace tres cosas y **pregunta antes de tocar tu configuración**:

1. Copia `huddle.exe` y `huddlew.exe` a `%LOCALAPPDATA%\Programs\AgentHuddle\` (carpeta solo de tu usuario, fuera de OneDrive).
2. Muestra los cambios en `%USERPROFILE%\.claude\settings.json` (equivale a `install-hooks --dry-run`), lista los hooks de otros programas que se conservan sin cambios, y recién con tu «sí» los aplica, con copia de seguridad.
3. Crea el acceso directo **Agent Huddle** en el Escritorio (el real, aunque esté en OneDrive) y en el menú Inicio. Te pregunta si querés habilitar el acceso desde el celular (`--lan`).

Para actualizar, repetí lo mismo con el zip nuevo (cerrá antes la ventana de Huddle). Opciones: `--yes` (no preguntar), `--lan`, `--no-shortcut`, `--dir RUTA`.

Cuando el repositorio sea público también va a funcionar en una línea de PowerShell, que baja la última versión, verifica su SHA-256 y ejecuta el instalador:

```powershell
irm https://raw.githubusercontent.com/Faree2002/agent-huddle/main/install.ps1 | iex
```

Con un zip ya descargado: `.\install.ps1 -Zip .\AgentHuddle-<versión>-windows-amd64.zip`.

**Sin ventanas que parpadeen:** `huddlew.exe` es el mismo programa compilado sin consola. Los hooks usan ese archivo, así que Windows no abre ninguna ventana con cada evento. `huddle.exe` (con consola) es el que usás vos y el que abre el acceso directo.

**Desinstalar:** `huddle.exe uninstall` quita solo los hooks de Huddle y los accesos directos. Tus datos y el programa quedan; el comando te dice qué carpetas borrar si querés eliminarlos.

### Compilar desde el código

Requiere [Go](https://go.dev/dl/) 1.26+.

```powershell
git clone https://github.com/Faree2002/agent-huddle.git
cd agent-huddle
.\scripts\build-windows.ps1 0.4.0   # tests + huddle.exe + huddlew.exe
.\huddle.exe setup
```

En Linux o macOS: `go build -trimpath -ldflags "-s -w" -o huddle ./cmd/huddle` y después `./huddle setup` (instala en `~/.local/share/agent-huddle/bin`, sin accesos directos). El paquete de Windows se arma desde cualquier sistema con `scripts/build-release.sh <versión>`; al subir un tag `vX.Y.Z`, GitHub Actions lo publica en Releases.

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

Abrí el acceso directo **Agent Huddle**, o: `huddle.exe serve --open`.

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

Arquitectura: [docs/ARQUITECTURA.md](docs/ARQUITECTURA.md) · Seguridad: [SECURITY.md](SECURITY.md) · Contribuir: [CONTRIBUTING.md](CONTRIBUTING.md)

## Licencia

[MIT](LICENSE) © 2026 Fabricio Pereira. Las dependencias tienen licencias BSD y MIT (ver sus archivos `LICENSE`); si redistribuís binarios, incluí sus avisos.

## Ícono

El ícono (agentes de distintos colores reunidos en ronda, como los distintos proveedores de IA) está en [`assets/branding/`](assets/branding/) en SVG, PNG e ICO. En Windows va embebido en `huddle.exe` y `huddlew.exe` junto con los datos de versión; para regenerarlo después de cambiarlo: `scripts/gen-winres.sh`.
