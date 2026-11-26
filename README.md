# Agent Huddle

Centro de operaciones local para supervisar agentes de **Claude Code** en tiempo real, **sin consumir tokens adicionales**.

Huddle no usa modelos para supervisar: escucha los [hooks](https://code.claude.com/docs/en/hooks) que Claude Code ya ejecuta, aplica reglas locales y muestra el estado en una web en `http://127.0.0.1:7357`.

> **Estado: etapa 1, observación.** Huddle muestra lo que hacen tus agentes, pero todavía **no** aprueba permisos, no pausa ni cancela. Hoja de ruta: [docs/ETAPAS.md](docs/ETAPAS.md).

## Qué hace hoy

- Lista en vivo de sesiones y agentes (principal, subagentes y teammates), agrupados por repositorio Git (worktrees juntos) o por carpeta.
- Estados por reglas: trabajando, ejecutando herramienta, esperando permiso, esperando respuesta, finalizado, error de API, cerrada y **proceso perdido** (Claude terminó sin avisar).
- Cola de permisos y preguntas pendientes (solo lectura: se responden en la terminal o con Remote Control).
- Errores recientes, actividad en vivo y detalle de cada agente, con alias y roles propios de Huddle.
- Vista para celular en la red local, con código de acceso (`serve --lan`).
- Si Huddle está cerrado, los eventos no se pierden: se guardan y se cargan al abrirlo (marcados como **diferidos**).

## Requisitos y compatibilidad

| | |
|---|---|
| Sistema | **Windows 10/11 x64** (objetivo principal). También compila y funciona en Linux y macOS. |
| Claude Code | Versión con hooks `async` y forma exec (`args`). Probado con **2.1.325**. |
| Git | Opcional. Sin Git, los proyectos se agrupan por carpeta. |
| Para compilar | [Go](https://go.dev/dl/) **1.26** o superior. Sin CGO ni compilador de C. |

Estado de validación en Windows: el ejecutable se compila para Windows, pero las pruebas de integración se hicieron en Linux. La validación manual en Windows está pendiente (ver [docs/ETAPAS.md](docs/ETAPAS.md)).

Dependencias (todas en Go puro): [`modernc.org/sqlite`](https://gitlab.com/cznic/sqlite) (base de datos) y [`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys) (chequeo de procesos en Windows). La interfaz es HTML/CSS/JS sin dependencias externas ni CDN.

## Instalación

### 1. Compilar

```bash
git clone https://github.com/Faree2002/agent-huddle.git
cd agent-huddle
go test ./...
```

En Windows (PowerShell):

```powershell
go build -trimpath -ldflags "-s -w" -o huddle.exe ./cmd/huddle
```

En Linux o macOS:

```bash
go build -trimpath -ldflags "-s -w" -o huddle ./cmd/huddle
```

Compilar para Windows desde otro sistema: `GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o huddle.exe ./cmd/huddle`.

### 2. Ubicar el ejecutable

Copiá `huddle.exe` a una carpeta fija **que solo tu usuario pueda modificar**, por ejemplo `%LOCALAPPDATA%\Programs\AgentHuddle\`. Claude Code va a ejecutar ese archivo en cada evento, así que no lo pongas en carpetas compartidas. Evitá también carpetas sincronizadas (OneDrive, Dropbox), que pueden bloquear o descargar el archivo.

Si después lo movés, repetí el paso 3: los hooks guardan la ruta exacta.

### 3. Registrar los hooks

```powershell
huddle.exe install-hooks --dry-run   # muestra el resultado sin escribir nada
huddle.exe install-hooks
```

Modifica `~/.claude/settings.json` (o `$CLAUDE_CONFIG_DIR/settings.json`):

- crea un backup `settings.json.bak-huddle-<fecha>`;
- agrega una entrada por evento marcada con `--agent-huddle`;
- respeta todo lo demás (otros hooks, permisos, orden de las claves);
- si lo corrés de nuevo no duplica nada.

Para quitarlos: `huddle.exe uninstall-hooks`, que solo borra las entradas de Huddle.

### 4. Iniciar

```powershell
huddle.exe serve --open
```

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
