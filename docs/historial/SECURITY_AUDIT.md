# Auditoría de seguridad — Agent Huddle

| | |
|---|---|
| Fecha | 2026-11-25 |
| Alcance | Rama `main` (4 commits), rama remota `descargas` (1 commit) y rama `auditoria-seguridad` con las correcciones. Código, dependencias, configuración, documentación, archivos ocultos, artefactos e historial completo. |
| Versión auditada | 0.2.0 → 0.3.0 (con correcciones) |
| Resultado | **APTO CON OBSERVACIONES**: ver la sección 10 |

> Las correcciones están en la rama local `auditoria-seguridad`. **No se hizo push**, no se cambió la visibilidad del repositorio y no se reescribió el historial.

## 1. Resumen ejecutivo

- **No se encontraron credenciales reales** en el código actual ni en el historial (5 commits, ambas ramas).
- Las 3 alertas de `gitleaks` son **claves falsas** de los tests de redacción. Están verificadas y documentadas en `.gitleaksignore`.
- **No se encontraron datos personales** (nombre de usuario, email personal, rutas de tu PC) en ningún archivo ni commit.
- Se corrigieron **2 problemas de severidad media** y **4 de severidad baja**:
  - el hook podía dejar en disco fragmentos de contenido de archivos sin redactar;
  - no existía retención de datos.
- Quedan **2 riesgos medios aceptados y documentados**, propios del diseño: otros usuarios de la misma PC pueden leer la interfaz local, y el modo `--lan` es HTTP sin cifrar.
- **No se pudo ejecutar `govulncheck`**, porque la red de este entorno bloquea `vuln.go.dev`. Es un paso obligatorio antes de publicar.
- Antes de publicar falta además elegir la **licencia** y decidir qué hacer con la rama `descargas`.

## 2. Arquitectura y superficie de ataque

```
Claude Code ─(hook exec, async)─► huddle hook ─(HTTP 127.0.0.1 + token)─► huddle serve ─► SQLite
                                      └─ spool (archivos JSON, carpeta 0700)  ──┘          │
Navegador local ◄──────────────────────── HTTP 127.0.0.1 (UI + SSE) ─────────────────────┤
Celular (opcional --lan) ◄──────────── HTTP IP privada + cookie de sesión ───────────────┘
```

| # | Superficie | Quién puede alcanzarla | Controles |
|---|---|---|---|
| S1 | `huddle hook` (lo ejecuta Claude Code en cada evento) | Claude Code / tu usuario | Forma exec (sin shell), stdin limitado a 16 MB, `recover`, siempre `exit 0`, sin salida |
| S2 | `POST /api/ingest` | Procesos locales | Solo loopback, token de 256 bits (comparación en tiempo constante), bloqueado desde la red aunque se use `--lan` |
| S3 | UI y API de lectura (`/api/snapshot`, `/api/events`, `/api/stream`) | Procesos y navegadores locales | Validación de `Host` (DNS rebinding), sin CORS, CSP `default-src 'self'`, `X-Frame-Options: DENY`, `nosniff` |
| S4 | `POST /api/agents/label` | Navegador local | `Origin` igual al `Host`, `Content-Type: application/json` (evita CSRF simple), longitudes acotadas |
| S5 | Modo `--lan` (`/login`, `/api/login`, todo lo anterior) | Dispositivos de la red privada | Solo IP privadas o de enlace local, código de 8 caracteres (~40 bits), bloqueo por dispositivo y global, cookie HMAC `HttpOnly` + `SameSite=Strict` |
| S6 | `install-hooks` / `uninstall-hooks` | Tu usuario | Backup, escritura atómica, JSON inválido → no toca nada, idempotente, solo quita entradas marcadas |
| S7 | Ejecución de `git` en carpetas de proyectos | Datos que llegan por S2 | Sin shell, argumentos fijos, timeout 3 s, `core.fsmonitor=false`, sin locks opcionales ni prompts |
| S8 | Datos en disco (`huddle.db`, `spool/`, `token`, `lan-*`) | Tu usuario | Carpeta 0700, archivos sensibles 0600, solo metadatos, retención |

**Comunicación con Claude Code (punto 10 del pedido).** En modo observación, Huddle **no envía nada** a Claude: el hook no produce salida, así que no puede inyectar contexto ni decisiones. Los mensajes entre agentes (`SendMessage`) solo se registran como metadatos. El riesgo crecerá en la etapa 3 (aprobaciones), cuando Huddle sí responda a Claude. Ese diseño tendrá que auditarse aparte.

## 3 y 4. Vulnerabilidades encontradas y nivel de riesgo

No se encontraron vulnerabilidades **críticas** ni **altas**.

