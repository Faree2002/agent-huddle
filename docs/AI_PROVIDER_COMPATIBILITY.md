# Compatibilidad con proveedores de IA

> **Estado: investigación del 2026-11-25/26. Ningún adaptador nuevo está implementado.** Solo Claude Code funciona hoy.

## Cómo leer este documento

Cada dato indica su **nivel de verificación**:

| Nivel | Significado |
|---|---|
| ✅ **Probado** | Funciona con sesiones reales de la herramienta. |
| 📘 **Fuente primaria** | Leído en la documentación o el código oficial del proveedor (commit indicado). Todavía no probado en una sesión real. |
| ⚠️ **No verificado** | Solo fuentes secundarias, o fuentes que se contradicen. No se usará para implementar hasta confirmarlo. |

Valores de capacidad: **Disponible**, **Parcial** (con limitaciones indicadas), **No disponible** (la herramienta no lo ofrece), **No compatible** (lo ofrece, pero no encaja con un Huddle local), **Requiere configuración** (el usuario tiene que habilitar o aprobar algo).

Restricción respetada: solo interfaces oficiales documentadas (hooks, telemetría). Nada de ingeniería inversa, lectura de bases de datos internas de las aplicaciones ni APIs privadas.

### Fuentes consultadas

| Proveedor | Fuente | Nivel |
|---|---|---|
| Claude Code | Documentación oficial `code.claude.com/docs` y sesiones reales con Claude Code 2.1.325 (etapa 1). | ✅ |
| OpenAI Codex CLI | Repositorio `openai/codex`, commit `58b1469` (2026-11-25): esquemas JSON generados de los hooks (`codex-rs/hooks/schema/generated/*.input.schema.json`), tipos del protocolo (`app-server-protocol/schema/typescript/v2/Hook*.ts`) y `config/src/hook_config.rs`. | 📘 |
| Gemini CLI | Repositorio `google-gemini/gemini-cli`, commit `60f8082` (2026-11-25): `docs/hooks/reference.md`, `docs/hooks/index.md`, `docs/core/subagents.md`, `docs/cli/telemetry.md`. | 📘 |
| GitHub Copilot | Repositorio `github/docs`, commit `8b038c5` (2026-11-25): `content/copilot/reference/hooks-reference.md` y páginas relacionadas. | 📘 |
| Cursor | `cursor.com/docs/hooks` **no es accesible** desde el entorno de investigación. Solo hay resultados de búsqueda y blogs de terceros, que se contradicen sobre la CLI. | ⚠️ |

Los sitios `developers.openai.com`, `geminicli.com`, `docs.github.com` y `cursor.com` no eran accesibles desde el entorno de investigación. Por eso se usaron los repositorios públicos de cada proveedor, que publican esa misma documentación o el código que la genera.

## Matriz de compatibilidad (observación)

