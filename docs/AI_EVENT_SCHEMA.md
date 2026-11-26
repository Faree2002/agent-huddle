# Modelo de eventos estandarizado (propuesta)

> **Estado: implementado** en `internal/core/event.go` (rama `multi-ia`). Diferencias con la propuesta original:
> - `timestamp` se guarda como `hook_ts` (unix ns) + `timestamp_source`;
> - `correlation` se guarda en columnas planas (`tool_use_id`, `prompt_id`);
> - `tool` se guarda en columnas planas (`tool_name`, `tool_category`);
> - se agregaron `identity` (verified/declared/legacy) y `type_exact`.

Cada adaptador traduce los eventos de su proveedor a **eventos canónicos**. El núcleo (máquina de estados, base de datos, UI) solo entiende este formato.

## 1. Evento canónico

```jsonc
{
  "schema_version": 2,
  "event_id": "ev_9f2c…",            // determinístico (ver §4): permite deduplicar
  "provider": "codex",               // id del adaptador registrado
  "provider_version": "0.170.0",     // si el proveedor lo informa; null si no
  "provider_event": "PostToolUse",   // nombre ORIGINAL del evento, para auditoría
  "provider_session_id": "abc…",
  "provider_agent_id": "main",       // "main" = agente principal de la sesión
  "agent_type": "Explore",           // null si el proveedor no lo informa
  "parent_agent_id": null,           // null = desconocido
  "parent_confidence": null,         // "reported" | "confirmed" | "inferred" | null
  "project_id": "42c3f8ea8587",      // lo calcula el NÚCLEO (Git o carpeta), nunca el adaptador
  "event_type": "tool.completed",    // ver §2
  "timestamp": "2026-11-26T14:03:11.204Z", // cuándo ocurrió (del proveedor o del inicio del hook)
  "timestamp_source": "hook",        // "provider" | "hook" | "server"
  "received_at": "2026-11-26T14:03:11.260Z",
  "origin": "live",                  // "live" | "deferred" (spool) | "recovered" (futuro)
  "status": "ok",                    // ver §3
  "correlation": {                   // ids opcionales para unir eventos relacionados
    "turn_id": "t_12",
    "tool_use_id": "toolu_01…",
    "prompt_id": null
  },
  "tool": {                          // solo en eventos tool.*
    "name": "Bash",                  // nombre original
    "category": "shell",             // ver §2.2
    "summary": { "command": "go test ./…", "description": "Run tests" },
    "duration_ms": 1840
  },
  "metadata": { },                   // campos específicos, ya recortados y redactados (§5)
  "capabilities_ref": "codex@1"      // versión de la declaración de capacidades vigente
}
```

**Campos obligatorios:** `schema_version`, `event_id`, `provider`, `provider_event`, `provider_session_id`, `provider_agent_id`, `event_type`, `timestamp`, `timestamp_source`, `received_at` y `origin`. Todos los demás admiten `null` o pueden omitirse.

**Sobre `capabilities`:** no se copia la lista completa en cada evento, porque sería redundante y pesado. Cada evento referencia la declaración vigente con `capabilities_ref`, y la declaración completa vive en el registro de adaptadores (ver [AI_ADAPTER_DEVELOPMENT.md](AI_ADAPTER_DEVELOPMENT.md)).

**Claves internas:**
- sesión = `(provider, provider_session_id)`;
- agente = `(provider, provider_session_id, provider_agent_id)`.

Así dos herramientas con el mismo id de sesión nunca colisionan.

## 2. Tipos canónicos

### 2.1 `event_type`

| Tipo | Significado | Claude Code | Codex | Gemini CLI | Copilot CLI |
|---|---|---|---|---|---|
| `session.started` | Sesión iniciada o reanudada | SessionStart | SessionStart | SessionStart | sessionStart |
| `session.ended` | Sesión cerrada | SessionEnd | SessionEnd | SessionEnd | sessionEnd |
| `turn.started` | Prompt del usuario (o del sistema) | UserPromptSubmit | UserPromptSubmit | BeforeAgent | userPromptSubmitted |
| `turn.completed` | El agente terminó su turno | Stop | Stop | AfterAgent | agentStop |
| `turn.failed` | El turno terminó por error | StopFailure | — | — | errorOccurred |
| `turn.interrupted` | Cancelado por el usuario | (`is_interrupt`) | Interrupt | — | — |
| `tool.started` | Antes de ejecutar una herramienta | PreToolUse | PreToolUse | BeforeTool | preToolUse |
| `tool.completed` | Herramienta exitosa | PostToolUse | PostToolUse | AfterTool | postToolUse |
| `tool.failed` | Herramienta fallida | PostToolUseFailure | (derivado, parcial) | (derivado, parcial) | postToolUseFailure |
| `permission.requested` | Espera una decisión de permiso | PermissionRequest | PermissionRequest | Notification (ToolPermission) | permissionRequest |
| `permission.denied` | Denegado automáticamente | PermissionDenied | — | — | — |
| `input.requested` | El agente hace una pregunta | PreToolUse(AskUserQuestion) | — | — | — |
| `agent.started` | Subagente iniciado | SubagentStart | SubagentStart | — | subagentStart |
| `agent.stopped` | Subagente terminado | SubagentStop | SubagentStop | — | subagentStop |
| `agent.idle` | Teammate inactivo | TeammateIdle | — | — | — |
| `task.created` / `task.completed` | Lista de tareas compartida | TaskCreated / TaskCompleted | — | — | — |
| `context.compacting` / `context.compacted` | Compactación del contexto | PreCompact / PostCompact | PreCompact / PostCompact | PreCompress / — | preCompact / — |
| `notification` | Aviso del sistema | Notification | — | Notification | notification |
| `workspace.changed` | Cambió el directorio | CwdChanged | — | — | — |
| `unknown` | Evento que el adaptador no reconoce | (cualquiera) | (cualquiera) | (cualquiera) | (cualquiera) |