| ID | Riesgo | Hallazgo | Estado |
|---|---|---|---|
| V1 | **Medio** | El hook reenviaba hasta 4000 caracteres por campo de `tool_input` (incluido el **contenido completo** de `Write` y `Edit`) y textos cortos de `tool_response` (p. ej. `stdout`) **sin redactar**. El servidor guardaba solo metadatos, pero con Huddle cerrado ese contenido quedaba **en disco** en `spool/`. Si el archivo era inválido, quedaba para siempre en `spool/bad/`. | Corregido |
| V2 | **Medio** | Sin retención: eventos con rutas, comandos y fragmentos de prompts se acumulaban sin límite (minimización de datos, uso de disco). | Corregido |
| V3 | Bajo | `--lan` bloqueaba solo por dirección IP: un atacante en la red que rotara direcciones podía seguir probando códigos. | Corregido |
| V4 | Bajo | `git rev-parse` se ejecutaba en carpetas que vienen del evento, sin desactivar `fsmonitor` ni los locks opcionales. | Endurecido |
| V5 | Bajo | `install-hooks` reemplazaba un `settings.json` que fuera enlace simbólico por un archivo común (rompía configuraciones de dotfiles). | Corregido |
| V6 | Bajo | Con un `config.json` inválido, el hook descartaba eventos en silencio. Si fallaba la serialización, reenviaba el payload crudo. | Corregido |
| V7 | Info | Claves falsas en los tests disparan escáneres de secretos (ruido para quien audite el repo público). | Corregido |
| V8 | Info | El fixture de pruebas contenía rutas del contenedor donde se capturó (`/tmp/claude-0/…`, `/root/…`). No hay datos personales. | Anonimizado |
| V9 | Info | `modernc.org/sqlite` v1.62.0 tenía una versión nueva (v1.63.0). No se verificó si había vulnerabilidades (ver P7). | Actualizado |
| P1 | **Medio** | Otros **usuarios del sistema operativo** en la misma PC pueden leer la UI en `127.0.0.1` sin login (metadatos: rutas, comandos recortados y redactados, inicios de prompts). | Pendiente, documentado |
| P2 | **Medio** | `--lan` usa **HTTP sin cifrar**: en un Wi-Fi compartido, otra persona puede ver el tráfico y reutilizar la cookie. | Pendiente, documentado |
| P3 | Bajo | La redacción de secretos es por patrones: un formato desconocido puede quedar guardado (recortado). | Aceptado, documentado |
| P4 | Bajo | En Linux y macOS, `huddle.db` y sus archivos WAL se crean con permisos 0644. Los protege la carpeta 0700. En Windows heredan la ACL privada de `%LOCALAPPDATA%`. | Aceptado |
| P5 | Bajo | Claude Code ejecuta `huddle.exe` en cada evento: si está en una carpeta modificable por terceros, sirve como vector de persistencia. Malware que ya corre con tu usuario queda fuera del modelo. | Documentado en el README |
| P6 | Bajo | Si el sistema operativo reutiliza un PID, una sesión muerta puede seguir apareciendo "viva" (problema de integridad, no de confidencialidad). | Aceptado |
| P7 | Info | `govulncheck` no se pudo ejecutar: la red de este entorno bloquea `vuln.go.dev`. | **Pendiente, obligatorio** |
| P8 | Info | El ejecutable no está firmado (Windows SmartScreen avisa). | Pendiente |

Verificados **sin hallazgos**:
- **Inyección SQL**: todas las consultas son parametrizadas; las partes concatenadas son constantes.
- **XSS**: la UI inserta texto solo con `textContent`; el login escapa su único texto variable.
- **Ejecución de comandos**: no hay shell en ninguna ruta; `git` y `rundll32` reciben argumentos fijos.
- **Deserialización**: solo JSON con tamaños acotados.
- **Logs**: no incluyen tokens, códigos ni contenido. Registran el prefijo del ID de sesión, el PID y la IP de los intentos de login. El código `--lan` se muestra en la consola a propósito, para el usuario.
- **Mecanismos de instalación o actualización**: no hay scripts ni actualizaciones automáticas.
- **GitHub Actions**: no existen workflows, así que no hay riesgo de cadena de suministro por Actions.
- **Archivos ocultos**: `.gitignore` y `.gitleaksignore` (nuevo); no hay `.env` ni configuración privada.

## 5. Evidencias (sin exponer secretos)