| Capacidad | Claude Code ✅ | Codex CLI 📘 | Gemini CLI 📘 | Copilot CLI 📘 | Cursor ⚠️ |
|---|---|---|---|---|---|
| Mecanismo | Hooks `command` | Hooks `command` (`hooks.json` / `config.toml`) | Hooks `command` (`settings.json`) | Hooks (`~/.copilot/hooks/*.json`, `.github/hooks/*.json`) | Hooks (`hooks.json`) ⚠️ |
| Hooks asíncronos | Disponible (`async`) | Disponible (`async`) | **No disponible**: síncronos (salvo eventos *advisory*) | **Parcial**: solo `notification` es asíncrono | ⚠️ |
| Forma exec (sin shell) | Disponible (`args`) | **No disponible**: `command` + `commandWindows` como texto | No disponible (`command`) | Disponible (`exec`, solo CLI) | ⚠️ |
| ID de sesión | `session_id` | `session_id` (+ `turn_id`) | `session_id` | `sessionId` / `session_id` | `conversation_id` ⚠️ |
| Inicio y fin de sesión | Disponible | Disponible | Disponible | Disponible | ⚠️ |
| Turno: prompt y fin | Disponible | Disponible (`UserPromptSubmit`, `Stop`) | Disponible (`BeforeAgent`, `AfterAgent`) | Disponible (`userPromptSubmitted`, `agentStop`) | ⚠️ |
| Herramienta antes y después | Disponible | Disponible (`PreToolUse`, `PostToolUse`) | Disponible (`BeforeTool`, `AfterTool`) | Disponible (`preToolUse`, `postToolUse`) | ⚠️ |
| Fallo de herramienta | Disponible (`PostToolUseFailure`) | **Parcial**: no hay evento propio; `tool_response` es de formato libre | **Parcial**: dentro de `AfterTool` | Disponible (`postToolUseFailure`) | ⚠️ |
| Errores de turno o API | Disponible (`StopFailure`) | No disponible como evento | No verificado | Disponible (`errorOccurred`) | ⚠️ |
| Cancelación por el usuario | Parcial | Disponible (`Interrupt`) | No verificado | Parcial (`sessionEnd.reason`) | ⚠️ |
| Solicitud de permiso | Disponible | Disponible (`PermissionRequest`) | Parcial (`Notification` con `ToolPermission`) | Disponible (`permissionRequest`, `notification`) | ⚠️ |
| Subagentes: inicio y fin | Disponible | Disponible (`SubagentStart`, `SubagentStop`) | **No disponible en hooks**: Gemini tiene subagentes, pero el esquema base no los identifica | Disponible (`subagentStart`, `subagentStop`) | ⚠️ |
| ID del agente en cada evento | `agent_id`, `agent_type` | `agent_id`, `agent_type` (opcionales) | No disponible | `agentId`, `agentType` | ⚠️ |
| Padre del subagente | **Confirmado** por correlación (`agentId` del tool `Agent`) | **Inferido**: no hay campo de padre | No disponible | **Reportado** (`parentAgentId`, "cuando se conoce") | ⚠️ |
| Mensajes entre agentes | Parcial (tool `SendMessage` en `PreToolUse`) | No verificado | No disponible | No verificado | ⚠️ |
| Tareas (task list) | Disponible (`TaskCreated`, `TaskCompleted`) | No disponible | No disponible | No disponible | ⚠️ |
| Marca de tiempo | La pone Huddle | La pone Huddle | `timestamp` ISO 8601 | `timestamp` (ms o ISO) | ⚠️ |
| PID del proceso (detección de cierre abrupto) | Disponible (padre del hook, verificado) | **Requiere verificación** (el hook se ejecuta vía shell) | Requiere verificación (shell) | Disponible con `exec`; con shell, requiere verificación | ⚠️ |
| Requisito de confianza | Workspace trust en hooks de proyecto | **Requiere configuración**: el usuario aprueba el hook en `/hooks` (`untrusted` → `trusted`) | **Requiere configuración**: los hooks de proyecto con huella nueva quedan sin confianza | Hooks de repo requieren *workspace admission* | ⚠️ |
| Windows | Disponible (exec form) | Disponible (`commandWindows`) | No verificado | Disponible (`powershell` / `exec`) | ⚠️ |
| Telemetría OpenTelemetry (fuente secundaria) | Disponible | No verificado | Disponible (incluye salida a archivo local) | No verificado | ⚠️ |

## Matriz de control (para la etapa 4, no se usa todavía)

| Capacidad | Claude Code | Codex CLI | Gemini CLI | Copilot CLI | Cursor |
|---|---|---|---|---|---|
| Aprobar o denegar una herramienta | Disponible (`PermissionRequest`, `PreToolUse`) | Disponible (`PermissionRequest`, `PreToolUse`) 📘 | Parcial (`BeforeTool`: deny o reescritura) 📘 | Disponible (`permissionRequest`, `preToolUse`) 📘 | ⚠️ (`beforeShellExecution`: allow, ask o deny, según terceros) |
| Pausa antes de la próxima herramienta | Parcial (retener el hook) | Parcial (mismo mecanismo) 📘 | Parcial (hook síncrono con timeout) 📘 | Parcial (timeout de 30 s por defecto) 📘 | ⚠️ |
| Detener el bucle del agente | Parcial (`PostToolBatch`, `continue:false`) | No verificado | Disponible (`continue:false`) 📘 | Parcial (bloqueos en `agentStop`) 📘 | ⚠️ |
| Enviar un mensaje a la sesión | Parcial (socket de entrada) | No verificado | No verificado | No verificado | ⚠️ |

**Regla:** ninguna capacidad de control se activa en Huddle sin su propia auditoría de seguridad ([AI_SECURITY.md](AI_SECURITY.md)).

## Notas por proveedor

### Claude Code ✅
Es la integración actual. No hay cambios funcionales: se convierte en el adaptador `claude-code`.

