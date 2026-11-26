# Arquitectura AI-Agnostic — propuesta

> **Estado: propuesta para revisión. No hay código modificado.** Ningún cambio se implementa hasta que lo apruebes.

Documentos relacionados:

- [AI_PROVIDER_COMPATIBILITY.md](AI_PROVIDER_COMPATIBILITY.md): qué ofrece cada herramienta.
- [AI_EVENT_SCHEMA.md](AI_EVENT_SCHEMA.md): modelo de eventos interno.
- [AI_ADAPTER_DEVELOPMENT.md](AI_ADAPTER_DEVELOPMENT.md): cómo escribir un adaptador.
- [AI_SECURITY.md](AI_SECURITY.md): reglas de seguridad para adaptadores.

## 1. Objetivo

Agent Huddle debe observar, organizar y, más adelante, coordinar agentes de **cualquier** herramienta de IA. El núcleo no debe saber qué es Claude Code. Cada herramienta se conecta mediante un **adaptador** que traduce sus eventos a un formato interno común y declara qué puede y qué no puede hacer.

Principios que se mantienen de la versión actual:

- **Aplicación local, offline, sin suscripción a ninguna IA.** Cambiar de Claude a Codex o Gemini no obliga a cambiar de aplicación.
- **Cero tokens adicionales** y procesamiento por reglas.
- **No simular.** Un proveedor que no informa algo no "lo tiene" en Huddle. Lo inferido se marca como inferido.
- **Solo metadatos.** Nunca prompts completos, contenido de archivos, credenciales ni respuestas privadas.

## 2. Análisis de la arquitectura actual

Hoy Huddle funciona y está probado con Claude Code, pero Claude está mezclado en todas las capas:

| Capa | Archivo | Acoplamiento a Claude Code |
|---|---|---|
| Hook (forwarder) | `internal/hookcli/hook.go` | Asume el formato de Claude (`tool_input`, `tool_response`, nombres de campos de contenido). No sabe de qué proveedor viene el evento. |
| Normalización | `internal/ingest/ingest.go` | 14 `case` sobre nombres de eventos de Claude (`PostToolUse`, `SubagentStop`…) y 13 sobre nombres de herramientas de Claude (`Bash`, `Edit`, `Agent`, `AskUserQuestion`…). |
| Máquina de estados | `internal/store/store.go` | Las reglas usan nombres de eventos de Claude. La relación padre→subagente depende del `tool_response.agentId` del tool `Agent`. |
| Base de datos | `internal/store/schema.go` | `session_id` es la clave primaria sin proveedor: dos herramientas podrían colisionar. La columna `event` guarda el nombre de Claude. |
| Instalación | `internal/install/install.go` | Solo sabe editar `~/.claude/settings.json`. |
| Interfaz | `web/app.js` | Resúmenes de eventos con nombres de Claude. "Abrir Claude (Remote Control)" fijo. |

Partes que **ya son neutrales** y se conservan tal cual: el servidor HTTP/SSE y su seguridad, el spool, la detección de procesos perdidos por PID, la agrupación por Git, la retención, la redacción de secretos y la UI (estructura, filtros, detalle).

### Defecto real detectado durante la investigación

El hook actual **no declara de qué proveedor viene el evento**. Esto ya es un riesgo hoy:

- **Codex CLI importa hooks desde el `settings.json` de Claude** (módulo `external-agent-migration/hooks_cla.rs` de su código fuente).
- **Copilot CLI lee los hooks del `.claude/settings.json` del repositorio** (documentación oficial de GitHub).

Si un usuario migra su configuración, Huddle recibiría eventos de Codex o Copilot y los registraría como de Claude. La arquitectura nueva lo corrige con una identificación **explícita y verificada** del proveedor (sección 5).

## 3. Visión general

