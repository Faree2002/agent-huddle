# Agent Huddle — Arquitectura

Centro de operaciones local para supervisar agentes de Claude Code **sin consumir tokens adicionales**.

## 1. Principios (no negociables)

1. Supervisión normal = **0 tokens adicionales**. Nada de hooks `prompt`/`agent`, nada de llamadas a modelos.
2. Procesamiento **local y por reglas**. Sin IA para clasificar, detectar duplicados o conflictos.
3. En modo **Observar**, Huddle no modifica el comportamiento de Claude: hooks asíncronos, salida vacía, siempre `exit 0`.
4. **Hechos confirmados ≠ inferencias**. Todo dato inferido se marca como tal en el modelo y en la UI.
5. **No simular** capacidades. Toda intervención registra: qué se pidió, quién, resultado real, cuándo.
6. **Windows nativo** primero. Un único ejecutable, sin runtimes que instalar.

## 2. Vista general

```
 Claude Code (terminal / --bg / subagentes / teammates)
        │  hook "command" en forma exec (sin shell), async:true
        ▼
 huddle.exe hook ──POST 127.0.0.1:7357/api/ingest (token)──►  huddle.exe serve
        │  si Huddle no responde                                 │
        └─► spool/  (un archivo por evento) ──ingesta diferida──►│
                                                                 ├─ normalizador + redacción
                                                                 ├─ máquina de estados (reglas)
                                                                 ├─ SQLite (WAL)
                                                                 └─ HTTP: UI embebida + SSE
                                                                        ▼
                                                     Navegador PC / celular (Wi-Fi de casa)
```

Fuera de casa, la intervención se hace con **Remote Control** (app de Claude). Huddle no lo reemplaza.

## 3. Por qué este diseño

| Decisión | Alternativa descartada | Motivo |
|---|---|---|
| Go, binario único `huddle.exe` | Node/Python | Sin runtime en Windows, ~10–20 MB RAM, arranque rápido del hook, compila cruzado. |
| Hook `command` en **forma exec** (`args`) + `async:true` | Hook `http` directo | Si Huddle está cerrado, un hook `http` falla y Claude muestra "hook error" en el transcript (modifica la experiencia). El forwarder siempre sale 0, en silencio, y guarda el evento en el *spool* para no perderlo. La forma exec evita Git Bash/PowerShell en Windows. |
| SQLite puro Go (modernc) | Postgres, archivos JSON | Sin servicios, sin CGO, transaccional, consultas para historial. |
| SSE (Server-Sent Events) | WebSocket | El flujo en vivo es servidor→cliente; las acciones serán POST. Menos código, reconexión nativa del navegador. |
| UI vanilla JS embebida (sin build) | React + bundler | Sin cadena de compilación frágil; liviana en el celular. i18n por diccionario (`web/i18n/es.json`). |

## 4. Componentes (carpetas)

```
cmd/huddle/                   CLI (hook, serve, app, setup, uninstall, install-hooks, status, doctor, diagnostics, backup, restore) + app WebView2/bandeja + actualizaciones
internal/core/                eventos canónicos, procedencia, capacidades, interfaz Adapter (no conoce a ningún proveedor)
internal/pipeline/            sobres v1/v2, identificación del proveedor, validación, rechazos
internal/providers/           registro de adaptadores
internal/providers/claudecode/ adaptador de Claude Code
internal/providers/conformance/ kit que todo adaptador debe pasar
internal/sanitize/            recorte y redacción de secretos (común a todos los proveedores)
internal/config/              rutas (%LOCALAPPDATA%\AgentHuddle), puerto, token
internal/hookcli/             forwarder del hook: stdin → POST → (fallo) spool
internal/install/             alta/baja idempotente de hooks en settings.json con backup
internal/store/               esquema SQLite, migraciones, máquina de estados, consultas
internal/projects/            agrupación por raíz Git (worktrees juntos) o directorio
internal/proc/                procesos perdidos e «Ir a la sesión»
internal/server/              HTTP, auth, SSE, modo LAN, ingesta del spool
internal/setup/, update/      instalación desde el zip y actualizaciones (firma minisign, canal, Manager con consentimiento)
web/                          UI embebida (HTML/CSS/JS) + i18n
installer/                    instalador NSIS (Setup.exe)
testdata/fixtures/            payloads REALES capturados de Claude Code (anonimizados)
```

Para agregar otro proveedor: un paquete en `internal/providers/<id>/` que implemente `core.Adapter`, pase `conformance.Run` y sume una línea al registro. El núcleo no se modifica.

## 5. Modelo de datos (etapa 1)

