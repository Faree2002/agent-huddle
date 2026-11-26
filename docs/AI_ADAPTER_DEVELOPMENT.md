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

## 2. Interfaz [Implementado: `internal/core/adapter.go`]

```go
type Adapter interface {
    Info() ProviderInfo              // id estable, nombre, insignia, color, estado, versiones probadas, docs
    Capabilities() CapabilitySet     // declaración estática y honesta (ver §3)
    Delivery() Delivery              // DeliveryPost (hooks async) | DeliverySpoolFirst (hooks sync)

    // En el proceso del hook: sin E/S; descarta contenido, recorta, redacta.
    Slim(raw []byte) ([]byte, error)

    // En el servidor:
    CheckShape(payload map[string]any) (Shape, string)                 // Match | Neutral | Mismatch + motivo
    Normalize(payload map[string]any, env Envelope) ([]Event, error)  // pura; ErrNoSession si no hay sesión
}
```

El núcleo, no el adaptador, fija `provider`, `identity`, `origin`, `received_at`, `schema_version`, la clave interna de sesión y los ids (`event_id`, `content_hash`). Un adaptador no puede hacerse pasar por otro.

**Instalación [Propuesta]:** hoy el motor de instalación (`internal/install`) es genérico (`InstallFor(path, exe, provider, events, dryRun)`), pero solo tiene configuración para Claude Code. Cada adaptador nuevo aportará sus archivos y eventos. La interfaz `Installer` descrita en versiones anteriores de este documento se implementará con el primer proveedor que la necesite (Codex usa `hooks.json` con otro formato).

Registro [Implementado]:

```go
// internal/providers/registry.go
var adapters = []core.Adapter{
    claudecode.New(),
    // codex.New(),  ← agregar un proveedor = una línea aquí + su paquete
}
```

`providers.Validate()` corre al iniciar `huddle serve`: un adaptador con una declaración inválida impide el arranque.

Ejemplo completo y real: `internal/providers/claudecode/`.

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

## 7. Pruebas obligatorias (kit de conformidad) [Implementado]

```go
func TestConformance(t *testing.T) {
    conformance.Run(t, conformance.Suite{
        Adapter:   New(),
        Valid:     realFixtures(t),            // payloads reales anonimizados
        Unknown:   []byte(`{"session_id":"s","hook_event_name":"FutureEvent"}`),
        NoSession: []byte(`{"hook_event_name":"Stop"}`),
        Foreign:   conformance.ForeignSamples, // Codex, Copilot y Gemini (forma oficial)
        ContentProbe: func(secret string) []byte { /* payload con contenido y secreto */ },
    })
}
```

El kit verifica:
- declaración válida;
- eventos válidos a partir de payloads reales;
- `unknown` para eventos desconocidos;
- `ErrNoSession` cuando falta la sesión;
- campos opcionales ausentes;
- rechazo de payloads de otros proveedores;
- nunca rechazar los propios;
- `Slim` sin fugas;
- `Slim` nunca devuelve la entrada cruda;
- latencia < 50 ms;
- 200 mutaciones por payload sin panic;
- ids determinísticos.

Pruebas del núcleo que todo adaptador hereda sin escribir nada:
- `pipeline` cubre versiones de sobre, proveedor desconocido y aislamiento ante panic;
- `store` cubre deduplicación, colisiones entre proveedores y migración.

## 8. Checklist de un PR de adaptador

- [ ] Fila nueva en la matriz de compatibilidad con fuentes y nivel de verificación.
- [ ] Fixtures reales anonimizados más sus resultados esperados.
- [ ] El kit de conformidad pasa.
- [ ] Instalador con `--dry-run` y desinstalación probada.
- [ ] Revisión de la sección de adaptadores de [AI_SECURITY.md](AI_SECURITY.md).
- [ ] Sin dependencias nuevas, salvo justificación explícita.
