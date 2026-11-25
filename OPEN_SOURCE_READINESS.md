# Preparación para código abierto — Agent Huddle

Evaluación de qué falta para publicar el repositorio y recibir contribuciones externas. Complementa [SECURITY_AUDIT.md](SECURITY_AUDIT.md).

## Estado general

| Área | Estado | Comentario |
|---|---|---|
| Seguridad del contenido | ✅ Listo | Sin secretos ni datos personales en código ni historial. |
| Licencia | ❌ **Falta** | Sin `LICENSE`, el código es visible pero **nadie puede usarlo, modificarlo ni contribuir legalmente**. |
| README | ✅ Listo | Qué hace hoy (sin prometer etapas futuras), requisitos, compatibilidad, instalación, configuración y privacidad. |
| SECURITY.md | ⚠️ Casi | Falta habilitar *Private vulnerability reporting* en GitHub. |
| CONTRIBUTING.md | ✅ Listo | Principios, entorno, estructura y reglas para fixtures, interfaz y dependencias. |
| Configuración de ejemplo | ✅ Listo | `config.example.json` sin credenciales. Los secretos se generan solos en la carpeta de datos. |
| Instalación reproducible | ✅ Desde el código | `go build` desde un clon limpio, verificado. No hay binarios oficiales todavía. |
| Tests | ✅ Listo | 6 paquetes, race detector incluido. Un fixture de una sesión real anonimizada. |
| Integración continua (CI) | ❌ Falta | Sin CI, los PR externos no se prueban automáticamente. |
| Releases / binarios | ❌ Falta | Solo existe la rama `descargas`, que no es reproducible. |
| Compatibilidad con Windows | ⚠️ Sin validar | Compila para Windows; falta la prueba real. |
| Idioma | ⚠️ Decidir | Documentación y UI en español: limita colaboradores, pero es coherente con el proyecto. La UI ya admite otros idiomas (i18n). |
| Plantillas de issues y PR | ❌ Falta | Recomendado, no bloqueante. |
| Código de conducta | ❌ Falta | Recomendado, no bloqueante. |

## Bloqueantes (antes de cambiar la visibilidad)

1. **Licencia.** Tenés que elegirla vos. Opciones habituales para una herramienta así:
   - **MIT** o **Apache-2.0**: permisivas, máxima adopción. Apache-2.0 agrega una concesión explícita de patentes.
   - **GPL-3.0**: los derivados tienen que publicar su código.
   - **AGPL-3.0**: lo mismo, incluso si se ofrece como servicio.

   Las dependencias que se compilan en el binario tienen licencias **BSD** (`modernc.org/*`, `golang.org/x/sys`, `google/uuid`, `bigfft`) y **MIT** (`go-humanize`), verificadas en sus archivos `LICENSE`. Son compatibles con cualquiera de esas opciones. Si se distribuyen binarios, conviene incluir sus avisos de licencia.
2. **`govulncheck ./...`** en una red con acceso a `vuln.go.dev`.
3. **Unir la rama `auditoria-seguridad` a `main`** (push con tu autorización).
4. **Rama `descargas`**: borrarla o reemplazarla por un Release reproducible.

## Recomendado para recibir contribuciones

| Ítem | Propuesta |
|---|---|
| CI | Workflow de GitHub Actions con `permissions: contents: read`, acciones fijadas por **SHA**, y los pasos `go vet`, `go test -race`, `staticcheck`, `govulncheck` y `gitleaks`, en Linux y Windows. Requiere que puedas crear workflows en el repo. |
| Releases | Tag `v0.3.0`, binario compilado con `-trimpath` desde el tag y `SHA256SUMS`. Opcionalmente, firma de código. |
| Configuración de GitHub | Private vulnerability reporting, secret scanning, push protection, Dependabot (`gomod`), protección de `main` (PR + CI en verde). |
| Plantillas | `.github/ISSUE_TEMPLATE/` (bug con versión de Huddle y de Claude Code, SO; propuesta) y `PULL_REQUEST_TEMPLATE.md` con el checklist de principios. |
| Código de conducta | Contributor Covenant u otro, a tu elección. |
| Etiquetas | `good first issue`. Candidatos: traducción al inglés de la UI (`web/i18n/en.json`) y tests de `internal/proc`. |
| Autoría | Commits futuros con tu email *noreply* de GitHub. Opcionalmente, reescribir los 5 existentes (requiere autorización). |

## Qué no hace falta

- **Variables de entorno secretas o `.env`**: el proyecto no usa ninguna. Token y códigos se generan localmente.
- **Scripts de instalación remota** (`curl | sh`): no existen, y no se recomienda agregarlos.
- **Servicios externos**: Huddle no se conecta a internet.

## Veredicto

**Apto con observaciones.** El contenido es seguro para publicarse. Para que sea un proyecto *open source* real y pueda recibir contribuciones, faltan la licencia, la integración de las correcciones a `main`, `govulncheck` y la decisión sobre `descargas`. CI y releases son lo siguiente en prioridad.