- `projects(id, root, name, kind[git|dir])`
- `sessions(session_id, project_id, cwd, worktree_root, branch, transcript_path, claude_pid, state, started_at, last_event_at, ended_at, end_reason, title, origin)`
- `agents(session_id, agent_id, agent_type, teammate_name, parent_agent_id, parent_confirmed, description, state, state_since, current_tool, current_detail, tool_count, error_count, consecutive_failures, last_message, alias, role, …)` — el agente principal usa `agent_id = "main"`.
- `requests(id, session_id, agent_id, kind[permission|question], tool_name, detail, created_at, resolved_at, resolution, resolution_confirmed)` — solicitudes **observadas**.
- `events(id, session_id, agent_id, event, tool_name, tool_use_id, prompt_id, hook_ts, received_at, origin[live|deferred|recovered], detail)` — **solo metadatos** (decisión c): comando/archivo recortados y redactados; nunca contenido completo ni salidas de herramientas. El detalle completo se consulta bajo demanda en el transcript.

## 6. Reglas de estado (agente)

| Evento | Estado resultante |
|---|---|
| `SessionStart` | sesión `idle`, agente main `idle` |
| `UserPromptSubmit` | `working` (si el prompt es `<task-notification>` se marca como turno del sistema, no humano) |
| `PreToolUse` | `tool` (herramienta en curso; **no** cuenta como inactividad) · `AskUserQuestion` → `waiting_input` |
| `PermissionRequest` | `waiting_permission` + solicitud abierta |
| `PostToolUse` / `PostToolUseFailure` | `working`; fallos consecutivos por herramienta |
| `SubagentStart` | alta del subagente; padre **inferido** por el último `PreToolUse(Agent)` del mismo tipo |
| `PostToolUse(Agent)` con `tool_response.agentId` | padre **confirmado** |
| `SubagentStop` / `TeammateIdle` | `finished` / `idle` |
| `Stop` | main `idle` (con `background_tasks` pendientes si los hay) |
| `StopFailure` | `error` (rate_limit, billing_error, …) |
| `SessionEnd` | sesión y agentes `ended` |
| Proceso de Claude ya no existe y no hubo `SessionEnd` | sesión `lost` (confirmado por el SO) |

Los eventos llegan de procesos asíncronos y pueden desordenarse: cada evento lleva `hook_ts` (tomado al iniciar el hook) y un evento más viejo que el último aplicado a un agente **no retrocede su estado**.

## 7. Seguridad (etapa 1)

- Servidor en `127.0.0.1` por defecto. Acceso desde el celular (LAN) requiere activar `--lan` **con** autenticación de UI (etapa posterior).
- `/api/ingest` exige token aleatorio (archivo con permisos del usuario).
- Validación del header `Host` contra DNS rebinding; los navegadores de otros sitios no pueden inyectar eventos.
- Redacción de secretos (claves API, tokens, `password=`) en todo lo que se guarda.
- `install-hooks` hace backup del `settings.json`, es idempotente y `uninstall-hooks` quita solo las entradas de Huddle.
- Actualizaciones (`internal/update`): `SHA256SUMS.txt` firmado con minisign y verificado con la clave pública embebida antes de descargar el instalador; después, el SHA-256. `update.Manager` descarga y verifica en segundo plano, avisa y solo instala al confirmar o al salir. La instalación la hace `update.Apply` (`huddle update-apply`, el mismo binario copiado a `updates\`): cierre cooperativo (evento `Local\AgentHuddle.Quit` + mutex `Local\AgentHuddle.App`; como último recurso termina solo `huddlew.exe` de esa carpeta, por ruta completa), `VACUUM INTO` a `backups\huddle-<versión>.db`, ejecutables a `*.old`, Setup, `--healthcheck` de la versión nueva y, si algo falla, vuelta atrás de ejecutables y base. `POST /api/update` (actualizar, posponer, no buscar) solo desde `127.0.0.1` y el mismo origen: el celular no ve el aviso ni puede instalar nada en la PC.

## 8. Niveles de autoridad

| Nivel | Etapa | Mecanismo |
|---|---|---|
| Observar | 1 | hooks asíncronos |
| Intervenir | 3 | hooks síncronos solo en `PermissionRequest`/`PreToolUse` (ventana 60 s, nunca auto-aprobar) |
| Controlar | 4 | `claude stop` y equivalentes soportados; terminación forzada solo como opción avanzada |

## 9. Riesgos técnicos y pruebas pendientes

| Riesgo | Mitigación / prueba |
|---|---|
| `ask` desde `PreToolUse` en modo `bypassPermissions` | Prueba obligatoria antes de la etapa 3. |
| Formato de transcripts no estable | Solo para recuperación histórica, marcada `recovered`. |
| Sesiones de WSL vs Huddle en Windows | Fuera de alcance v1. |
| PID reutilizado por el SO (falso "vivo") | Limitación documentada; se combina con la antigüedad del último evento. |
| Tokens de teammates in-process ausentes en OTel | Etapa de consumo: leer transcripts. |
