# Auditoría de profesionalización — Agent Huddle 0.5.0

Fecha: 2026-11-29 · Base: `v0.5.0` (`2c8cff3`) · Alcance: código real, no la documentación.

Cómo se hizo:

- Tres revisiones de solo lectura en paralelo: actualizador, instalador y CI; arquitectura, base de datos y tests; seguridad, privacidad, UX y Windows.
- Verificación manual de los hallazgos críticos.
- Prueba real en Windows 11:
  - Instalación de la rc2 y actualización por encima a la 0.5.0.
  - Chequeos `gofmt`, `go vet`, `go test` y `govulncheck`.

Cada hallazgo cita `archivo:línea`. Donde algo no se pudo comprobar, se indica.

---

## 1. Estado real del repositorio

Es un proyecto chico y ordenado: un solo binario Go, sin CGO y con cuatro dependencias directas. Las decisiones de diseño están documentadas en ADR y se cumplen en el código:

- El núcleo no conoce a ningún proveedor.
- Los adaptadores están aislados con `recover`.
- No hay superficie de control: ningún endpoint aprueba, deniega ni pausa.
- No hay telemetría.

Las bases son sanas. Lo que falta para que sea un producto que un usuario sin conocimientos técnicos pueda instalar y mantener durante años se concentra en tres zonas:

1. **Confianza en las actualizaciones.** Se verifica la integridad pero no la autenticidad. La instalación es silenciosa, no hay rollback y no queda registro.
2. **Protección de los datos del usuario.** No hay backup antes de migrar ni detección de corrupción. El desinstalador borra todo sin preguntar.
3. **Diagnóstico.** La app de escritorio no escribe logs y no existe un comando `doctor`.

Resultados de la prueba real en Windows 11 (este equipo):

| Prueba | Resultado |
|---|---|
| `go vet`, `go test ./...` (nativo en Windows) | OK |
| `go test -race` en Windows | No probado: falta gcc. CI lo corre en Linux. |
| `govulncheck ./...` | Sin vulnerabilidades |
| Setup rc2 `/S` | Exit 0, registro en Aplicaciones, 19 hooks asíncronos, nada borrado de `settings.json` |
| Setup 0.5.0 sobre la rc2 | Exit 0, datos conservados (210 → 223 eventos), hooks sin duplicar |
| App, bandeja, «Ir a la sesión» | Probado por el autor: funciona |
| Actualización automática | **No probada:** entró en `a041f8e`, después de la rc2. Hace falta una versión mayor a 0.5.0 para probarla. |
| Celular por Wi-Fi | No probado en esta ronda |

---

## 2. Implementado y verificado

