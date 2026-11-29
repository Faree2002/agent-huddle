# Cómo contribuir

¡Gracias por tu interés! Antes de empezar algo grande, abrí un issue para conversarlo.

## Principios del proyecto (no negociables)

1. **Cero tokens adicionales.** Nada de llamadas a modelos para supervisar: ni hooks `prompt`/`agent`, ni resúmenes con IA, ni clasificación con IA.
2. **Procesamiento local y por reglas.**
3. **No alterar a Claude en modo observación**: los hooks son asíncronos, silenciosos y siempre terminan con `exit 0`.
4. **Hechos confirmados ≠ inferencias**: todo dato inferido se marca como tal en el modelo y en la interfaz.
5. **No simular capacidades** que Claude Code no ofrece de forma documentada.
6. **Solo metadatos**: nunca guardar contenido de archivos ni salidas de herramientas.

## Entorno

- Go 1.26+ (sin CGO).
- Git (lo usan los tests de `internal/projects`).

```bash
go vet ./...
go test ./...
GOOS=windows go vet ./...     # el código tiene partes específicas de Windows
```

Recomendado antes de enviar un cambio:

```bash
go install honnef.co/go/tools/cmd/staticcheck@latest && staticcheck ./...
go install golang.org/x/vuln/cmd/govulncheck@latest && govulncheck ./...
```

## Estructura

| Ruta | Contenido |
|---|---|
| `cmd/huddle/` | Comandos de línea (`serve`, `hook`, `install-hooks`, `status`…) |
| `internal/core/` | Modelo neutral: eventos canónicos, procedencia, capacidades, contrato de adaptadores |
| `internal/pipeline/` | Ingesta: versiones, identificación del proveedor, aislamiento, validación |
| `internal/providers/` | Registro y adaptadores (`claudecode/`) + kit de conformidad (`conformance/`) |
| `internal/sanitize/` | Redacción de secretos y descarte de contenido (común a todos) |
| `internal/hookcli/` | Forwarder que ejecuta cada herramienta de IA en cada evento |
| `internal/store/` | SQLite, máquina de estados, consultas, retención |
| `internal/server/` | HTTP, SSE, autenticación del modo `--lan` |
| `internal/install/` | Alta y baja de hooks en `settings.json` |
| `internal/projects/`, `internal/proc/` | Agrupación por Git y chequeo de procesos |
| `web/` | Interfaz embebida (sin build ni dependencias) |
| `testdata/fixtures/` | Eventos de Claude Code capturados y **anonimizados** |

## Agregar un proveedor de IA

Creá un paquete en `internal/providers/<id>/` que implemente `core.Adapter` (`internal/core/adapter.go`), hacé que pase `conformance.Run` (`internal/providers/conformance`) y agregá una línea al registro (`internal/providers/registry.go`). El núcleo no se modifica. Usá `internal/providers/claudecode` como ejemplo.

## Reglas para los cambios

- Agregá tests para toda regla de estado o de seguridad nueva.
- **Fixtures**: si capturás eventos reales, anonimizalos (rutas, nombres, prompts) y no incluyas secretos. Para tests de redacción, armá las claves falsas en tiempo de ejecución, como en `internal/sanitize/sanitize_test.go`, para no disparar escáneres de secretos.
- **Interfaz**: el texto de los agentes se inserta siempre con `textContent`, nunca con `innerHTML`. Todo texto visible va en `web/i18n/es.json`.
- **Dependencias nuevas**: solo si son imprescindibles, en Go puro y justificadas en el PR.
- No commitees `*.db`, `token`, `lan-code`, `spool/` ni binarios (ver `.gitignore`).

## Pull requests

Describí qué cambia, por qué y cómo lo probaste. Si tu cambio toca seguridad (ingesta, autenticación, hooks, datos guardados), explicá el impacto en el modelo de amenazas de [SECURITY.md](SECURITY.md).

## Licencia

Al contribuir aceptás que tu aporte se publique bajo la [licencia MIT](LICENSE) del proyecto.
