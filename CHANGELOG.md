# Cambios

Formato basado en [Keep a Changelog](https://keepachangelog.com/es-ES/1.1.0/). Versiones según [SemVer](https://semver.org/lang/es/).

## [Sin publicar]

### Agregado
- **Registro en archivo**: `logs\huddle.log` en la carpeta de datos, con rotación (5 × 1 MB). La app de Windows no tiene consola y antes no dejaba ningún rastro. Solo mensajes del sistema, nunca prompts ni contenido.
- **Copia de la base antes de migrar**: antes de actualizar el esquema, `huddle.db` se copia a `backups\` (se guardan las 3 últimas). Si la copia falla, no se migra.
- **Base dañada**: al abrir se corre `PRAGMA quick_check`. Si SQLite la reporta dañada, se aparta como `huddle.corrupt-<fecha>.db` (no se borra), se crea una nueva y la app avisa.
- **Manifiesto de Windows** (`cmd/huddle/winres/huddle.manifest`): escalado DPI `PerMonitorV2` y controles comunes v6, para que la app no se vea borrosa con escalado de 125 % o más. La ventana ahora calcula su tamaño según el DPI del sistema. **Pendiente**: regenerar `rsrc_windows_amd64.syso` con `scripts/gen-winres.sh` (necesita `windres`); hasta entonces los ejecutables no incluyen el manifiesto.
- **Interfaz en inglés** (`web/i18n/en.json`): la interfaz, la página de acceso del celular y el menú de la bandeja eligen inglés cuando el idioma del navegador o de Windows empieza con `en`, y español en los demás casos. Ya no quedan textos fijos en español en `index.html`, la página de acceso ni la bandeja; un test compara las claves de los dos idiomas y busca textos fijos.
- **Aviso de hooks**: la interfaz avisa si los hooks de Claude Code no están instalados, están incompletos o desactivados con `disableAllHooks` (nuevo `GET /api/hooks`, que solo devuelve nombres de eventos y cantidades, nunca rutas).
- **Panel «Proveedores»** (botón en la cabecera y entrada «Proveedores…» en la bandeja): lista solo los proveedores incluidos en esta versión (hoy, Claude Code) con el estado del adaptador, las versiones probadas, el estado de los hooks, el último evento recibido y lo que puede ver Agent Huddle de cada uno. Las funciones de control figuran como desactivadas. «Mostrar en el panel» oculta las sesiones de un proveedor del panel, de «Te necesitan» y de la actividad, pero sus eventos se siguen recibiendo y guardando; se guarda en `config.json` (`ui.hidden_providers`). Un `config.json` anterior muestra todos los proveedores. Para Claude Code, «Ver cómo instalar los hooks» muestra el comando `huddle install-hooks`; la interfaz no modifica `settings.json`.
- **Accesibilidad del detalle**: el panel de detalle es un diálogo modal (`role="dialog"`, `aria-modal`), mantiene el foco adentro con Tab y lo devuelve a la tarjeta o al botón que lo abrió al cerrarse.
- **Redacción de secretos**: se agregan claves de Stripe (`sk_live_`), tokens de GitLab (`glpat-`), npm (`npm_`), Hugging Face (`hf_`) y Google OAuth (`ya29.`), `Authorization: Basic`, `curl -u`/`--user`, `mysql -p<clave>` y `AccountKey=` (cadenas de conexión de Azure).

### Cambiado
- **Modo `--lan`: una sesión por dispositivo.** Cada celular que ingresa el código recibe su propia cookie (en `lan-devices.json` se guarda solo su hash). Desde la app de la PC (botón **Celular**) se ve el código, los dispositivos vinculados, se puede desconectar uno sin afectar a los demás (su conexión en vivo se corta enseguida) y cambiar el código sin desconectar a los ya vinculados. Estas acciones solo se aceptan desde la PC. **Compatibilidad:** un celular vinculado con una versión anterior tiene que volver a ingresar el código una vez.
- **Modo `--lan`: el bloqueo por intentos fallidos es solo por IP.** Se quitó el tope global de 30 fallos, que permitía que cualquiera en la red dejara afuera al celular real.
- `huddle status` abre la base en solo lectura: ya no la migra ni la modifica.
- El servidor atiende la interfaz y los hooks enseguida; el spool pendiente se carga en segundo plano.
- Sin argumentos y sin una consola interactiva (por ejemplo, un hook que perdió sus argumentos), `huddle` termina en silencio con código 0 en vez de abrir el instalador o mostrar la ayuda.

### Corregido
- El tope del spool (50.000 eventos) ahora se respeta siempre; antes se revisaba al azar 1 de cada 50 veces.
- Un evento del spool que falla siempre ya no frena a los demás: se saltea y, tras 3 intentos, pasa a `spool/bad/`. Una falla del almacenamiento (disco lleno, base bloqueada) no aparta nada: se reintenta después.

## [0.5.0] — 2026-11-29

### Agregado
- **Instalador `AgentHuddle-Setup-<versión>.exe`** (NSIS): asistente en español, sin permisos de administrador, opciones de acceso directo y acceso desde el celular, confirmación de los hooks en un cuadro de diálogo, registro en *Configuración → Aplicaciones* y desinstalador (quita hooks, accesos directos, programa e historial). Modo desatendido `/S [/LAN] [/NODESKTOP]`.
- **App de escritorio en Windows** (`huddlew.exe app`): ventana propia con WebView2 y el ícono de Huddle, sin navegador ni consola; sigue en la bandeja del sistema al cerrar la ventana (abrir, código para el celular, salir); una sola instancia, que trae la ventana al frente. Sin WebView2 Runtime avisa cómo instalarlo.
- **Interfaz nueva, más fácil de leer**: una frase arriba («Todo en orden» / «2 sesiones te necesitan»), la lista «Te necesitan» con cada caso explicado en palabras, una tarjeta por sesión con lo que está haciendo ahora («Ejecutando un comando: npm test») y sus ayudantes, el detalle por sesión y el panel opcional «Qué pasó recién». Ayuda integrada (botón «?»).
- **Ir a la sesión** (Windows): desde una alerta o una tarjeta trae al frente la ventana donde corre esa sesión de Claude (su consola o Windows Terminal, o la primera ventana de sus procesos padre, como VS Code). Endpoint `POST /api/sessions/focus`, solo desde la propia PC.
- **Actualizaciones automáticas** (Windows): la app revisa GitHub Releases al abrirse y cada 6 h, descarga el Setup.exe, lo verifica con `SHA256SUMS.txt` y lo instala en silencio (`/S /UPDATE`), conservando opciones y volviendo a abrirse. «Buscar actualizaciones» en la bandeja, `huddle update [--check]` y `"auto_update": false` para apagarlo. Las prereleases solo se ofrecen a quien ya está en una prerelease.
- El instalador recuerda si quitaste el acceso directo del Escritorio y no lo vuelve a crear al actualizar.
- `install-hooks --gui`: muestra los cambios y pide confirmación en un cuadro de diálogo (lo usa el instalador).

### Cambiado
- Se quitan de la interfaz el árbol de proyectos, la tabla de agentes, el filtro por proveedor y el diálogo de Ajustes (paneles); la API `/api/ui` sigue disponible.
- Los accesos directos abren la app (`huddlew.exe app [--lan]`) en vez de `huddle.exe serve --open` con consola.
- En Windows ya no hay modo navegador en la PC: `serve --open` se rechaza y remite a la app (`serve` sin `--open` sigue disponible). El celular sigue usando su navegador con `--lan`.

## [0.4.0] — 2026-11-29

Primera versión publicada en Releases.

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