| Hallazgo | Evidencia |
|---|---|
| V1 | `internal/hookcli/hook.go`, versión 0.2.0: `cutStrings(ti, 4000)` sin `Redact`, y `slimResponse` conservaba cualquier string ≤ 200 caracteres. Reproducido compilando `main` (0.2.0), con el servidor apagado y un evento `Write` con `content` y `stdout` sintéticos: **ambos aparecían** en `spool/*.json`. Con 0.3.0, ninguno de los dos. |
| V3 | `lan.go`, versión 0.2.0: `fails map[ip]`, sin contador global. |
| Historial | `gitleaks git --log-opts=--all` → 3 hallazgos, todos en `internal/ingest/ingest_test.go` del commit `2e31766`: reglas `aws-access-token` (×2) y `curl-auth-header`. Las cadenas son de relleno (`ABCDEFGH…`, `abcdefgh…`). |
| Datos personales | Búsqueda en **todos** los blobs del historial (45, ambas ramas) de nombre de usuario, email personal, `C:\Users\…`, `OneDrive` y rutas del entorno → 0 coincidencias personales. |

## 6. Correcciones realizadas

| ID | Cambio | Archivos | Qué resuelve |
|---|---|---|---|
| V1 | El hook reemplaza `content`, `old_string`, `new_string` (y equivalentes) por su **longitud**, aplica `Redact` a todo texto antes de enviarlo o guardarlo, y conserva de `tool_response` solo `agentId`, `status`, `isAsync` e `interrupted`. | `internal/hookcli/hook.go`, `internal/ingest/ingest.go` (hoy `internal/providers/claudecode`) | El contenido de archivos y las salidas nunca salen del proceso del hook, ni siquiera al spool. La funcionalidad no cambia: la UI ya mostraba solo `content_len`. |
| V2 | `Store.Prune` borra eventos, solicitudes y sesiones cerradas más viejos que `retention_days` (30 por defecto, configurable). Las sesiones vivas no se tocan. Se ejecuta al iniciar y cada 6 h; también limpia `spool/bad/`. | `internal/store/queries.go`, `internal/server/server.go`, `internal/config/config.go` | Minimización de datos (decisión de retención de 30 días ya aprobada). |
| V3 | Límite global de 30 fallos en 15 minutos, además del bloqueo por dispositivo. El acceso local no se ve afectado. | `internal/server/lan.go` | Impide la fuerza bruta distribuida en la red local. |
| V4 | `git -c core.fsmonitor=false -c core.untrackedCache=false`, con `GIT_OPTIONAL_LOCKS=0` y `GIT_TERMINAL_PROMPT=0`. | `internal/projects/projects.go` | Ejecución de solo lectura y no interactiva en carpetas de proyectos. |
| V5 | `EvalSymlinks` antes de editar. | `internal/install/install.go` | Se conserva el enlace simbólico. |
| V6 | Configuración por defecto si `config.json` es inválido; marcador en lugar del payload crudo. | `internal/hookcli/hook.go` | No se pierden eventos ni se filtra contenido sin procesar. |
| V7 | Las claves falsas se arman en tiempo de ejecución; `.gitleaksignore` documenta los 3 falsos positivos históricos. | `internal/ingest/ingest_test.go`, `.gitleaksignore` | Escaneos limpios sin ocultar hallazgos reales. |
| V8 | Rutas anonimizadas (`/work/…`, `/home/dev/…`). | `testdata/fixtures/session_subagent.jsonl` | Fixture neutro. |
| V9 | `modernc.org/sqlite` v1.63.0. | `go.mod`, `go.sum` | Dependencia al día. |

Tests nuevos: `TestSlimNeverForwardsContentOrSecrets`, `TestPruneKeepsLiveSessions`, `TestLANGlobalLockout`, `TestSymlinkedSettingsSurvive` y `TestWorktreesGroupedWithMainRepo` (Git real, ruta con espacios). Ninguna funcionalidad se eliminó ni se desactivó.

## 7. Problemas pendientes

| ID | Acción recomendada | Requiere |
|---|---|---|
| P7 | Ejecutar `govulncheck ./...` en tu PC o en CI antes de publicar. | Red con acceso a `vuln.go.dev` |
| — | Elegir la **licencia** (`LICENSE`). | Tu decisión |
| — | Decidir sobre la rama remota `descargas` (ver la sección 9). | Tu autorización |
| — | Habilitar *Private vulnerability reporting* en GitHub (lo menciona `SECURITY.md`). | Configuración del repositorio |
| P1 | Etapa futura: token de UI también en modo local, o login opcional. | Diseño |
| P2 | Etapa futura: TLS en `--lan` (certificado local) o acceso por Remote Control. | Diseño |
| P8 | Firmar el ejecutable o publicar sumas SHA-256 en Releases. | Certificado o proceso de release |
| — | Validación manual en Windows (pendiente desde la etapa 1). | Tu PC |

