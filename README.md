<p align="center"><img src="assets/branding/agent-huddle-512.png" alt="" width="96" height="96"></p>

<h1 align="center">Agent Huddle</h1>

<p align="center">
Consola local para supervisar en tiempo real a tus agentes de IA (<b>Claude Code</b> y, en prueba, <b>Codex</b>, <b>Gemini CLI</b> y <b>Copilot CLI</b>) <b>sin gastar ni un token extra</b>.
</p>

<p align="center">
<a href="https://github.com/Faree2002/agent-huddle/actions/workflows/ci.yml"><img src="https://github.com/Faree2002/agent-huddle/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/licencia-MIT-blue.svg" alt="Licencia MIT"></a>
<img src="https://img.shields.io/badge/Go-1.26-00ADD8.svg" alt="Go 1.26">
<img src="https://img.shields.io/badge/Windows%20%C2%B7%20Linux%20%C2%B7%20macOS-lightgrey.svg" alt="Windows, Linux, macOS">
</p>

<p align="center"><a href="README.en.md">English</a></p>

![Agent Huddle: las sesiones sentadas alrededor de una mesa; la que te necesita levanta la mano, y al lado está el aviso con el botón «Ir a la sesión»](docs/media/consola.png)

<sub>Capturas hechas con datos de demostración enviados por el hook real.</sub>

Cuando tenés varias sesiones de Claude Code abiertas (con subagentes, worktrees y tareas en segundo plano) es fácil no ver que una está esperando permiso hace diez minutos o que otra repite el mismo test fallido. Agent Huddle lo junta todo en una sola pantalla, en la PC o en el celular.