| Área | Evidencia |
|---|---|
| Hook que nunca molesta a Claude | Siempre `exit 0` (`cmd/huddle/main.go:80-82`). Usa `recover`, no escribe en stdout/stderr y limita stdin a 16 MB (`internal/hookcli/hook.go:30,54,68`). Se instala como `async:true` en forma exec (`internal/install/install.go:177-185`). |
| Sin parpadeo de consola | `huddlew.exe` se compila con `-H windowsgui` (`scripts/build-release.sh:14`). git y PowerShell corren con `CREATE_NO_WINDOW`. |
| Solo metadatos | `tool_response` se reduce a una allowlist y el contenido se reemplaza por su largo (`internal/sanitize/sanitize.go:12-61`). No hay columnas para el payload crudo. |
| Ingesta segura | Token de 32 bytes `crypto/rand` comparado en tiempo constante (`internal/server/server.go:145-149`). `/api/ingest` solo acepta loopback, incluso con `--lan` (`internal/server/lan.go:201-203`). |
| Anti DNS rebinding / CSRF | Validación de `Host` (`server.go:115-136`). `Origin` y `Content-Type` en los POST. CSP estricta y `X-Frame-Options: DENY` (`server.go:103-107`). |
| Sin XSS en la UI | Sin `innerHTML`: todo pasa por `textContent` (`web/app.js:23-35`). |
| Control desactivado de verdad | No existen endpoints de control (`server.go:72-84`). El registro rechaza adaptadores que declaren `control.*` (`internal/core/adapter.go:179`). |
| Migraciones transaccionales | `user_version` y migración v1→v2 dentro de una transacción (`internal/store/store.go:77-111`). Test con datos reales (`migration_test.go:13-83`). Rechaza una base más nueva (`store.go:84-86`). |
| SQLite robusto | WAL, `busy_timeout(5000)`, deduplicación por `event_id` (`store.go:56,152`). |
| Spool si el servidor no está | Escritura atómica tmp+rename (`hook.go:128-133`). Drenado cada 1 s. Los JSON inválidos van a `spool/bad`. |
| SSE acotado | Buffer de 256 por suscriptor; los lentos se cortan (`server.go:576-610`). |
| Instalador por usuario | `RequestExecutionLevel user`. Instala en `%LOCALAPPDATA%\Programs\AgentHuddle`. Escribe solo en HKCU (`installer/agent-huddle.nsi:15,40,197-219`). |
| Actualización por encima | Reusa la carpeta del registro y conserva las opciones LAN y escritorio (`nsi:41,91-100`). Verificado en esta PC. |
| Datos separados del programa | Datos en `%LOCALAPPDATA%\AgentHuddle`, programa en `...\Programs\AgentHuddle` (`internal/config/config.go:44-51`). |
| Detección de versiones | GitHub Releases. Comparación con orden de prerelease (`rc1 < rc2 < rc10 < final`), con test (`internal/update/update_test.go:18`). |
| SHA-256 de la descarga | Hash en streaming. Sin `SHA256SUMS.txt` no se instala. Si el hash no coincide, se borra el archivo (`update.go:141,158-175,193`). |
| Limpieza de descargas | Al arrancar se borran `*.exe` y `.download-*` de la carpeta de updates (`update.go:60-70`). |
| WebView2 ausente | Se detecta y muestra un aviso; la bandeja sigue andando (`cmd/huddle/app_windows.go:222-229`). |
| Instancia única de la app | Mutex `Local\` y un evento para mostrar la ventana existente (`app_windows.go:52-68`). |
| CI | Linux y Windows, `go vet`, `-race` en Linux, `govulncheck` fijado, actions fijadas por SHA, `permissions: contents: read` (`.github/workflows/ci.yml`). |
| Dependabot | Semanal para actions y gomod. |

---

## 3. Parcialmente implementado

| Área | Qué hay | Qué falta |
|---|---|---|
| Canales Stable/Beta | Canal implícito: una versión estable ignora los tags con sufijo (`update.go:116`) | Elegir el canal. Respetar el flag `prerelease` de GitHub, que se lee (`update.go:89,119`) pero **no se usa**. |
| Desactivar actualizaciones | `"auto_update": false` en `config.json` (`config.go:31-36`) | Opción en la UI, posponer, aviso «hay una versión nueva». |
| Prevención de downgrade | El actualizador solo toma versiones mayores | El instalador no compara versiones: un Setup viejo ejecutado a mano baja de versión sin avisar. |
| Hooks tras actualizar | Cada instalación corre `install-hooks`, que refresca la ruta | **Bug de consentimiento:** en modo `/S` se registran sin preguntar (`nsi:176-177`), aunque el usuario los haya rechazado antes (`main.go:356`). No se verifica el resultado. |
| Cierre para actualizar | La app sale con `systray.Quit()` | El instalador mata con `taskkill /IM huddlew.exe /F` (`nsi:148-154`). Corta escrituras, mata hooks en curso y cualquier otra copia con ese nombre. |
| Recuperación ante migración fallida | Rollback de la transacción | Sin backup previo y sin modo seguro: la app muestra un error y se cierra (`app_windows.go:72-74`). |
| Retención 30 días | `Prune` al arrancar y cada 6 h (`server.go:432-434`) | **Bug:** las sesiones sin PID nunca terminan y sus eventos no se borran (`queries.go:183,416`). Tampoco las `requests` sin resolver. Sin `VACUUM`. |
| Spool | Funciona en el caso normal | **Bugs:** el tope de 50.000 archivos casi nunca se aplica, porque se chequea con `rand.Intn(50)==0` (`hook.go:123-127`). Un archivo que falla siempre frena a todos los demás (`server.go:481-485`). El drenado inicial bloquea el arranque y se superpone con el del loop (`server.go:430-436`). |
| Diagnóstico | `huddle status` (`main.go:376-447`) | **Migra la base** al abrirla (`main.go:430`). No verifica que exista el exe de los hooks. No revisa WebView2 ni el token. |
| Desinstalación | `huddle uninstall` (CLI) conserva los datos | El desinstalador NSIS **borra `%LOCALAPPDATA%\AgentHuddle` sin preguntar** (`nsi:252`). Contradice la ayuda del CLI (`main.go:40`). |
| Modo LAN | Código de ~40 bits, bloqueo por IP, cookie `HttpOnly`/`SameSite=Strict` | La cookie es la misma para todos los dispositivos y no rota (`lan.go:103-107`). No se puede revocar. El bloqueo global permite que cualquiera en la red deje afuera al celular real (`lan.go:121-122`). Sin TLS (documentado). |
| Redacción de secretos | ~14 patrones (`sanitize.go:86-121`) | No cubre `sk_live_` (Stripe), `glpat-`, `npm_`, `hf_`, `ya29.`, `Authorization: Basic`, `curl -u`, `mysql -p…` ni `AccountKey=`. |
| «Ir a la sesión» | Consola → ventana raíz, o recorre los procesos padre (`internal/proc/focus_windows.go:46-146`) | Con varias pestañas de Windows Terminal o varias ventanas de VS Code puede enfocar la equivocada. |
| Accesibilidad | `aria-live`, teclado, `prefers-reduced-motion` | Al drawer le falta `aria-modal`, la trampa de foco y devolver el foco al cerrar. |
| Primer uso | El instalador pregunta por los hooks | La UI no avisa si los hooks faltan o están desactivados. |
| Multiagente | Interfaz `Adapter`, kit de conformidad y registro validado | Un solo proveedor (Claude Code). `install` y `main` dependen directamente de `claudecode` (`install.go:20,27,42`; `main.go:264,272-277`). |
| Tests | 11 paquetes con tests, incluida la migración v1→v2 | Sin tests en `cmd/huddle`, `internal/proc` ni `internal/hookcli`. Sin tests de migración fallida, base corrupta, spool bloqueado o disco lleno. |

---

## 4. Faltante

| Área | Detalle |
|---|---|
| **Autenticidad de las actualizaciones** | `SHA256SUMS.txt` viene de la misma release que el instalador. No hay firma de los checksums (minisign/cosign), ni firma Authenticode, ni una clave pública embebida. |
| Firma de código | No hay `signtool` en todo el repo. SmartScreen avisa al instalar. |
| Notificación de actualización | No hay aviso de «versión nueva disponible» ni changelog. Se instala sola a los 30 s o cada 6 h (`update_windows.go:47-60`). |
| Rollback automático | No se respaldan los ejecutables anteriores ni se verifica que la versión nueva arranque. |
| Reemplazo atómico | NSIS usa `File` con `SetOverwrite on`. Si un archivo queda bloqueado, la instalación puede quedar a medias. |
| Reanudación de descargas | No hay `Range`. Además, el timeout del cliente HTTP (2 min, `update.go:63`) cubre toda la descarga. |
| **Registro de actualizaciones y logs en general** | `huddlew.exe` descarta stderr: **la app de escritorio no deja ningún log**. Los errores del actualizador se pierden (`update_windows.go:56-63`). |
| Backup de la base | No hay backup antes de migrar ni backup/restauración manual. |
| Integridad de la base | No se usa `PRAGMA quick_check`/`integrity_check` ni hay cuarentena de una base corrupta. |
| `huddle doctor` / reparación | No hay reparación automática de hooks ni verificación de los archivos instalados. |
| Exportar diagnóstico | No existe. |
| Escalado DPI | La app no tiene manifiesto ni llama a `SetProcessDpiAwareness` (verificado: `huddle.rc` solo tiene ICON y VERSIONINFO). Se ve borrosa con escalado ≥125 %. |
| UI en inglés | Solo existe `web/i18n/es.json`. Además hay textos fijos en español en `index.html`, en la página de login y en la bandeja. |
| Procedencia en releases | No hay `attest-build-provenance` ni SBOM. La release no espera a que CI esté en verde ni corre tests en Windows. NSIS se instala sin versión fija (`release.yml:51`). |

---

## 5. Riesgos críticos

Ordenados por impacto × probabilidad.

1. **Actualización silenciosa sin autenticidad.** Quien tenga la cuenta de GitHub o un token `contents: write` puede publicar un instalador con checksum válido. En menos de 6 h se ejecuta en todas las instalaciones, sin preguntar a nadie (`update.go:140-194`, `update_windows.go:18-22,47-60`).
2. **Una actualización puede romper la base sin vuelta atrás.** No hay backup antes de migrar. Una base más nueva bloquea el arranque después de un downgrade, y no hay rollback de los ejecutables (`store.go:84-111`).
3. **Instalación rota sin recuperación.** Un reemplazo a medias deja una app que no arranca, y el actualizador corre dentro de esa misma app, así que no puede repararse solo.
4. **Consentimiento de hooks ignorado** en las actualizaciones silenciosas (`nsi:176-177`).
5. **El desinstalador borra todo el historial sin preguntar** (`nsi:252`).
6. **Sin logs:** cualquier falla en la PC de un usuario es imposible de diagnosticar.
7. **Spool sin tope real y con bloqueo en cadena:** puede llenar el disco o frenar la ingesta para siempre (`hook.go:123-127`, `server.go:481-485`).
8. **`taskkill /IM` global:** mata hooks en curso y otras copias del programa (`nsi:148-154`).

Para el repositorio público (fuera del producto):

9. **Autoría de los commits:** 30 de 35 commits figuran como autor `noreply@anthropic.com`. Corregirlo exige reescribir el historial, y `CLAUDE.md` lo prohíbe sin autorización expresa. Es una decisión del autor.

---

## 6. Propuesta de arquitectura

Ninguna propuesta reescribe lo que ya funciona ni agrega componentes duplicados.

### 6.1 Actualizaciones confiables

- **Firma propia de checksums con minisign/ed25519.**
  - La clave privada vive como secreto del workflow (mejor si está en un entorno con aprobación manual).
  - La clave pública queda **embebida en el binario**.
  - `internal/update` verifica `SHA256SUMS.txt.minisig` antes de leer el hash. Sin firma válida, no instala.
  - Así no depende solo de GitHub y no cuesta nada.
- **Authenticode** (certificado OV/EV o Azure Trusted Signing) como segunda capa: saca el aviso de SmartScreen y permite verificar con `WinVerifyTrust` antes de ejecutar. Tiene costo: decide el autor.
- **Consentimiento:** el modo automático pasa a ser «descargar y verificar en segundo plano, avisar, instalar al confirmar o al salir». Se agrega «Posponer» y «No buscar actualizaciones» en la UI y en la bandeja, usando el `auto_update` que ya existe.
- **Canal explícito:** `update_channel: stable|beta` en `config.json`. Se respeta el flag `prerelease` de GitHub además del sufijo.

### 6.2 Proceso auxiliar: recomendación

**No hace falta un ejecutable auxiliar nuevo.** Conviene reutilizar el mismo binario en un modo `huddle update-apply`, copiado a `%LOCALAPPDATA%\AgentHuddle\updates\` y ejecutado desde ahí:

1. Pide a la app que se cierre de forma cooperativa, por el evento con nombre que ya existe para «mostrar», más uno para «salir». Espera a que se libere el mutex `Local\`, con timeout. Esto reemplaza al `taskkill /IM`.
2. Copia `huddle.db` con `VACUUM INTO` a `backups\huddle-<versión>.db`, conservando los últimos 3.
3. Renombra los ejecutables actuales a `*.old`.
4. Ejecuta `Setup.exe /S /UPDATE /KEEPHOOKS`.
5. Arranca la versión nueva con `--healthcheck`: abre la base, migra, responde `/api/health` con `"app":"agent-huddle"` y sale con 0.
6. Si falla, restaura los `*.old` y la base del backup, y deja constancia en `update.log`.
7. Si sale bien, borra los `*.old` en el próximo arranque.

Ventajas: un solo binario, nada de procesos con privilegios y un rollback real. El NSIS sigue siendo el que instala, así que no se duplica lógica.

### 6.3 Datos

- Migraciones como lista ordenada `[]migration{version, up}`, cada una en su propia transacción. Es el mismo patrón que `migrateV2`, generalizado.
- Antes de migrar: `VACUUM INTO` a `backups\`.
- Al abrir: `PRAGMA quick_check`. Si falla, la base se renombra a `huddle.corrupt-<fecha>.db`, se crea una base nueva y se avisa en la UI. La base dañada no se borra nunca.
- `Open` con opción de **solo lectura sin migrar**, para que `status` y `doctor` no modifiquen la base.
- Retención: marcar como terminadas las sesiones sin actividad desde hace X horas aunque no tengan PID. `VACUUM` mensual. Índice en `events(event_type, ts)`.

### 6.4 Diagnóstico y mantenimiento

- **Log a archivo** con rotación (`logs\huddle.log`, 5 × 1 MB) y sin contenido sensible: solo eventos del sistema, nunca prompts.
- **`huddle doctor [--fix]`**, que extiende `status` sin duplicarlo. Revisa:
  - que el exe de los hooks exista y coincida con el instalado;
  - `args`, `async` y `disableAllHooks`;
  - la presencia de WebView2;
  - el token;
  - `quick_check` de la base;
  - el tamaño del spool;
  - el puerto ocupado por otro programa.
  
  Con `--fix` reinstala los hooks (con confirmación) y limpia el spool dañado.
- **`huddle diagnostics --export`:** un zip con versión, SO, `doctor`, logs y config sin el token. Nunca eventos ni prompts. Lo arma el usuario y lo comparte él: no se envía nada automáticamente.
- **Backup y restauración:** `huddle backup` / `huddle restore <archivo>`, con un botón en la UI.

### 6.5 Instalador

- Página de desinstalación con la casilla «Conservar mi historial y configuración», marcada por defecto. En modo `/S` se conserva siempre.
- Guarda `HooksDeclined=1` en HKCU cuando el usuario dice que no. `/S` y `/UPDATE` lo respetan (`/KEEPHOOKS`).
- Guarda contra downgrades: compara con `DisplayVersion` y pide confirmación, o acepta `/ALLOWDOWNGRADE`.
- Manifiesto de la app con `PerMonitorV2` y common-controls v6 (en `huddle.rc`).

### 6.6 Multiagente

Hay que posponerlo hasta que exista un segundo proveedor real. Ese día, mover `HookEvents` de `install` a la interfaz `Adapter` e inyectar el registro en `server`. Hacerlo antes sería trabajo especulativo.

---

## 7. Roadmap por prioridad

| Etapa | Contenido | Por qué en este orden |
|---|---|---|
| **0. Publicar el repo** | Commitear las plantillas de issues/PR y el `CODE_OF_CONDUCT.md`. Borrar la rama `descargas` (tiene binarios viejos) y las ramas ya integradas. Decidir la autoría de los commits. Activar *Private vulnerability reporting*. | No toca el producto. |
| **1. Que no se pierda nada** | Logs a archivo, backup antes de migrar, `quick_check` con cuarentena, `status` en solo lectura, arreglos del spool (tope real, cuarentena por reintentos, `Serve` antes del drenado), guarda contra la llamada sin argumentos en el hook. | Protege los datos antes de tocar el actualizador. |
| **2. Actualizaciones confiables** | Firma minisign, verificación con clave embebida, consentimiento y aviso, respetar el rechazo de hooks, canal explícito, flag `prerelease`, timeout por descarga, `update.log`. | Cierra el riesgo crítico #1. |
| **3. Actualización a prueba de fallas** | `update-apply` con cierre cooperativo, backup de los ejecutables, healthcheck y rollback. Guarda de downgrade en NSIS. | Cierra los riesgos #2 y #3. |
| **4. Mantenimiento** | `doctor --fix`, exportar diagnóstico, backup y restauración, desinstalar conservando los datos. | El soporte deja de depender de adivinar. |
| **5. Windows y UX** | Manifiesto DPI, UI en inglés, estado de los hooks en la UI, foco del drawer, mejoras del modo LAN (cookie por dispositivo, rotar el código, bloqueo solo por IP), patrones de redacción faltantes. | Calidad percibida. |
| **6. Cadena de suministro** | La release depende de CI verde y corre tests en Windows. `attest-build-provenance`. NSIS con versión fija. `staticcheck` y `go mod verify` en CI. Authenticode si el autor decide pagarlo. | Endurece la distribución. |
| **7. Multiagente** | Desacoplar `install` y `server` de `claudecode`. | Recién cuando haya un segundo proveedor. |

---

## 8. Criterios de aceptación y pruebas

Toda etapa debe pasar `gofmt`, `go vet` (Linux y `GOOS=windows`), `go test -race` y `govulncheck` en CI, y no puede bajar la cobertura de los paquetes que toca.

**Etapa 0**
- El repo no tiene ramas con binarios. `gitleaks detect` sin hallazgos nuevos.
- La pestaña Security permite el reporte privado. Al crear un issue aparecen las plantillas.

**Etapa 1**
- Test: una migración que falla a mitad de camino deja la base en la versión anterior y el backup existe.
- Test: una base corrupta (bytes alterados) se renombra, la app arranca con una base nueva y la dañada no se borra.
- Test: `status` no cambia `user_version` de una base vieja.
- Test: un archivo del spool que siempre falla pasa a cuarentena después de N intentos y los demás se procesan.
- Test: con más archivos que el tope en el spool, el hook no escribe ninguno más (determinístico, sin `rand`).
- Test: `hookcli.Run` con un payload enorme, inválido o que provoca un panic termina con código 0 y sin salida.
- Prueba manual: `huddlew.exe` deja `logs\huddle.log`, y el log no contiene prompts.

**Etapa 2**
- Test: un `SHA256SUMS.txt` sin firma, con firma inválida o firmado con otra clave → no se instala y queda registrado en `update.log`.
- Test: una release marcada `prerelease` en GitHub con un tag sin sufijo no llega al canal estable.
- Test: con `HooksDeclined=1`, la actualización silenciosa no agrega hooks.
- Prueba manual en Windows: publicar `v0.5.1-rc1` en el canal beta → aviso en la UI → «Posponer» no instala → «Actualizar» instala y vuelve a abrir la app.

**Etapa 3**
- Test de integración en un runner de Windows:
  - Un instalador que falla a propósito, o una versión nueva cuyo `--healthcheck` devuelve un código distinto de 0 → se restauran los ejecutables y la base, y la app vieja arranca.
- Prueba manual:
  - Un hook en curso durante la actualización no se pierde: el evento llega al spool o a la base.
  - Una copia de `huddle.exe` en otra carpeta no se cierra.
  - Ejecutar a mano un Setup de una versión anterior pide confirmación.

**Etapa 4**
- `huddle doctor` detecta cada uno de estos casos y `--fix` los repara:
  - exe de los hooks borrado;
  - `disableAllHooks:true`;
  - WebView2 ausente (simulado);
  - spool corrupto.
- El zip de diagnóstico no contiene el token, ni prompts, ni rutas fuera de `%LOCALAPPDATA%\AgentHuddle`. Lo verifica un test.
- Desinstalar con la casilla marcada conserva la base; desmarcada, la borra.

**Etapa 5**
- Captura a 150 % de escalado sin texto borroso.
- La UI con `navigator.language=en` muestra todo en inglés, sin textos fijos en español. Lo verifica un test que busca claves faltantes.
- Test: dos dispositivos LAN tienen cookies distintas y revocar uno no afecta al otro.
- Test: 30 intentos fallidos desde una IP no bloquean a otra IP.
- Test: cada patrón de secreto nuevo queda redactado.

**Etapa 6**
- Una release desde un tag cuyo commit no tiene CI en verde falla.
- `gh attestation verify` valida el Setup publicado.
- La release incluye `SHA256SUMS.txt.minisig`.

---

## Notas

- Nada de esta auditoría está implementado todavía.
- Lo que figura como «no probado» no se probó: no se infiere que funcione.