## 8. Resultado de las pruebas

Todas ejecutadas en este entorno (Linux x86-64, Go 1.26.0) sobre un **clon limpio** de la rama `auditoria-seguridad`.

| Prueba | Resultado |
|---|---|
| Compilación Linux y Windows (`-trimpath`) | ✅ OK. `vcs.modified=false` |
| `go test ./...` (6 paquetes) | ✅ OK |
| `go test -race ./...` | ✅ OK, sin carreras |
| `go vet` (Linux y `GOOS=windows`) | ✅ Sin hallazgos |
| `staticcheck` (Linux y `GOOS=windows`) | ✅ Sin hallazgos |
| `gitleaks` en el historial completo (`--all`) | ⚠️ 3 falsos positivos verificados → ✅ 0 con `.gitleaksignore` |
| `gitleaks` en el árbol actual y en el binario | ✅ Sin hallazgos |
| `govulncheck` | ❌ **No ejecutado**: `vuln.go.dev` bloqueado por la red del entorno |
| Dependencias desactualizadas (`go list -m -u`) | ✅ Directas al día (`x/sys` v0.50.0, `sqlite` v1.63.0). `modernc.org/libc` queda en la versión que fija `sqlite`. |
| Instalación desde cero: build → `install-hooks` → idempotencia → `serve` → evento → `uninstall-hooks` | ✅ `settings.json` restaurado idéntico al original |
| Secreto sintético con servidor encendido | ✅ No aparece en `huddle.db` |
| Secreto sintético con servidor apagado (spool) | ✅ No aparece en `spool/` |
| Permisos (Linux) | ✅ Carpeta y `spool` 0700, `token` 0600. `huddle.db` 0644 (P4) |
| Artefacto: rutas locales o secretos dentro del exe | ✅ 0 rutas del entorno; solo embebe `web/` |
| Ejecución real en Windows | ❌ No disponible en este entorno |

## 9. Riesgos del historial Git

| Elemento | Hallazgo | ¿Requiere acción? |
|---|---|---|
| Credenciales | Ninguna real. Solo las claves falsas del commit `2e31766`. | No hace falta revocar nada. No hace falta limpiar el historial. |
| Datos personales | Ninguno en archivos. | No |
| Fixture del commit `2e31766` | Rutas del contenedor de pruebas (sin datos personales). | No |
| Autoría | Los 5 commits figuran como `Agent Huddle Dev <noreply@anthropic.com>`, un email que no es tuyo. En GitHub no aparecen asociados a tu cuenta. | Opcional: reescribir la autoría (requiere tu autorización y force-push). Los commits futuros pueden usar tu email *noreply* de GitHub. |
| Mensajes de commit | Incluyen la línea `Claude-Session: https://claude.ai/code/session_…`. No es un secreto: el enlace solo lo puede abrir el dueño de la cuenta, pero revela que existe esa sesión. | Opcional: eliminarla requiere reescribir el historial (tu autorización). |
| Rama remota `descargas` | Contiene `huddle.exe` 0.2.0 y un zip, compilados desde un árbol con cambios sin commitear (`vcs.modified=true`): **no son reproducibles** ni están firmados. Al hacer público el repo, cualquiera podría descargarlos. | **Recomendado**: borrar la rama antes de publicar y distribuir por Releases desde un tag (requiere tu autorización). |

**No se reescribió ningún commit.**

## 10. Checklist de publicación pública

- [x] Sin credenciales reales en el código ni en el historial.
- [x] Sin datos personales en archivos.
- [x] `.gitignore` excluye la base de datos, el token, los códigos, el spool, los binarios y los `.env`.
- [x] README con requisitos, compatibilidad, instalación reproducible, datos y privacidad.
- [x] `SECURITY.md`, `CONTRIBUTING.md`, `config.example.json`.
- [x] Tests, vet, staticcheck y gitleaks en verde.
- [x] `LICENSE` MIT agregada (2026-11-26).
- [ ] **Ejecutar `govulncheck ./...`** fuera de este entorno y adjuntar el resultado.
- [x] `auditoria-seguridad` unida a `main` y publicada (2026-11-26, autorizado).
- [ ] **Borrar la rama `descargas`**: autorizado, pero el entorno de la sesión bloquea el borrado de ramas (HTTP 403); hay que hacerlo desde GitHub.
- [ ] Habilitar *Private vulnerability reporting* y, opcionalmente, *secret scanning* y *push protection* en GitHub.
- [ ] (Opcional) Corregir la autoría y los mensajes de commit reescribiendo el historial.
- [ ] (Recomendado) Validar en Windows real.