No usa modelos de IA para supervisar: escucha los [hooks](https://code.claude.com/docs/en/hooks) que Claude Code ya ejecuta, aplica reglas locales y muestra el estado en su propia ventana de escritorio (y en el celular, si querés). Es un solo ejecutable en Go, sin servicios en la nube y sin dependencias de C.

> **Estado: observación.** Huddle muestra lo que hacen tus sesiones, pero no aprueba sus permisos ni las pausa ni las cancela: esas funciones están desactivadas hasta pasar una auditoría propia.
>
> **Versiones:** la última publicada es la **1.0.0**. Lo marcado con **[1.1]** es parte de la 1.1.0, que está en preparación y todavía no se puede descargar de Releases.

## Qué hace

- **[1.1] Inicio es una mesa redonda**: cada sesión abierta es un personaje con el color de su IA, y las que te necesitan levantan la mano. Con más de seis, las que no te necesitan se agrupan. En la 1.0.0, Inicio es una frase y una tarjeta por sesión.
- **Te necesitan**: permisos y preguntas pendientes, herramientas que fallan en bucle, errores de API y sesiones que **se cerraron sin avisar**, cada una explicada en palabras («Pide permiso para ejecutar un comando») y con el botón **Ir a la sesión**, que trae al frente la terminal o VS Code donde corre (en Windows y Mac; en Mac trae al frente la app, no la pestaña exacta). **[1.1]** Si la sesión corre en la app de Claude, se abre esa misma sesión.
- **Qué hace cada sesión**: qué está haciendo ahora («Ejecutando un comando: npm test»), sus ayudantes (subagentes y teammates) y cuánto lleva. **[1.1]** La lista se agrupa por lo que necesita cada una y, en pantallas anchas, el detalle queda al lado; la barra lateral muestra los proyectos y los límites de uso informados.
- **Confirmado vs. inferido**: cada dato dice de dónde sale. La relación padre → subagente, por ejemplo, se marca *inferida* hasta que Claude Code la confirma.
- **Detalle de cada sesión**: quiénes trabajan en ella, el historial de cada agente, alias y roles propios de Huddle (no tocan a Claude) y los datos técnicos. **Actividad** muestra lo que va pasando en vivo y los errores.
- **Avisos de Windows**: si un agente espera tu permiso o tu respuesta y no estás mirando Agent Huddle, te llega un aviso; al tocarlo se abre esa sesión. No muestra el comando y se apaga en Ajustes → Avisos.
- **Celular en la red local** (`--lan`): escaneás un QR desde la PC y entrás directo, o usás el código de acceso.
- **No pierde eventos**: si Huddle está cerrado, el hook los guarda y se cargan al abrirlo, marcados como *diferidos*.
- **Mantenimiento sin terminal**: en Ajustes podés hacer una copia del historial, volver a una y revisar la instalación. Antes de reparar algo te muestra qué va a cambiar y te pide confirmación.
- **Preparado para varios proveedores**: el núcleo trabaja con eventos canónicos y cada IA entra por un adaptador con su kit de pruebas de conformidad. Lee Claude Code y, en forma experimental, Codex, Gemini CLI y GitHub Copilot CLI. Cada una se conecta con `huddle install-hooks --provider codex`, `gemini-cli` o `copilot-cli`, sin poner ninguna cuenta. **[1.1]** También con un botón en Ajustes → Proveedores, que antes de cambiar algo te muestra el archivo y los cambios. Codex además pide aprobarlo: en su app, en Ajustes → Hooks; en la terminal, con `/hooks`. Gemini y Copilot esperan a cada hook, así que cada paso puede tardar unas décimas de segundo más.
- **Límites de uso**: muestra lo que informa cada herramienta, sin estimar. Codex se consulta con un botón (o `huddle limits codex`); el porcentaje de Claude Code (planes Pro, Max y Ultra) se activa con `huddle limits claude on`, que usa su barra de estado solo si no tenés una propia.
- **[1.1] Reparto de tareas (opcional, experimental, Windows)**: escribís una tarea en la pantalla **Tareas**, o te la propone Claude desde sus propias sesiones. Aprobás cada una en un cuadro de Windows, y Codex o Gemini la hacen en una copia aparte del proyecto, que sale del último commit. En esa misma pantalla ves la respuesta y los cambios. Agent Huddle no inicia Claude, y nunca aplica ni sube los cambios. Viene apagado: se enciende en Ajustes → Reparto de tareas.
  - **Quién hace cada trabajo:** elegís Codex o Gemini para código y para textos, y Codex o Nano Banana para imágenes. Si no elegís, va todo a Codex. Podés cambiar la IA de una tarea antes de aprobarla.
  - **Gemini** se activa aparte: Agent Huddle baja el programa oficial de Google y vos solo iniciás sesión en el navegador.
  - **Nano Banana** (imágenes de Google) también se activa aparte, con tu propia clave de API, y cuesta plata: unos US$ 0,04 por imagen, que Google le cobra a tu clave. Hace imágenes nuevas a partir del texto del pedido; no ve ni edita archivos del proyecto.
  - **Antes de aprobar:** las IAs se equivocan, así que revisá los cambios antes de usarlos. Codex puede leer otros archivos de tu PC y usar la red. Google recibe lo que Gemini lee del proyecto y, según tu cuenta, su personal puede verlo: no lo uses con datos confidenciales. Los límites de cada uno están en [Seguridad](SECURITY.md).
  - **Qué se probó:** con Codex, el recorrido con los programas reales de Claude y Codex, pero con modelos simulados. Con Gemini, una tarea completa en una instalación real, antes de los últimos cambios. Falta probar en Windows con cuentas reales las tareas de Codex, sobre todo las imágenes, el formulario de Tareas, una imagen real con Nano Banana y el cierre de la sesión de Google al borrar Gemini o desinstalar.

<table>
<tr>
<td width="68%"><img src="docs/media/detalle.png" alt="Detalle de una sesión: quiénes trabajan en ella, qué hace cada uno y su historial"></td>
<td><img src="docs/media/celular.png" alt="Vista de celular con lo que te necesita"></td>
</tr>
<tr>
<td align="center"><sub>Detalle de una sesión y sus ayudantes</sub></td>
<td align="center"><sub>Vista de celular</sub></td>
</tr>
</table>

## Instalación y uso

**Windows:** bajá **`AgentHuddle-Setup-<versión>.exe`** de [Releases](https://github.com/Faree2002/agent-huddle/releases) y ejecutalo. Es un asistente que no pide permisos de administrador: te muestra los cambios en la configuración de Claude Code y **pregunta antes de aplicarlos** (con copia de seguridad y sin tocar otros hooks), y crea **Agent Huddle** en el menú Inicio. Se abre en su propia ventana y, al cerrarla, sigue en la bandeja del sistema. Después usás Claude Code como siempre: las sesiones aparecen solas. Para actualizar no hace falta desinstalar: la app descarga y verifica la versión nueva, te avisa y la instala cuando confirmás o al salir (o ejecutás el Setup.exe nuevo encima). Para desinstalar: *Configuración → Aplicaciones → Agent Huddle* (por defecto conserva tu historial; podés pedir que lo borre).

**Mac (experimental):** bajá de [Releases](https://github.com/Faree2002/agent-huddle/releases) el archivo `macos-arm64` (Apple Silicon) o `macos-amd64` (Intel), descomprimilo y, en una terminal dentro de esa carpeta, ejecutá `./huddle setup`. Crea **Agent Huddle** en la carpeta Aplicaciones de tu usuario; al abrirla, la interfaz aparece en el navegador, y se cierra con *Salir* desde el Dock. No tiene ícono de bandeja, y las versiones nuevas se instalan a mano. El programa no está firmado con una cuenta de Apple: si macOS lo bloquea, permitilo en *Ajustes del Sistema → Privacidad y seguridad → Abrir igualmente*.

**[1.1] Mac sin terminal (macOS 12 o posterior):** un solo archivo para Apple Silicon e Intel, que termina en `-macos.zip`: lo descomprimís y abrís **Instalar Agent Huddle**. Tampoco está firmado, así que la primera vez hay que permitirlo igual que arriba. No cambia la configuración de tus IAs: después las conectás en Ajustes → Proveedores.

**Desde el código** (Go 1.26+, sin compilador de C; Windows, Linux o macOS): `go build -trimpath -o huddle ./cmd/huddle` y `./huddle setup`.

Los comandos `huddle …` se escriben en una terminal. El instalador no agrega `huddle` al PATH: si la terminal no lo encuentra, usá la ruta completa del programa (en Windows, `%LOCALAPPDATA%\Programs\AgentHuddle\huddle.exe`). **[1.1]** La app ya los muestra con esa ruta, listos para copiar.

## Cómo funciona y privacidad

```
Claude Code ──hook async (exec, sin shell)──► huddle hook ──► 127.0.0.1:7357 ──► SQLite + reglas ──► ventana (SSE)
                                                  └── si Huddle está cerrado ──► spool ──┘
```

- **Cero tokens y sin efectos en Claude:** no llama a ningún modelo; los hooks de Claude Code son asíncronos, no producen salida y siempre terminan bien. La única excepción es el reparto de tareas **[1.1]**, que viene apagado: cada tarea que aprobás gasta uso de la IA que la hace y, si la propuso Claude, también de su sesión.
- **Resúmenes, no contenidos, y en tu PC:** guarda la herramienta, el archivo, el comando, el resultado y la duración, y también un recorte (hasta 500 caracteres) de lo que le escribís al agente, de su mensaje final y de los errores. Los secretos se redactan por patrones, sin garantía de detectar todos. No guarda el contenido de los archivos ni las salidas completas. Se borra a los 30 días.
- **Sin nube propia:** Agent Huddle no envía tu historial a ningún lado. En Windows consulta GitHub para buscar versiones nuevas; se apaga en Ajustes → Actualizaciones. **[1.1]** Si usás el reparto de tareas, la IA que hace cada tarea recibe el pedido y lo que lee del proyecto; las tareas que dejaron cambios se conservan hasta que las borres.
- **Seguro por defecto:** la ingesta solo acepta conexiones locales con token; CSP estricta; el modo celular pide código y bloquea intentos repetidos.
- **Probado:** tests con `-race`, `go vet`, staticcheck y un kit de conformidad para adaptadores en cada push. Compatible con Claude Code 2.1.325 y 2.1.332; Codex 0.154.0, Gemini CLI 0.45.2 y Copilot CLI 1.0.69 (experimentales).

[Seguridad](SECURITY.md)

## Proyecto independiente

Agent Huddle es un proyecto independiente: no es de Anthropic, OpenAI, Google ni GitHub, ni está avalado por esas empresas. Cada IA trabaja con su programa oficial y con tu propia cuenta. El uso corre por tu cuenta y se rige por tus términos con cada empresa. Claude y Claude Code son marcas de Anthropic; los demás nombres son marcas de sus dueños.

## Licencia

[MIT](LICENSE) © 2026 Fabricio Pereira. El ícono está en [`assets/branding/`](assets/branding/).
