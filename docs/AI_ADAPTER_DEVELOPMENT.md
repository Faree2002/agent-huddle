# Cómo desarrollar un adaptador de proveedor (propuesta)

> **Estado: propuesta para revisión.** Las interfaces de abajo son el diseño objetivo de la etapa 2. Todavía no existen en el código.

## 1. Antes de escribir código

1. **Fuentes primarias.** Leé la documentación o el código oficial del proveedor y anotá en [AI_PROVIDER_COMPATIBILITY.md](AI_PROVIDER_COMPATIBILITY.md) qué eventos, campos y limitaciones tiene, con el enlace o el commit.
2. **Solo interfaces oficiales:** hooks, telemetría o APIs documentadas. **Prohibido:**
   - leer bases de datos o archivos internos de la aplicación que no estén documentados;
   - interceptar tráfico;
   - aplicar ingeniería inversa;
   - automatizar la interfaz gráfica;
   - cualquier cosa que viole los términos del proveedor.
3. **Captura real:** ejecutá una sesión real con un hook que solo registre lo que recibe, como se hizo con Claude Code en la etapa 1. **Anonimizá** el resultado (rutas, nombres, prompts) antes de guardarlo en `testdata/fixtures/<proveedor>/`.

## 2. Interfaz

```go
package core

type Adapter interface {
    // Identidad
    ID() ProviderID                 // "codex": minúsculas, estable, nunca cambia
    Info() ProviderInfo             // nombre visible, color/ícono de la UI, min_version, tested_versions

    // Qué puede hacer (declaración estática y honesta)
    Capabilities() CapabilitySet

    // En el proceso del hook (rápido, sin red, sin disco salvo el spool)
    Slim(raw []byte) ([]byte, error)          // descarta contenido, recorta, redacta
    Delivery() DeliveryMode                   // Post (hooks async) | SpoolFirst (hooks sync)

    // En el servidor
    Normalize(env Envelope) ([]Event, error)  // 0..n eventos canónicos; error solo si el payload es inválido
    CheckShape(payload map[string]any) error  // ¿este payload realmente viene de este proveedor?

    // Instalación (opcional: nil si el proveedor no se integra con hooks)
    Installer() Installer
}

type Installer interface {
    Detect() (Installed bool, Paths []string, err error) // ¿está la herramienta? ¿dónde está su config?
    Plan(exe string) (Plan, error)                       // qué cambiaría (para --dry-run)
    Apply(plan Plan) (Result, error)                     // backup + escritura atómica (motor común)
    Remove() (Result, error)                             // solo las entradas marcadas por Huddle
    Status() (InstallStatus, error)                      // instalado / incompleto / requiere aprobación del usuario
}
```

El **registro** es explícito y está en un solo lugar:

```go
// internal/providers/registry.go
var adapters = []core.Adapter{
    claudecode.New(),
    // codex.New(),  ← agregar un proveedor = una línea aquí + su paquete
}
```

No hay carga dinámica de plugins (ver los motivos en [AI_AGNOSTIC_ARCHITECTURE.md](AI_AGNOSTIC_ARCHITECTURE.md)).

## 3. Capacidades

```go
type CapabilityState string // "available" | "partial" | "unavailable" | "unsupported" | "requires_config"

type Capability struct {
    State  CapabilityState
    Note   string // obligatorio si State != available: QUÉ falta y POR QUÉ
    Source string // URL o commit donde se verificó
}

// Claves definidas por el núcleo (el adaptador no inventa claves nuevas):
// observe.sessions, observe.turns, observe.tools, observe.tool_failures, observe.errors,
// observe.permissions, observe.questions, observe.subagents, observe.agent_parent,
// observe.messages, observe.tasks, observe.liveness, observe.timestamps,
// control.approve, control.deny, control.pause, control.interrupt, control.message
```

Reglas:

- Toda capacidad de `control.*` empieza como **`unavailable`** hasta que exista la implementación **y** su auditoría de seguridad, aunque el proveedor la soporte.
- `requires_config` se usa cuando el usuario debe hacer algo que Huddle **no** puede ni debe hacer por él. Ejemplo: aprobar el hook en Codex (`/hooks`) o confiar en un proyecto en Gemini CLI.
- Una capacidad `partial` explica el límite en `Note`. Ejemplo: "fallos de herramienta derivados de `tool_response`, formato no garantizado".

## 4. Reglas de `Normalize`

