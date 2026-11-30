# Guía completa

Detalle de instalación, configuración y datos. Lo esencial está en el [README](../README.md).

## Requisitos y compatibilidad

| | |
|---|---|
| Sistema | **Windows 10/11 x64** (objetivo principal). También compila y funciona en Linux y macOS. |
| Claude Code | Versión con hooks `async` y forma exec (`args`). Probado con **2.1.325** y **2.1.332**. |
| Git | Opcional. Sin Git, los proyectos se agrupan por carpeta. |
| Para instalar | Nada más: el zip de Releases trae el programa compilado. |
| Para compilar | [Go](https://go.dev/dl/) **1.26** o superior. Sin CGO ni compilador de C. |

Probado en Windows 11: instalador, actualización sobre una versión anterior, app, bandeja e «Ir a la sesión».

Dependencias (todas en Go puro): [`modernc.org/sqlite`](https://gitlab.com/cznic/sqlite) (base de datos), [`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys) (procesos y diálogos en Windows), [`go-webview2`](https://github.com/jchv/go-webview2) (ventana propia en Windows) y [`fyne.io/systray`](https://github.com/fyne-io/systray) (ícono en la bandeja). La interfaz es HTML/CSS/JS sin dependencias externas ni CDN.

## Instalación

### Windows (recomendado): `AgentHuddle-Setup-<versión>.exe`

Descargá **`AgentHuddle-Setup-<versión>.exe`** desde [Releases](https://github.com/Faree2002/agent-huddle/releases) y ejecutalo. Es un asistente clásico (Siguiente → Instalar → Finalizar) que **no pide permisos de administrador**:

1. Instala en `%LOCALAPPDATA%\Programs\AgentHuddle\` (solo tu usuario, fuera de OneDrive). Si Huddle está abierto, lo cierra para actualizarlo.
2. Te deja elegir el acceso directo del Escritorio y el acceso desde el celular.
3. Muestra en un cuadro de diálogo los cambios en `%USERPROFILE%\.claude\settings.json` y los hooks de otros programas que se conservan; recién con tu «Sí» los aplica, con copia de seguridad.
4. Crea **Agent Huddle** en el menú Inicio (y en el Escritorio) y lo registra en *Configuración → Aplicaciones*, con desinstalador.

Como el instalador no está firmado, Windows SmartScreen puede avisar: «Más información → Ejecutar de todas formas». Instalación desatendida: `AgentHuddle-Setup-<versión>.exe /S [/LAN] [/NODESKTOP] [/KEEPHOOKS]`. En una PC nueva registra los hooks sin preguntar; si alguna vez respondiste «No» a los hooks (queda `HooksDeclined=1` en `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\AgentHuddle`), o con `/KEEPHOOKS` o `/UPDATE`, solo actualiza los hooks que ya estén registrados y nunca los agrega. Las actualizaciones de la app siempre usan este modo.

Para cerrar Huddle antes de reemplazar los archivos, el instalador le pide a la app que se cierre y espera (hasta 30 s); solo si no responde termina el `huddlew.exe` de **su** carpeta, por ruta completa. Ya no usa `taskkill /IM`: no corta hooks en curso, ni un `huddle serve` abierto, ni una copia de Huddle en otra carpeta. Si `huddle.exe` está en uso, lo renombra a `huddle.exe.old` (la app lo borra al arrancar).

**Instalar una versión anterior** a la que tenés pide confirmación, porque la versión vieja puede no abrir el historial que guardó la nueva (no se borra: vuelve a verse al reinstalar la nueva). En modo silencioso (`/S`) se rechaza (código de salida 4) salvo que agregues `/ALLOWDOWNGRADE`. Compara con la versión registrada en «Aplicaciones instaladas» (`DisplayVersion`); los sufijos de prerelease (`-rc1`) no se comparan.

**La app:** el acceso directo abre Agent Huddle en **su propia ventana** (WebView2, incluido en Windows 10/11), sin navegador ni consola. Al cerrar la ventana sigue funcionando en la **bandeja del sistema** (junto al reloj) para no perder alertas; desde su menú podés volver a abrirla, ver la dirección y el código para el celular, buscar actualizaciones o **Salir**. Si abrís el acceso directo con Huddle ya abierto, trae la ventana al frente. En la PC no hay modo navegador: la interfaz es la app (el navegador solo lo usa el celular, con `--lan`).

**Actualizaciones:** la app busca versiones nuevas en Releases 30 segundos después de abrirse y cada 6 horas. Si hay una, en segundo plano descarga el Setup.exe y lo verifica: primero la firma de `SHA256SUMS.txt` (`SHA256SUMS.txt.minisig`, con la clave pública que trae el programa) y después el SHA-256 del instalador. Sin firma válida no instala nada. Después **avisa** («Hay una versión nueva» arriba en la ventana y en el menú de la bandeja) y espera:

- **Actualizar**: la instala en silencio encima de la versión actual (conserva hooks, historial y opciones) y vuelve a abrir la app en unos segundos. Si algo sale mal, vuelve sola a la versión anterior (ver abajo).
- **Posponer**: oculta el aviso hasta el día siguiente y no la instala al salir.
- **No buscar actualizaciones**: guarda `"auto_update": false` en `config.json`. En la bandeja es una casilla: desmarcarla vuelve a activarlas.
- Si no elegís nada, se instala cuando salís de Agent Huddle («Salir» en la bandeja), sin volver a abrirlo.

«Buscar actualizaciones» en la bandeja busca en el momento (aunque las automáticas estén apagadas) y pregunta antes de instalar; `huddle.exe update` hace lo mismo desde la consola. Desde una versión final solo pasa a versiones finales; desde una prerelease (`-rc`) también toma prereleases nuevas, salvo que elijas el canal con `update_channel` (ver [Configuración](#configuración)). Cada paso queda en `logs\update.log`. No hace falta desinstalar nunca. Requiere que el repositorio sea público.

**Si una actualización falla, se vuelve atrás sola.** La instalación la hace `huddle update-apply`, una copia del propio programa que corre desde `%LOCALAPPDATA%\AgentHuddle\updates\` (así puede reemplazar los archivos instalados):

1. Le pide a la app que se cierre y espera a que termine (hasta 30 s). Solo si no responde, termina el proceso de **esta** instalación, buscado por su ruta completa. No toca los hooks en curso ni una copia de Agent Huddle en otra carpeta.
2. Copia la base a `backups\huddle-<versión>.db` (se guardan las 3 últimas). Sin esa copia no sigue.
3. Aparta `huddle.exe` y `huddlew.exe` como `*.old`.
4. Corre el Setup.exe en silencio (`/S /UPDATE /KEEPHOOKS /NORUN`).
5. Prueba la versión nueva con `huddlew.exe --healthcheck`: abre y migra la base y responde `/api/health`.
6. Si el instalador falla o la prueba no da 0, restaura los `*.old` y la base (la que falló queda como `huddle.failed-<fecha>.db`, no se borra), vuelve a abrir la versión anterior y avisa. Todo queda en `logs\update.log`.
7. Si sale bien, abre la versión nueva, que borra los `*.old` al arrancar.

**Desinstalar:** *Configuración → Aplicaciones → Agent Huddle → Desinstalar*. Quita los hooks de Huddle (los de otros programas no se tocan), los accesos directos y el programa. Una página pregunta qué hacer con tus datos: la casilla **«Conservar mi historial y configuración»** viene marcada y deja `%LOCALAPPDATA%\AgentHuddle` como está (si reinstalás, se vuelve a usar); desmarcada, lo borra. La desinstalación silenciosa (`uninstall.exe /S`) siempre conserva los datos. `huddle.exe uninstall` (consola) tampoco borra datos.

### Windows: zip con instalador de consola

1. Descargá `AgentHuddle-<versión>-windows-amd64.zip` desde [Releases](https://github.com/Faree2002/agent-huddle/releases) y descomprimilo.
2. Hacé doble clic en **`huddle.exe`** (o corré `huddle.exe setup` en PowerShell).

El instalador de consola hace tres cosas y **pregunta antes de tocar tu configuración**:

1. Copia `huddle.exe` y `huddlew.exe` a `%LOCALAPPDATA%\Programs\AgentHuddle\` (carpeta solo de tu usuario, fuera de OneDrive).
2. Muestra los cambios en `%USERPROFILE%\.claude\settings.json` (equivale a `install-hooks --dry-run`), lista los hooks de otros programas que se conservan sin cambios, y recién con tu «sí» los aplica, con copia de seguridad.
3. Crea el acceso directo **Agent Huddle** en el Escritorio (el real, aunque esté en OneDrive) y en el menú Inicio. Te pregunta si querés habilitar el acceso desde el celular (`--lan`).

Para actualizar, repetí lo mismo con el zip nuevo (cerrá antes la ventana de Huddle). Opciones: `--yes` (no preguntar), `--lan`, `--no-shortcut`, `--dir RUTA`.

Cuando el repositorio sea público también va a funcionar en una línea de PowerShell, que baja la última versión, verifica su SHA-256 y ejecuta el instalador:

```powershell
irm https://raw.githubusercontent.com/Faree2002/agent-huddle/main/install.ps1 | iex
```

Con un zip ya descargado: `.\install.ps1 -Zip .\AgentHuddle-<versión>-windows-amd64.zip`.

**Sin ventanas que parpadeen:** `huddlew.exe` es el mismo programa compilado sin consola. Los hooks usan ese archivo, así que Windows no abre ninguna ventana con cada evento; el acceso directo también lo usa (`huddlew.exe app`). `huddle.exe` (con consola) es para los comandos (`status`, `serve`, `update`…).

**Desinstalar (instalación con el zip):** `huddle.exe uninstall` quita solo los hooks de Huddle y los accesos directos. Tus datos y el programa quedan; el comando te dice qué carpetas borrar si querés eliminarlos.

### Compilar desde el código

Requiere [Go](https://go.dev/dl/) 1.26+.

```powershell
git clone https://github.com/Faree2002/agent-huddle.git
cd agent-huddle
.\scripts\build-windows.ps1 0.5.0   # tests + huddle.exe + huddlew.exe
.\huddle.exe setup
```

En Linux o macOS: `go build -trimpath -ldflags "-s -w" -o huddle ./cmd/huddle` y después `./huddle setup` (instala en `~/.local/share/agent-huddle/bin`, sin accesos directos). El paquete de Windows (zip y `AgentHuddle-Setup-<versión>.exe`, este último con [NSIS](https://nsis.sourceforge.io/): `apt install nsis`) se arma desde cualquier sistema con `scripts/build-release.sh <versión>`; al subir un tag `vX.Y.Z`, GitHub Actions lo publica en Releases.

#### Firma de las releases (mantenedor)

El actualizador solo instala una versión si `SHA256SUMS.txt.minisig` es una firma válida de `SHA256SUMS.txt` hecha con la clave cuya parte pública está embebida en el programa. Si `internal/update/minisign.pub` está vacío, el programa compilado rechaza **todas** las actualizaciones, y el workflow `release.yml` falla antes de compilar. La clave la genera el autor una sola vez, fuera del repositorio:

1. Instalar [minisign](https://jedisct1.github.io/minisign/) y generar el par:
   ```sh
   minisign -G -p minisign.pub -s minisign.key        # pide una contraseña
   # o, sin contraseña (el secreto de GitHub es la única protección): minisign -G -W -p minisign.pub -s minisign.key
   ```
2. Copiar `minisign.pub` a `internal/update/minisign.pub` y hacer commit (con finales de línea LF). Es pública: no es un secreto.
3. Cargar la clave secreta como secreto del repositorio (mejor en un *environment* con aprobación manual):
   ```sh
   gh secret set MINISIGN_SECRET_KEY < minisign.key
   gh secret set MINISIGN_PASSWORD            # solo si la clave tiene contraseña
   ```
4. Guardar `minisign.key` (y la contraseña) fuera de la PC, por ejemplo en un gestor de contraseñas. **Nunca** se sube al repositorio. Si se pierde, hay que generar otra y publicar una versión con la clave nueva: los programas con la clave vieja no podrán actualizarse solos a ella y habrá que instalar ese Setup.exe a mano.

El workflow firma `SHA256SUMS.txt`, verifica la firma con `internal/update/minisign.pub` (si el secreto no corresponde a esa clave, falla) y publica `SHA256SUMS.txt.minisig` junto a los demás archivos. Para verificar una release a mano: `minisign -Vm SHA256SUMS.txt -p internal/update/minisign.pub` y después `sha256sum -c SHA256SUMS.txt --ignore-missing`.

Sin probar todavía: el paso de firma del workflow no se ejecutó en GitHub (no hay clave cargada). La compatibilidad del verificador con firmas reales de `minisign` se prueba recién con la primera release firmada; los tests usan claves descartables con el mismo formato.

#### Cadena de publicación (mantenedor)

- **CI antes de publicar**: `release.yml` llama a `ci.yml` sobre el mismo commit (tests en Linux con `-race` y en Windows, `gofmt`, `go vet`, `staticcheck`, `go mod verify` y `govulncheck`). Si algo falla, no se compila ni se publica nada.
- **NSIS fijo**: la release compila en `ubuntu-24.04` y exige `makensis` v3.09. Si la imagen trae otra versión, el workflow falla: hay que probar el instalador con la versión nueva antes de cambiarla en `release.yml`.
- **Procedencia**: con el repositorio público, cada archivo publicado lleva una *attestation* firmada por GitHub. Para comprobar que un Setup.exe salió de este repositorio: `gh attestation verify AgentHuddle-Setup-<versión>.exe -R Faree2002/agent-huddle`. Mientras el repositorio sea privado, el paso se saltea.

Sin probar todavía: ninguno de estos pasos corrió en una release real; se prueban con la próxima versión.

### Instalación manual de los hooks

`setup` usa estos mismos comandos, que siguen disponibles:

```powershell
huddle.exe install-hooks --dry-run   # muestra el resultado sin escribir nada
huddle.exe install-hooks
```

Modifican `~/.claude/settings.json` (o `$CLAUDE_CONFIG_DIR/settings.json`):

- crean un backup `settings.json.bak-huddle-<fecha>` (nunca pisan uno anterior);
- agregan una entrada por evento marcada con `--agent-huddle`;
- respetan todo lo demás (otros hooks, permisos, orden de las claves);
- si los corrés de nuevo no duplican nada. Si `huddlew.exe` está al lado de `huddle.exe`, los hooks apuntan a `huddlew.exe`.

Si movés el programa, repetí `setup` o `install-hooks`: los hooks guardan la ruta exacta. Para quitarlos: `huddle.exe uninstall-hooks`.

### Iniciar

Windows: abrí el acceso directo **Agent Huddle** (ventana propia + ícono en la bandeja), o `huddlew.exe app`. Linux y macOS: `huddle serve --open` (en el navegador).

**Pantallas:** **Inicio** (el resumen y lo que te necesita), **Sesiones** (las tarjetas; tocá una para ver su detalle en su propia pantalla), **Actividad** (lo que pasó recién) y **Ajustes** (Proveedores, Celular, Copias de seguridad, Actualizaciones y Ayuda). En la PC la barra está arriba; en el celular, abajo. Los botones Atrás y Adelante funcionan, y cada pantalla tiene su dirección (por ejemplo `#/ajustes/celular`).

**Filtro de sesiones:** arriba de **Sesiones** elegís qué ver: **Trabajando** (las que están haciendo algo, te necesitan o tienen un problema), **En espera** (abiertas pero quietas, esperando tu mensaje), **Terminadas** (cerradas o con el proceso perdido) o **Todas**. Cada botón muestra cuántas hay y la app recuerda tu elección. En el detalle de una sesión, **Lo que hicieron los subagentes** junta a los que ya terminaron, con cuántas acciones hicieron, cuánto tardaron y su último mensaje; arriba quedan solo los que siguen trabajando.

Usá Claude Code como siempre: las sesiones aparecen solas. Diagnóstico: `huddle.exe status`. Si los hooks de Claude Code faltan, están incompletos o desactivados (`disableAllHooks`), la interfaz lo avisa arriba con el comando para arreglarlo.

**Idioma:** la interfaz, la página de acceso del celular y el menú de la bandeja están en español e inglés. Se usa inglés cuando el idioma del navegador (o de Windows, para la bandeja) empieza con `en`; en cualquier otro caso, español. Para forzar uno en la interfaz, guardá `huddle.lang` = `es` o `en` en el `localStorage` del navegador.

## Mantenimiento y diagnóstico

Todos estos comandos se ejecutan con `huddle.exe` desde una consola (en Linux y macOS, `huddle`).

**`huddle doctor [--fix] [--yes]`** muestra lo mismo que `huddle status` y después revisa:

- que el programa que ejecutan los hooks exista y sea el instalado, y que los hooks tengan los argumentos (`args`) esperados y sean asíncronos (`async`);
- `disableAllHooks` en `settings.json`;
- que esté instalado WebView2 (solo Windows);
- el token;
- la base de datos con `PRAGMA quick_check` (la abre en solo lectura: nunca la migra ni la modifica);
- el tamaño del spool y si tiene archivos dañados;
- si el puerto está ocupado por otro programa.

Termina con código 1 si encuentra problemas. Con `--fix` vuelve a registrar los hooks (muestra los cambios y pide confirmación; `--yes` no pregunta; antes guarda una copia de `settings.json`) y aparta los archivos dañados del spool en `spool\bad` (no los borra). Si encuentra `"disableAllHooks": true`, pregunta antes de quitarlo, porque esa opción apaga también los hooks de otros programas y al quitarla vuelven a correr todos (antes guarda una copia de `settings.json`). WebView2 no lo instala: explica cómo bajarlo de Microsoft.

**`huddle diagnostics --export [--out ARCHIVO.zip]`** arma un zip para pedir ayuda, por defecto en la carpeta `diagnostics` de los datos. Contiene la versión, el sistema, el resultado de `huddle doctor`, los logs y `config.json`. **No** incluye el token, los códigos del modo `--lan`, la base, el spool ni las copias de seguridad, así que no lleva eventos ni prompts. Las rutas fuera de la carpeta de datos se reemplazan por `<ruta>` (las de Claude Code y del programa, por `<claude>` y `<programa>`). Agent Huddle no lo envía a ningún lado: lo revisás y lo compartís vos.

**Copia de seguridad:** `huddle backup [--dir CARPETA]` guarda una copia consistente de la base en `backups\huddle-backup-<fecha>.db`. Funciona con la app abierta. También está el botón **Hacer una copia ahora** en la ayuda («?») de la app, solo en la PC. Estas copias no se borran solas.

**Restaurar:** `huddle restore [--yes] ARCHIVO` vuelve a una copia. Antes de tocar nada:

1. Se niega si Agent Huddle está abierto (o si otro programa usa su puerto): cerralo con «Salir» en la bandeja.
2. Valida la copia: tiene que pasar `quick_check` y ser de esta versión o de una anterior. Una copia de una versión más nueva se rechaza.
3. Pide confirmación (salvo `--yes`) y guarda la base actual en `backups\huddle-before-restore-<fecha>.db`. Si la base actual está dañada y no se puede copiar, se mueve ahí tal cual. Nunca se borra sin copia.

Si la copia es de un esquema anterior, se actualiza (con su copia previa) al abrir Agent Huddle.

### Verlo desde el celular (opcional, misma red Wi-Fi)

En Windows, elegí «Permitir verlo desde el celular» en el instalador. Después, en la app de la PC, andá a **Ajustes → Celular** (o «Acceso desde el celular…» en el menú del ícono de la bandeja) y tocá **Conectar un celular**: aparece un **QR**. Escanealo con la cámara del celular, conectado al mismo Wi-Fi, y entrás directo, sin tipear la dirección ni el código.

El QR sirve **una sola vez** y **vence a los 5 minutos**: una foto vieja del QR no sirve para entrar. Generar otro, cambiar el código o desconectar un dispositivo invalida el QR anterior. Si la cámara no lo lee, debajo del QR está la dirección para abrirla a mano.

También podés entrar con el código de acceso. Desde una consola, o en Linux y macOS:

```powershell
huddle.exe serve --lan
```

La consola muestra la dirección (`http://<IP-de-la-PC>:7357`) y un **código de acceso** de 8 caracteres. Abrí esa dirección en el celular e ingresá el código; cada dispositivo lo pide una vez cada 30 días y recibe su propia sesión. Si Windows pregunta por el firewall, permití el acceso solo en redes **privadas**.

Garantías del modo `--lan`:

- solo acepta direcciones de red privada;
- los hooks se siguen aceptando únicamente desde la propia PC;
- 5 códigos incorrectos bloquean esa IP 5 minutos; las demás IP no se ven afectadas (así nadie en la red puede dejar afuera al celular real);
- un QR usado, vencido o inválido cuenta como intento fallido para ese bloqueo;
- en la app de la PC, **Ajustes → Celular** muestra el código, los dispositivos vinculados y permite **desconectar** uno (los demás siguen conectados) o **cambiar el código** (los ya vinculados siguen conectados; los nuevos necesitan el código nuevo). Esto solo funciona desde la PC, nunca desde el celular.

La conexión es **HTTP sin cifrar**: usalo solo en un Wi-Fi de confianza. Para cambiar el código usá **Ajustes → Celular** en la app.

## Configuración

Opcional, en `config.json` dentro de la carpeta de datos (ver [`config.example.json`](../config.example.json)):

| Clave | Valor por defecto | Descripción |
|---|---|---|
| `port` | `7357` | Puerto local. |
| `listen` | `"127.0.0.1"` | Solo se admite `127.0.0.1`. Para la red local se usa `serve --lan`. |
| `retention_days` | `30` | Días que se guardan los eventos y las sesiones cerradas. |
| `auto_update` | `true` | Windows: la app busca sola las versiones nuevas, las descarga y verifica, y avisa (se instalan al confirmar o al salir). `false` lo apaga («No buscar actualizaciones»); seguís pudiendo usar «Buscar actualizaciones» o `huddle.exe update`. |
| `update_channel` | — | `"stable"`: solo versiones finales. `"beta"`: también prereleases (`-rc`). Una release marcada *prerelease* en GitHub nunca llega a `stable`, aunque su tag no tenga sufijo. Sin la clave (o con otro valor), se deduce como antes: desde una versión final, `stable`; desde una prerelease, `beta`. |
| `ui` | — | Preferencias de la interfaz. `ui.hidden_providers` es la lista de proveedores ocultos (ver «Proveedores» abajo); `order` y `hidden` son de la interfaz anterior y la actual no los usa. |

Variables de entorno: `AGENT_HUDDLE_HOME` (otra carpeta de datos), `AGENT_HUDDLE_PORT` (otro puerto) y `CLAUDE_CONFIG_DIR` (la de Claude Code).

### Proveedores

El botón **Proveedores** de la cabecera (o **Proveedores…** en el menú de la bandeja) muestra los proveedores de agentes que esta versión sabe leer. Solo aparecen los que tienen un adaptador incluido; hoy es Claude Code. Para cada uno se ve el estado del adaptador, las versiones probadas, si los hooks están instalados, el último evento recibido y qué puede ver Agent Huddle, con la nota de cada limitación y dónde se verificó. Las funciones de control (aprobar, denegar, pausar, interrumpir, enviar mensajes) figuran como desactivadas. Si desmarcás **Mostrar en el panel**, las sesiones de ese proveedor dejan de aparecer en el panel, en «Te necesitan» y en la actividad, pero sus eventos se siguen recibiendo y guardando; al volver a marcarlo reaparecen. **Ver cómo instalar los hooks** solo muestra el comando `huddle install-hooks`: la interfaz nunca modifica `settings.json`. Un proveedor nuevo se agrega con un adaptador en el código (ver [`ARQUITECTURA.md`](ARQUITECTURA.md)).

## Datos y privacidad

Carpeta de datos: `%LOCALAPPDATA%\AgentHuddle` en Windows, o `~/.local/share/agent-huddle` en Linux y macOS.

| Archivo | Contenido |
|---|---|
| `huddle.db` | Base SQLite: **solo metadatos** (herramienta, archivo, comando recortado y redactado, resultado, duración). |
| `token` | Clave aleatoria que usan los hooks para enviar eventos. |
| `lan-code`, `lan-devices.json` | Código de acceso y dispositivos vinculados del modo `--lan`: por dispositivo, el hash SHA-256 de su sesión (nunca la cookie), la IP con la que ingresó, la fecha y una etiqueta corta del navegador (por ejemplo «Android · Chrome»). `lan-secret`, de versiones anteriores, ya no se usa. |
| `spool/` | Eventos pendientes mientras Huddle estaba cerrado (como máximo 50.000). Los que no se pueden cargar tras 3 intentos pasan a `spool/bad/`. |
| `logs/` | Registro de la app (`huddle.log`, hasta 5 archivos de 1 MB) y del actualizador (`update.log`: búsqueda, descarga, verificación, rechazos con su motivo e instalación; misma rotación). Solo mensajes del sistema: nunca prompts, comandos ni contenido. Es lo primero que conviene mirar si algo falla. |
| `backups/` | Copias de `huddle.db`: las hechas antes de cada actualización del esquema de la base (`huddle-schema<N>-<fecha>.db`, las 3 últimas) y antes de cada actualización del programa (`huddle-<versión>.db`, las 3 últimas); las de `huddle backup` o del botón (`huddle-backup-*`) y la base reemplazada por `huddle restore` (`huddle-before-restore-*`), que no se borran solas. Si una actualización vuelve atrás, la base que usó la versión fallida queda junto a `huddle.db` como `huddle.failed-<fecha>.db` (no se borra). |
| `diagnostics/` | Zips de `huddle diagnostics --export`. |
| `huddle.corrupt-<fecha>.db` | Solo si la base estaba dañada: Huddle la aparta (no la borra), empieza una nueva y te avisa. |
| `updates/` | Instalador descargado y verificado, esperando a que confirmes o salgas (se borra después de usarlo). |
| `webview2/` | Perfil de la ventana de la app (WebView2). |

Huddle **nunca** guarda el contenido de archivos ni las salidas de las herramientas: el hook los descarta antes de enviar el evento. Además intenta redactar claves, tokens y contraseñas. La redacción es por patrones y puede no detectarlo todo. Los datos se borran pasados `retention_days`. Nada sale de tu PC.

## Cómo funciona

```
Claude Code ──hook async (exec, sin shell)──► huddle hook ──► 127.0.0.1:7357 ──► SQLite + reglas ──► UI (SSE)
                                                  └── si Huddle está cerrado ──► spool ──┘
```

- **Cero tokens adicionales**: no usa hooks `prompt` ni `agent`, ni llama a ningún modelo.
- **No altera a Claude**: los hooks son asíncronos, no producen salida y siempre terminan con `exit 0`.
- **Confirmado vs. inferido**: por ejemplo, la relación padre→subagente se muestra *inferida* hasta que Claude Code la confirma.

Arquitectura: [docs/ARQUITECTURA.md](ARQUITECTURA.md) · Decisiones: [docs/ADR.md](ADR.md) · Seguridad: [SECURITY.md](../SECURITY.md) · Contribuir: [CONTRIBUTING.md](../CONTRIBUTING.md)

## Ícono

El ícono (agentes de distintos colores reunidos en ronda) está en [`assets/branding/`](../assets/branding/) en SVG, PNG e ICO. En Windows va embebido en `huddle.exe` y `huddlew.exe` junto con los datos de versión y el manifiesto de la app (`cmd/huddle/winres/huddle.manifest`: escalado DPI `PerMonitorV2` y controles comunes v6); para regenerarlo: `scripts/gen-winres.sh` (necesita `windres` de MinGW, por ejemplo `apt install binutils-mingw-w64-x86-64`). Después de cambiar el `.rc`, el manifiesto o el ícono hay que regenerar y subir `cmd/huddle/rsrc_windows_amd64.syso`; si no, el ejecutable sigue con los recursos anteriores.
