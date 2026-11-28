# Cambios

Formato basado en [Keep a Changelog](https://keepachangelog.com/es-ES/1.1.0/). Versiones según [SemVer](https://semver.org/lang/es/).

## [0.4.0] — sin publicar todavía

Primera versión pensada para publicarse en Releases.

### Agregado
- Etapa 1, observación: hooks asíncronos de Claude Code, SQLite local, estados por reglas, detección de procesos perdidos, spool cuando Huddle está cerrado.
- Vista para celular en la red local con código de acceso (`serve --lan`).
- Arquitectura multiproveedor: eventos canónicos, adaptadores, registro explícito de proveedores, capacidades por proveedor y kit de conformidad. Los hooks instalados antes siguen funcionando como *legacy*.
- Instalador `huddle setup` / `huddle uninstall`, `huddlew.exe` sin consola para los hooks, accesos directos en Windows, workflow de release e `install.ps1` de una línea.
- Panel «Necesita tu atención», paneles plegables y ajustes de interfaz guardados en `config.json`.
- Ícono propio («Huddle»): embebido en `huddle.exe` y `huddlew.exe`, favicon que se pone naranja cuando algo necesita atención, manifest para instalar la web en el celular.
- Los archivos estáticos y las respuestas JSON grandes se sirven comprimidos con gzip y con ETag.
- `THIRD_PARTY_NOTICES.txt` con las licencias de las dependencias en el zip de Windows.
- Dependabot para las acciones de GitHub y los módulos de Go.

### Cambiado
- Deduplicación solo para eventos con identificador natural (no colapsa fallos reales repetidos).
- El texto se recorta antes de redactar secretos, para que un prompt enorme no frene el hook.
- Mejor contraste de textos secundarios y etiquetas de proveedor (WCAG AA).
- Las filas y tarjetas clicables se pueden usar con teclado (Tab + Enter).
- Acciones de GitHub fijadas por hash; el workflow de release corre los tests con `-race` y permisos mínimos.
- `install.ps1` se niega a instalar si la versión no trae `SHA256SUMS.txt` (salvo `-SkipVerify`).
- Ruta del módulo: `github.com/Faree2002/agent-huddle`.