```
              ┌──────────── proceso del hook (lo ejecuta cada herramienta) ────────────┐
Claude Code ─►│ huddle hook --provider claude-code                                      │
Codex CLI   ─►│ huddle hook --provider codex          ─► adaptador.Slim() ─► sobre v2   │─┐
Gemini CLI  ─►│ huddle hook --provider gemini-cli        (descarta contenido, redacta)  │ │
Copilot CLI ─►│ huddle hook --provider copilot-cli                                      │ │
              └─────────────────────────────────────────────────────────────────────────┘ │
                       entrega: POST a 127.0.0.1 (hooks async)  o  spool-first (hooks sync) │
                                                                                            ▼
┌──────────────────────────────── huddle serve (núcleo, sin saber de proveedores) ────────────┐
│ registro de adaptadores ─► adaptador.Normalize() ─► []Event canónicos                         │
│        │                                                     │                                │
│        └─ capacidades declaradas                              ▼                                │
│                                     validación + deduplicación + redacción final             │
│                                                              ▼                                │
│                                máquina de estados canónica ─► SQLite ─► API / SSE ─► UI      │
└──────────────────────────────────────────────────────────────────────────────────────────────┘
```

## 4. Componentes propuestos

```
internal/
  core/            ← NUEVO. Tipos neutrales: Event, EventType, ToolCategory, Capability.
                     Sin dependencias de ningún proveedor.
  providers/       ← NUEVO
    registry.go      Registro explícito de adaptadores (una línea por proveedor).
    claudecode/      Adaptador de Claude Code (el código actual de ingest + install, movido).
    codex/           Etapa 3.
    geminicli/       Etapa 3.
    copilotcli/      Etapa 3.
    conformance/     Kit de pruebas que todo adaptador debe pasar.
  ingest/          → queda solo con la redacción y los límites (neutral).
  store/           → máquina de estados sobre core.EventType; migración de esquema v2.
  hookcli/         → genérico: recibe --provider y delega Slim() al adaptador.
  install/         → motor genérico (backup, escritura atómica, idempotencia). Cada
                     adaptador aporta "qué archivo y qué entrada".
  server/, projects/, proc/, web/  → sin cambios estructurales.
```

### Decisiones y alternativas descartadas

| Decisión | Alternativa | Por qué |
|---|---|---|
| Adaptadores **compilados** en el binario y registrados explícitamente | Plugins dinámicos (`.so`, WASM, scripts) | Los plugins de Go no funcionan en Windows, y ejecutar código de terceros en el hook amplía la superficie de ataque. Agregar un proveedor = un paquete nuevo + una línea en el registro. El núcleo no cambia. |
| Un **único ejecutable** con `--provider` | Un binario por proveedor | Instalación simple, una sola versión que auditar. |
| **Identificación explícita** del proveedor + verificación de forma | Adivinar por la forma del payload | Ver la sección 5: adivinar falla con las migraciones cruzadas de hooks. |
| **Spool-first** para hooks síncronos | POST siempre | Gemini, Copilot y Cursor ejecutan hooks síncronos: un POST con timeout agrega latencia a cada herramienta. Escribir un archivo local tarda milisegundos. |
| Mapeo declarativo en JSON (futuro, opcional) | — | Solo si aparecen muchos proveedores casi iguales. Hoy agregaría una abstracción innecesaria. |

## 5. Identificación del proveedor

1. El instalador de cada adaptador escribe en **su** configuración el comando `huddle hook --provider <id> --agent-huddle`.
2. El hook incluye `provider` en el sobre (envelope v2).
3. Al normalizar, el adaptador **verifica la forma** del payload. Por ejemplo: Codex envía `turn_id` y `model` en todos sus eventos de herramientas y Claude no; Copilot en camelCase envía `timestamp` numérico y `toolName`.
4. Si la forma no coincide con el proveedor declarado, el evento se guarda como `provider_mismatch` (visible en la UI con su motivo) y no se mezcla con sesiones de otro proveedor. Nunca se "corrige" en silencio.
5. Sobres v1 (sin `provider`), emitidos por instalaciones actuales: se atribuyen a `claude-code` con la misma verificación de forma. Así se mantiene la compatibilidad hacia atrás.

## 6. Entrega de eventos según el tipo de hook

| Modo | Cuándo | Comportamiento del hook |
|---|---|---|
| `post` | El proveedor soporta hooks **asíncronos** (Claude Code `async: true`, Codex `async: true`) | Como hoy: POST a `127.0.0.1` con timeout corto; si falla, spool. |
| `spool-first` | Hooks **síncronos** (Gemini CLI, Copilot CLI, Cursor) | Escribe el sobre en `spool/` y termina, sin red ni espera. El servidor recoge el spool cada ~1 s. |

