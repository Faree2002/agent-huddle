# Agent Huddle: contexto para Claude Code

Consola local (Go, un solo ejecutable, Windows primero) que supervisa agentes de IA de programación en tiempo real **sin gastar tokens extra**: escucha los hooks de Claude Code, aplica reglas locales y muestra el estado en una app de escritorio (WebView2 + bandeja) y en el celular por la red local. Autor: Fabricio Pereira. Licencia MIT.

Hablá en español rioplatense (vos), con frases cortas y sin jerga innecesaria.

## Principios que no se negocian

- Cero tokens adicionales: nada de hooks `prompt`/`agent`, nada de llamar a modelos.
- No alterar a Claude: hooks asíncronos, sin salida, siempre `exit 0`.
- Distinguir dato **confirmado / informado / inferido** en todo lo que se muestra.
- No simular capacidades. Las funciones de control (aprobar, denegar, pausar, interrumpir, mensajes) siguen **desactivadas** (`ControlEnabled=false`) hasta una auditoría propia.
- Solo metadatos; el contenido de archivos y las salidas se descartan en el hook. Retención 30 días.
- La ingesta solo acepta loopback con token. El modo `--lan` pide código.

## Reglas de trabajo

- No cambiar la visibilidad del repo, no reescribir historial, no borrar ramas ni datos sin autorización expresa.
- No inventar resultados de pruebas: si algo no se pudo probar, decirlo.
- Pedir confirmación antes de tocar `~/.claude/settings.json` real o credenciales.
- No publicar datos personales en servicios externos.
- Antes de subir: `gofmt`, `go vet ./...`, `GOOS=windows go vet ./...`, `go test -race ./...`.

## Mapa del código

- `cmd/huddle`: CLI (`hook`, `serve`, `app`, `setup`, `uninstall`, `install-hooks`, `update`, `status`). `app_windows.go` = app WebView2 + bandeja; `update*.go` = actualizaciones.
- `internal/core`: eventos canónicos, procedencia, identidad, capacidades, interfaz `Adapter`.
- `internal/pipeline`: sobres v1/v2, identificación de proveedor, validación, rechazos.
- `internal/providers`: registro; `claudecode` (adaptador); `conformance` (kit que todo adaptador debe pasar).
- `internal/sanitize` (redacción), `internal/store` (SQLite, esquema v2), `internal/server` (HTTP, SSE, LAN, estáticos con gzip/ETag), `internal/setup`, `internal/update`, `internal/proc` (procesos perdidos, «Ir a la sesión»).
- `web/`: interfaz sin build (HTML/CSS/JS embebidos), textos en `web/i18n/es.json`.
- `installer/agent-huddle.nsi`: Setup.exe (NSIS). `scripts/build-release.sh` arma zip + Setup + SHA256SUMS.
- Docs: `README.md`, `README.en.md`, `CHANGELOG.md`, `docs/GUIA.md`, `docs/ARQUITECTURA.md`, `docs/ADR.md`, `docs/ETAPAS.md`, `docs/AI_*.md`, `SECURITY.md`.

## Releases

- Workflow `release.yml`: al subir un tag `vX.Y.Z` (o «Run workflow» indicando el tag) compila, corre los tests y publica zip + `AgentHuddle-Setup-X.Y.Z.exe` + `SHA256SUMS.txt`. Las versiones con sufijo (`-rc1`) salen como prerelease.
- Publicadas: `v0.5.0-rc1`, `v0.5.0-rc2` (prereleases) y `v0.5.0` (final, 2026-11-29).
- Probado en Windows 11 real: Setup rc2 y 0.5.0 por encima (conserva datos y hooks), app, bandeja, «Ir a la sesión». `govulncheck` sin hallazgos.
- La actualización automática entró después de la rc2: se prueba recién con una versión mayor a 0.5.0.

## Pendiente

Plan completo en `docs/AUDITORIA_PROFESIONALIZACION.md` (roadmap por etapas con criterios de aceptación).

1. Etapa 0 (repo público): borrar la rama `descargas` y las ramas ya integradas, decidir la autoría de los commits (30 de 35 figuran como `noreply@anthropic.com`), activar *Private vulnerability reporting*, pasar el repo a público (lo decide el autor) y publicar el post.
2. Revisar los PRs de Dependabot (actions checkout 7, setup-go 7, upload-artifact 7).
3. Probar la actualización automática y el celular por Wi-Fi.
4. Etapas 1 a 6 de la auditoría, en orden.
