# Arquitectura AI-Agnostic — propuesta

> **Estado (2026-11-26):** etapas **1 (núcleo independiente)** y **2 (adaptador Claude Code)** implementadas en la rama local `multi-ia` (sin push). Codex, Gemini CLI, Copilot CLI y Cursor siguen como **propuesta**: no se implementan hasta revisar el informe de estas dos etapas.
>
> Leyenda usada en este documento: **[Implementado]** = código + tests; **[Verificado]** = comprobado con Claude Code real o con documentación/código oficial del proveedor; **[Propuesta]** = diseño pendiente.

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

## 3. Visión general (diagrama actualizado)

```
 PROCESO DEL HOOK (lo lanza cada herramienta; no escribe en stdout; exit 0 siempre)
 ┌───────────────────────────────────────────────────────────────────────────────────────┐
 │ huddle hook --provider <id> --agent-huddle         (sin --provider = instalación v1)  │
 │   └─► providers.Get(id) ─► adaptador.Slim(): descarta contenido, recorta, redacta     │
 │         └─► sobre v2 {v, provider, hook_ts, ppid, payload saneado}                    │
 │               ├─ entrega "post"        ─► POST 127.0.0.1 (token) ──┐  si falla        │
 │               └─ entrega "spool-first" ─► spool/ (archivo 0600) ◄──┘                  │
 └──────────────────────────────────────────────────────┬────────────────────────────────┘
                                                        ▼
 HUDDLE SERVE (núcleo: no conoce a ningún proveedor)
 ┌───────────────────────────────────────────────────────────────────────────────────────┐
 │ pipeline.Process                                                     [Implementado]   │
 │   1. versión del sobre (1..2; futuro → rechazo)                                        │
 │   2. proveedor registrado (desconocido → rechazo)                                      │
 │   3. tamaño ≤ 1 MiB, JSON objeto                                                       │
 │   4. adaptador.CheckShape ─ mismatch → rechazo "provider_mismatch" (nunca reatribuye)  │
 │   5. adaptador.Normalize en recover() ─ panic/err → rechazo aislado                    │
 │   6. el núcleo fija provider, identity, origin, schema_version, event_id ─► Validate   │
 │        │ rechazos ─► tabla rejects (solo metadatos) ─► status / /api/diagnostics       │
 │        ▼                                                                              │
 │ store.Apply: deduplicación ─► máquina de estados por tipos canónicos ─► SQLite v2     │
 │        ▼                                                                              │
 │ API: /api/snapshot · /api/events · /api/stream (SSE) · /api/providers · /api/diag…    │
 └──────────────────────────────────────────────────────┬────────────────────────────────┘
                                                        ▼
                            UI (navegador PC / celular con --lan)

 ADAPTADORES (internal/providers, compilados, registro explícito)
   claude-code  [Implementado, Verificado con 2.1.325 y 2.1.332]
   codex · gemini-cli · copilot-cli  [Propuesta, fuentes oficiales leídas]
   cursor  [Propuesta, sin verificar]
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

## 11. Revisión técnica: los 10 puntos

### 11.1 Aislamiento de proveedores [Implementado]
- `Normalize` y `CheckShape` corren dentro de `recover()` (`pipeline.safeNormalize`, `safeShape`). Un panic se convierte en un rechazo `adapter_panic` **de ese sobre**; el resto sigue funcionando (test `TestAdapterIsolation`, con un adaptador que hace panic deliberadamente).
- Todo evento pasa por `core.Event.Validate()`: campos obligatorios, longitudes, tipo canónico conocido, procedencia válida, `detail` ≤ 64 KiB y ≤ 64 claves. Un adaptador defectuoso no puede guardar basura.
- El núcleo sobrescribe `provider`, `identity`, `origin` y los identificadores: un adaptador no puede hacerse pasar por otro proveedor.
- Error de almacenamiento (por ejemplo, disco lleno) ≠ evento inválido: el hook recibe 500 y guarda en el spool, y el spool se reintenta. Un evento inválido nunca se reintenta.

### 11.2 Identificación segura [Implementado y Verificado]
- El hook declara `--provider`; el adaptador **verifica la forma**. Señales fuertes en contra de Claude: `turn_id` (Codex), `sessionId`, `hookEventName`, `toolName` y `toolArgs` (Copilot en camelCase). Señal débil: `timestamp` (Gemini, Copilot en snake_case), que solo rechaza si no hay campos propios de Claude (`prompt_id`, `effort`, `scratchpad_dir`). Así, si Claude agrega `timestamp` en una versión futura, no se rechazan todos sus eventos.
- Prueba real: payloads con forma de Codex y de Copilot enviados por el hook de Claude → **rechazados, ninguna sesión creada**.
- **Limitación conocida:** `SessionStart` y `SessionEnd` de Codex no tienen `turn_id` ni otra señal fuerte. Si llegan por un hook v1 migrado, quedan `neutral` y se aceptan como Claude. Impacto acotado (sesión sin actividad), y desaparece con los hooks v2 de cada proveedor.

### 11.3 Versionado [Implementado]
| Elemento | Versión actual | Anterior | Futura |
|---|---|---|---|
| Sobre del hook (`v`) | 2 | 1: aceptado como `claude-code`, `identity=legacy` | > 2: rechazo `envelope_version` (contado, nunca adivinado) |
| Evento canónico (`schema_version`) | 2 | 1: filas migradas conservan `schema_version=1` | Un tipo canónico nuevo requiere subir la versión |
| Base de datos (`PRAGMA user_version`) | 2 | 1 → migración aditiva automática | > 2: Huddle se niega a abrirla |

### 11.4 Extensibilidad [Implementado]
Un desarrollador externo crea `internal/providers/<id>/` implementando `core.Adapter`, pasa `conformance.Run`, agrega **una línea** al registro y abre un PR. El núcleo no se modifica. Guía: [AI_ADAPTER_DEVELOPMENT.md](AI_ADAPTER_DEVELOPMENT.md). Los plugins dinámicos quedan descartados (ADR-02).

### 11.5 Detección de cambios incompatibles [Implementado]
- Cada adaptador declara `tested_versions`.
- Un cambio de formato aparece como rechazos (`provider_mismatch`, `invalid_event`, `no_session`) o como eventos `unknown`. `huddle status` y `/api/diagnostics` muestran los rechazos de las últimas 24 h por proveedor y motivo, con el último detalle.
- Los fixtures reales de cada versión probada quedan en `testdata/` y el kit los re-ejecuta.
- Verificado: Claude Code pasó de 2.1.325 a 2.1.332 durante el desarrollo y no hubo rechazos ni eventos `unknown`.

### 11.6 Original, normalizado e inferido [Implementado]
| Dato | Dónde | Tipo |
|---|---|---|
| Nombre del evento del proveedor | `provider_event` (columna `event`) | Original |
| Tipo canónico | `event_type` + `type_exact` (false = mapeo parcial) | Normalizado |
| Nombre de la herramienta / categoría | `tool_name` / `tool_category` | Original / normalizado |
| Padre de un subagente | `parent_agent_id` + `parent_provenance` | `reported`, `confirmed` o `inferred` |
| Proveedor | `identity` | `verified`, `declared` o `legacy` |
| Hora | `hook_ts` + `timestamp_source` | `provider`, `hook` o `server` |
| Momento de captura | `origin` | `live`, `deferred` o `recovered` |

Regla: una relación `confirmed` nunca se degrada (`setParent` con `WHERE parent_provenance<>'confirmed'`). La UI ya marca lo inferido ("?" con borde punteado); el futuro mapa de agentes usará línea punteada.

### 11.7 Rendimiento [Implementado y Medido]
| Límite | Valor | Dónde |
|---|---|---|
| Entrada del hook | 16 MiB | `hookcli` |
| Payload saneado | ≤ 256 KiB (si no, marcador) | adaptador |
| Payload en el servidor | ≤ 1 MiB | `pipeline.MaxPayload` |
| `detail` por evento | ≤ 64 KiB, ≤ 64 claves | `core.Validate` |
| Strings | comandos 1000, mensajes 500, tool_input 4000 bytes | adaptador |
| Spool | ≤ 50.000 archivos | `hookcli` |
| Retención | 30 días (configurable) | `store.Prune` |
| Presupuesto de `Slim` | < 50 ms (test del kit) | conformance |
| **Medido:** `Slim` típico | 0,02 ms | benchmark |
| **Medido:** `Slim` con escritura de 1 MiB | 7,7 ms | benchmark |
| **Medido:** hook completo (proceso + slim + POST) | mediana 5,8 ms, máximo 7,5 ms | 20 ejecuciones reales |
| Concurrencia | una escritura a la vez (SQLite, `MaxOpenConns=1`); los hooks de Claude son asíncronos | store |

### 11.8 Privacidad [Implementado]
- **Se guarda:** metadatos (ver [AI_EVENT_SCHEMA.md](AI_EVENT_SCHEMA.md) §5), en la carpeta del usuario (0700), 30 días.
- **Se descarta en el hook:** contenido de archivos y de ediciones (solo queda su longitud), salidas de herramientas (lista blanca de 4 campos) y prompts más allá de 500 caracteres. Todo texto pasa por la redacción.
- **Rechazos:** solo proveedor, motivo, nombre del evento y tamaño; nunca el payload.
- **Aislamiento:** cada sesión pertenece a un proveedor (clave con espacio de nombres) y a un proyecto (raíz Git). Los datos no se mezclan entre proveedores (test `TestProvidersDoNotCollide`).
- **Filtro por proveedor en la UI:** implementado.
- **Pendiente:** no hay aislamiento entre proyectos para quien abre la UI. Todo el que accede ve todos los proyectos (mismo usuario o `--lan` con código). Un filtro por proyecto para el acceso `--lan` queda como propuesta.

### 11.9 MCP como interfaz adicional [Propuesta]
- **Para capturar eventos, no:** a una herramienta MCP la invoca el **modelo**, así que gasta tokens y depende de que el modelo decida usarla. Los hooks son deterministas y no cuestan tokens. MCP no reemplaza a los hooks.
- **Como interfaz de consulta, sí:** Huddle podría exponer un servidor MCP de **solo lectura**, local y opcional (por ejemplo, "estado de mis agentes", "qué archivos tocó otro agente"), para que un agente consulte a Huddle cuando el usuario lo pida. Eso consume tokens del agente que pregunta, por decisión del usuario, nunca para supervisar.
- **Requisitos antes de implementarlo:** auditoría propia, transporte solo local, nada de capacidades de control y desactivado por defecto.

### 11.10 Pruebas contractuales [Implementado]
`internal/providers/conformance` (12 pruebas) corre sobre cada adaptador:
- declaración válida;
- payloads reales normalizan a eventos válidos;
- eventos desconocidos → `unknown`;
- sin sesión → `ErrNoSession`;
- campos opcionales ausentes;
- payloads de otros proveedores rechazados;
- los propios nunca rechazados;
- `Slim` sin fugas de contenido ni secretos;
- `Slim` nunca devuelve la entrada cruda;
- presupuesto de latencia;
- 200 mutaciones por payload sin panic;
- ids determinísticos.

Además: `pipeline_test` (identificación, versiones, aislamiento, procedencia) y `store` (migración, deduplicación, colisiones, procedencia reportada, rechazos).

## 12. Riesgos y limitaciones actualizados

| Riesgo | Estado |
|---|---|
| `SessionStart`/`SessionEnd` de Codex por hooks v1 migrados se aceptan como Claude | Limitación conocida (11.2) |
| Duplicados sin id natural (`SessionStart` doble) visibles en el historial | Aceptado (ADR-11) |
| Formatos de proveedores no probados en sesiones reales (Codex, Gemini, Copilot) | Se verificarán al implementar cada adaptador |
| Cursor sin documentación primaria | Bloqueado hasta verificarlo |
| La UI muestra proveedor, identificación, capacidades y procedencia | Implementado (anexo del informe) |
| Validación real en Windows | Pendiente desde la etapa 1 |