"—" significa que el proveedor **no** informa ese evento. El adaptador no lo fabrica. La equivalencia de `Notification (ToolPermission)` con `permission.requested` en Gemini es **parcial** y se marca así en las capacidades.

**Regla para agregar tipos:** solo se crea un tipo canónico nuevo cuando al menos dos proveedores reales lo informan. Lo exclusivo de uno va en `metadata`.

### 2.2 `tool.category`

`shell`, `file.read`, `file.write`, `file.edit`, `search`, `web`, `agent.spawn`, `agent.message`, `user.question`, `task`, `mcp`, `other`.

El nombre original siempre se conserva en `tool.name`. Si el adaptador no sabe categorizar una herramienta, usa `other`; nunca adivina.

## 3. `status`

| Valor | Uso |
|---|---|
| `ok` | Evento normal |
| `error` | `tool.failed`, `turn.failed` |
| `cancelled` | Cancelación o interrupción |
| `pending` | Solicitudes abiertas (`permission.requested`, `input.requested`) |
| `unknown` | El proveedor no permite saberlo |

## 4. `event_id` y deduplicación

```
event_id = "ev_" + hex(sha256(provider ‖ provider_session_id ‖ provider_agent_id ‖
                              provider_event ‖ correlation.tool_use_id ‖ timestamp ‖ sha256(payload_slim)))[:24]
```

- La base de datos tiene un índice único sobre `event_id`. Un duplicado se ignora y queda contado en un contador de diagnóstico.
- Cubre: un hook registrado dos veces (por ejemplo, Copilot leyendo `.claude/settings.json` además de su propia configuración), un reenvío desde el spool después de un POST que en realidad llegó, y la reingesta del mismo archivo.
- **Límite conocido:** si el proveedor no da marca de tiempo y dos eventos idénticos ocurren en el mismo nanosegundo, se cuentan como uno. Es aceptable para observación.

## 5. `metadata`: qué se puede guardar

| Permitido | Prohibido (siempre) |
|---|---|
| Rutas de archivos, nombres de herramientas, comandos **recortados (1000 caracteres) y redactados** | Contenido de archivos o de ediciones (solo su longitud) |
| Primeros 500 caracteres de un prompt, **redactados** | Prompts completos |
| Último mensaje del agente, recortado a 500 caracteres y redactado | Respuestas completas del modelo, razonamiento |
| Códigos y tipos de error, duración | Salidas de herramientas (stdout, resultados) |
| Tipo de subagente, descripción de la tarea (recortada) | Credenciales, tokens, cabeceras HTTP, variables de entorno |
| Nombres de modelo y modo de permisos | Transcripts (solo se guarda su **ruta**) |

Los límites se aplican **dos veces**:
1. en el hook, con `Slim()` del adaptador, antes de tocar el disco o la red;
2. en el núcleo, con la validación y la redacción final, por si un adaptador tiene un error.

## 6. Compatibilidad entre versiones

- **Sobre del hook:**
  - `v: 1` (actual, sin `provider`): se interpreta como `claude-code`, con verificación de forma;
  - `v: 2`: incluye `provider` y `provider_version` (si se conoce).
- Los adaptadores ignoran campos desconocidos y convierten eventos desconocidos en `unknown`, sin error.
- Cada adaptador declara `min_version` y `tested_versions`. Si el proveedor informa una versión fuera de ese rango, se marca en la UI ("versión no probada") pero se sigue observando.
- **Migración de base de datos v1 → v2:** aditiva. Las filas existentes quedan con `provider = 'claude-code'`, `event_type` calculado a partir de `event` y `provider_event = event`.