### OpenAI Codex CLI 📘
- **Eventos:** `SessionStart`, `SessionEnd`, `UserPromptSubmit`, `PreToolUse`, `PermissionRequest`, `PostToolUse`, `PreCompact`, `PostCompact`, `SubagentStart`, `SubagentStop`, `Stop`, `Interrupt`, `PreModelRequest` y `PostModelRequest`.
- **Campos:** casi idénticos a los de Claude (`session_id`, `turn_id`, `transcript_path`, `cwd`, `model`, `permission_mode`, `agent_id`, `agent_type`, `tool_name`, `tool_input`, `tool_response`, `tool_use_id`). Es el adaptador más simple.
- **Confianza obligatoria:** Codex no ejecuta un hook nuevo o modificado hasta que el usuario lo aprueba. Huddle **no** debe intentar saltear ese paso. El instalador lo indica y el estado se muestra como "Requiere configuración".
- **Windows:** usa `commandWindows`, un comando de texto, no forma exec. Hay que verificar el comillado de rutas con espacios.
- **Importación de hooks:** Codex puede importar hooks desde el `settings.json` de Claude (ver la sección 5 de [AI_AGNOSTIC_ARCHITECTURE.md](AI_AGNOSTIC_ARCHITECTURE.md)).
- **Pendiente de verificar en sesión real:** el formato de `tool_response` cuando una herramienta falla; si el PID padre del hook es el proceso de Codex.

### Gemini CLI 📘
- **Eventos:** `SessionStart`, `SessionEnd`, `BeforeAgent`, `AfterAgent`, `BeforeModel`, `BeforeToolSelection`, `AfterModel`, `BeforeTool`, `AfterTool`, `Notification` y `PreCompress`.
- **Entrada base:** `session_id`, `transcript_path`, `cwd`, `hook_event_name`, `timestamp`.
- **Hooks síncronos** (timeout por defecto de 60 s): se usa entrega *spool-first* para no agregar latencia.
- **Sin identificación de subagentes en los hooks.** Huddle mostrará un solo agente por sesión y lo dirá explícitamente ("este proveedor no informa subagentes"). No se inventan subagentes.
- **Telemetría OTel local** (`outfile`): posible fuente complementaria en el futuro (por ejemplo, métricas `gemini_cli.agent.*`). Requiere configuración del usuario.
- **Advertencia oficial:** el stdout del hook debe contener solo JSON. El forwarder de Huddle ya cumple (no escribe nada).

### GitHub Copilot 📘
- **Superficies:**
  - **Copilot CLI:** compatible, corre en tu PC.
  - **Copilot cloud agent:** **no compatible** con un Huddle local. Corre en un sandbox de GitHub, con red restringida, y no puede llegar a `127.0.0.1` de tu PC.
  - **VS Code:** la documentación menciona un formato "compatible con VS Code" (eventos en PascalCase y campos snake_case), pero no se pudo leer la documentación de VS Code. ⚠️ No verificado.
- **Eventos:** `sessionStart`, `sessionEnd`, `userPromptSubmitted`, `userPromptTransformed`, `preToolUse`, `postToolUse`, `postToolUseFailure`, `permissionRequest`, `notification`, `preCompact`, `subagentStart`, `subagentStop`, `agentStop` y `errorOccurred`.
- **Subagentes:** el único proveedor que informa el padre (`parentAgentId`), "cuando se conoce".
- **Lee `.claude/settings.json` del repositorio** (ver el riesgo de atribución en la arquitectura).
- **Timeout por defecto de 30 s.** Admite `exec` (sin shell, solo CLI) y `powershell`.

### Cursor ⚠️
- Según fuentes secundarias, tiene `hooks.json` (`.cursor/hooks.json` y `~/.cursor/hooks.json`) con eventos como `sessionStart`, `preToolUse`, `postToolUse`, `beforeShellExecution`, `afterFileEdit`, `subagentStart`, `subagentStop` y `stop`.
- Un hilo del foro oficial indica que **la CLI de Cursor solo soporta un subconjunto** de eventos.
- **No se implementa nada** hasta leer `cursor.com/docs/hooks` y probar con una sesión real.

### Otros asistentes (sin investigar)
OpenCode, Cline, Windsurf, Kiro, Aider y similares. **No están evaluados.** Se agregan a esta matriz solo después de revisar su documentación oficial. No se crean adaptadores especulativos.

## Fuentes web consultadas (solo búsqueda, no usadas como verdad)

- [Codex Configuration Reference](https://developers.openai.com/codex/config-reference)
- [Gemini CLI hooks](https://geminicli.com/docs/hooks/) y [Hooks reference](https://geminicli.com/docs/hooks/reference/)
- [Cursor Hooks](https://cursor.com/docs/hooks)
- [Cursor CLI doesn't send all events defined in hooks (foro)](https://forum.cursor.com/t/cursor-cli-doesnt-send-all-events-defined-in-hooks/148316)
- [GitHub Copilot hooks reference](https://docs.github.com/en/copilot/reference/hooks-reference) y [Using hooks with Copilot CLI](https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/use-hooks)