1. **Nunca inventes eventos.** Si el proveedor no informa subagentes, no generes `agent.started`.
2. Si un evento no tiene equivalente canónico, devolvé `unknown` con `provider_event` original. No devuelvas error.
3. Las relaciones padre→hijo llevan su `parent_confidence` real:
   - `reported`: el proveedor manda el campo (por ejemplo, Copilot `parentAgentId`);
   - `confirmed`: correlación verificable (por ejemplo, Claude `tool_response.agentId`);
   - `inferred`: heurística; la UI la dibuja punteada.
4. `timestamp_source = "provider"` solo si el payload trae la hora. Si no, `"hook"` (inicio del proceso del hook).
5. **No calcules `project_id`.** Lo hace el núcleo a partir de `cwd`, con la misma lógica para todos.
6. Nada de E/S en `Normalize`: es una función pura sobre el sobre. Eso la hace testeable y segura.

## 5. Reglas de `Slim` (proceso del hook)

- Corre **antes** de que el evento llegue a la red o al disco. Tiene que:
  - reemplazar contenidos por su longitud (`content`, `old_string`, `new_string` y los equivalentes del proveedor);
  - quedarse solo con una lista blanca de campos de las respuestas de herramientas;
  - aplicar la redacción de secretos común (`ingest.Redact`);
  - respetar los límites de tamaño.
- No puede ejecutar comandos, abrir conexiones, ni leer archivos del proyecto o del transcript.
- Presupuesto: **< 50 ms** por evento, incluido el arranque del proceso. Para hooks síncronos se usa `SpoolFirst`.

## 6. Instalación

- Escribe **solo** en los archivos de configuración documentados por el proveedor.
- Usa el motor común: backup con fecha, escritura atómica, idempotencia, conserva enlaces simbólicos, aborta sin cambios si el JSON o TOML es inválido.
- La entrada lleva siempre `--provider <id> --agent-huddle`. `Remove()` borra **solo** entradas con esa marca.
- Si el proveedor exige que el usuario apruebe los hooks (Codex, Gemini CLI), el instalador **lo informa** y `Status()` devuelve `requires_config`. **Nunca** escribe el hash de confianza ni aprueba nada en nombre del usuario.
- Comandos: forma exec si el proveedor la soporta. Si solo acepta un comando de texto, comillar la ruta con la regla de la shell correspondiente, con tests de rutas con espacios y caracteres especiales.

## 7. Pruebas obligatorias (kit de conformidad)

`internal/providers/conformance` corre la misma batería sobre cada adaptador:

| Prueba | Qué verifica |
|---|---|
| Fixtures reales | Cada evento capturado se normaliza al tipo y los campos esperados (archivo `expected.json` por fixture). |
| Evento desconocido | Produce `unknown`, sin error ni panic. |
| Campos opcionales ausentes | Todos los opcionales en `null` no rompen nada. |
| Payload inválido o enorme | Error controlado; se respeta el límite de 16 MB; `Slim` nunca devuelve el payload crudo. |
| Fuga de contenido | Contenido y secretos sintéticos no aparecen en la salida de `Slim` ni de `Normalize`. |
| Atribución | Un payload de **otro** proveedor falla en `CheckShape`. |
| Duplicados | El mismo evento ingerido dos veces genera un único `event_id`. |
| Sesiones concurrentes | Eventos intercalados de N sesiones dan N sesiones correctas. |
| Desorden | Eventos asíncronos fuera de orden no hacen retroceder el estado. |
| Versiones | Los fixtures de cada versión probada siguen pasando. |
| Capacidades | Toda capacidad no `available` tiene `Note` y `Source`; ningún `control.*` está `available` sin su test de auditoría. |
| Rendimiento | `Slim` tarda < 50 ms en el fixture más grande. |
| Error de conexión | Con el servidor caído, el evento termina en el spool y se ingiere después como `deferred`. |

## 8. Checklist de un PR de adaptador

- [ ] Fila nueva en la matriz de compatibilidad con fuentes y nivel de verificación.
- [ ] Fixtures reales anonimizados más sus resultados esperados.
- [ ] El kit de conformidad pasa.
- [ ] Instalador con `--dry-run` y desinstalación probada.
- [ ] Revisión de la sección de adaptadores de [AI_SECURITY.md](AI_SECURITY.md).
- [ ] Sin dependencias nuevas, salvo justificación explícita.