En ambos modos el hook nunca escribe en stdout, siempre sale con código 0 y aplica `Slim()` antes de persistir nada.

## 7. Estado y modelo interno

- La clave de sesión pasa a ser `(provider, provider_session_id)`. La clave de agente, `(provider, provider_session_id, provider_agent_id)`.
- La máquina de estados usa **tipos canónicos** (`tool.started`, `agent.stopped`…), no nombres de proveedor. Las reglas actuales se traducen una a una (detalle en [AI_EVENT_SCHEMA.md](AI_EVENT_SCHEMA.md)).
- Las relaciones padre→hijo llevan `parent_confidence`: `reported` (el proveedor envía `parent_agent_id`, como Copilot), `confirmed` (correlación verificada, como Claude con `agentId`) o `inferred` (heurística).
- Las capacidades se consultan por proveedor y se muestran por sesión: la UI nunca ofrece un botón de control que el proveedor no soporta.

## 8. Migración sin romper Claude Code

1. **Esquema v2** (migración aditiva, sin borrar datos):
   - columnas `provider` (por defecto `'claude-code'` para las filas existentes), `event_type` canónico y `provider_event` (nombre original);
   - `event_id` con índice único (deduplicación).
2. **Mover** el código de Claude a `providers/claudecode` **sin cambiar su lógica**.
3. **Criterio de aceptación:**
   - los tests actuales (incluido el replay de la sesión real de Claude) pasan sin modificar sus expectativas;
   - una base de datos v1 existente se abre y se ve igual que antes;
   - las instalaciones de hooks existentes (sobres v1) siguen funcionando.

## 9. Plan de implementación por etapas

| Etapa | Contenido | Entregable verificable |
|---|---|---|
| **1. Seguridad y publicación** | Licencia MIT, `govulncheck`, merge de la auditoría, borrar `descargas`, preparación de GitHub. | Repo público con `LICENSE` y escaneos en verde. |
| **2a. Núcleo neutral** | `internal/core`, esquema v2, adaptador `claudecode` extraído, sobre v2 con `--provider`, verificación de forma. | Todos los tests actuales en verde sin cambios. Migración v1→v2 probada. |
| **2b. Capacidades y UI** | Registro de capacidades, insignia de proveedor, filtro por proveedor, matriz en la UI. | La UI muestra "observación" vs "control" por proveedor. |
| **2c. Robustez** | Deduplicación por `event_id`, modo spool-first, kit de conformidad. | El kit corre sobre el adaptador de Claude. |
| **3. Integraciones, una por vez** | Orden sugerido: **Codex CLI** → **Copilot CLI** → **Gemini CLI** → **Cursor**. Cada uno con fixtures reales anonimizados, capturados en una sesión real. | Por proveedor: adaptador + instalador + fixtures + fila verificada en la matriz. |
| **4. Coordinación** | Aprobaciones y pausas (la etapa 3 original), primero en Claude y después en los proveedores que lo permitan. Mensajería entre agentes. | Auditoría de seguridad específica **antes** de habilitar cualquier control. |
| **5. Ecosistema** | Guía de contribución de adaptadores, CI, releases reproducibles, traducción al inglés. | Primer adaptador aportado externamente. |

**Por qué Codex primero:** su esquema de hooks es casi idéntico al de Claude (`session_id`, `agent_id`, `agent_type`, `tool_use_id`), soporta `async` y su código es abierto, así que se puede verificar con fuentes primarias. **Cursor al final:** su documentación oficial no se pudo leer desde este entorno y sus fuentes secundarias se contradicen.

## 10. Riesgos de la propuesta

| Riesgo | Mitigación |
|---|---|
| Regresión en Claude Code durante la extracción | Etapa 2a sin cambios de lógica; los tests y el replay real actúan de red de seguridad. |
| Los formatos de los proveedores cambian entre versiones | Parseo tolerante, evento `unknown` en lugar de error, fixtures versionados, versión mínima declarada por adaptador. |
| Hooks síncronos que demoran al agente | Modo spool-first; presupuesto de 50 ms medido en los tests de conformidad. |
| Proveedor mal atribuido por la migración cruzada de hooks | Sección 5. |
| La abstracción crece más de lo necesario | Solo se agregan tipos canónicos que al menos dos proveedores reales usan. Lo demás va en `metadata`. |
