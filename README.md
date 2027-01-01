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

![Agent Huddle: arriba, en una frase, cuántas sesiones te necesitan; abajo, una tarjeta por sesión que explica qué está haciendo, con el botón «Ir a la sesión»](docs/media/consola.png)

<sub>Capturas hechas con datos de demostración enviados por el hook real.</sub>

Cuando tenés varias sesiones de Claude Code abiertas (con subagentes, worktrees y tareas en segundo plano) es fácil no ver que una está esperando permiso hace diez minutos o que otra repite el mismo test fallido. Agent Huddle lo junta todo en una sola pantalla, en la PC o en el celular.

No usa modelos de IA para supervisar: escucha los [hooks](https://code.claude.com/docs/en/hooks) que Claude Code ya ejecuta, aplica reglas locales y muestra el estado en su propia ventana de escritorio (y en el celular, si querés). Es un solo ejecutable en Go, sin servicios en la nube y sin dependencias de C.

> **Estado: observación (v0.5).** Huddle muestra lo que hacen tus agentes, pero no aprueba permisos ni pausa ni cancela: esas funciones están desactivadas hasta pasar una auditoría propia.

## Qué hace

- **Una frase arriba de todo** dice si está todo en orden o cuántas sesiones te necesitan.
- **Te necesitan**: permisos y preguntas pendientes, herramientas que fallan en bucle, errores de API y sesiones que **se cerraron sin avisar**, cada una explicada en palabras («Pide permiso para ejecutar un comando») y con el botón **Ir a la sesión**, que trae al frente la terminal o VS Code donde corre (Windows).
- **Una tarjeta por sesión**, agrupadas por repositorio Git (los worktrees quedan juntos): qué está haciendo ahora («Ejecutando un comando: npm test»), sus ayudantes (subagentes y teammates) y cuánto lleva.
- **Confirmado vs. inferido**: cada dato dice de dónde sale. La relación padre → subagente, por ejemplo, se marca *inferida* hasta que Claude Code la confirma.
- **Detalle de cada sesión**: quiénes trabajan en ella, el historial de cada agente, alias y roles propios de Huddle (no tocan a Claude) y los datos técnicos. El panel **Qué pasó recién** muestra la actividad en vivo y los errores.
- **Avisos de Windows**: si un agente espera tu permiso o tu respuesta y no estás mirando Agent Huddle, te llega un aviso; al tocarlo se abre esa sesión. No muestra el comando y se apaga en Ajustes → Avisos.
- **Celular en la red local** (`--lan`): escaneás un QR desde la PC y entrás directo, o usás el código de acceso.
- **No pierde eventos**: si Huddle está cerrado, el hook los guarda y se cargan al abrirlo, marcados como *diferidos*.
- **Mantenimiento sin terminal**: en Ajustes podés hacer una copia del historial, volver a una y revisar la instalación. Antes de reparar algo te muestra qué va a cambiar y te pide confirmación.
- **Preparado para varios proveedores**: el núcleo trabaja con eventos canónicos y cada IA entra por un adaptador con su kit de pruebas de conformidad. Lee Claude Code y, en forma experimental, Codex, Gemini CLI y GitHub Copilot CLI. Cada una se conecta con un botón en Ajustes → Proveedores (o con `huddle install-hooks --provider codex`, `gemini-cli` o `copilot-cli`), sin poner ninguna cuenta; Codex además pide aprobarlo: en su app, en Ajustes → Hooks; en la terminal, con `/hooks`. Gemini y Copilot esperan a cada hook, así que cada paso puede tardar unas décimas de segundo más.
- **Límites de uso**: muestra lo que informa cada herramienta, sin estimar. Codex se consulta con un botón (o `huddle limits codex`); el porcentaje de Claude Code (planes Pro, Max y Ultra) se activa con `huddle limits claude on`, que usa su barra de estado solo si no tenés una propia.
- **Reparto de tareas (opcional, experimental, Windows)**: escribís un pedido en la pantalla **Tareas**, Claude lo divide y vos cambiás lo que quieras y aprobás el plan en un cuadro de Windows. Codex hace cada parte en una copia aparte del proyecto (o Gemini, si lo activás: Agent Huddle baja el programa oficial de Google y solo iniciás sesión) y ves las respuestas, los cambios y un informe. Claude también puede proponerte tareas desde sus propias sesiones. Nunca los aplica ni los sube. Viene apagado: se enciende en Ajustes → Reparto de tareas.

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

**Mac (experimental, macOS 12 o posterior):** bajá de [Releases](https://github.com/Faree2002/agent-huddle/releases) el archivo que termina en `-macos.zip` (sirve para Apple Silicon e Intel), descomprimilo y abrí **Instalar Agent Huddle**. No está firmado con una cuenta de Apple: la primera vez macOS lo bloquea y hay que permitirlo en *Ajustes del Sistema → Privacidad y seguridad → Abrir igualmente*. Crea **Agent Huddle** en la carpeta Aplicaciones de tu usuario; al abrirla, la interfaz aparece en el navegador, y se cierra con *Salir* desde el Dock. No tiene ícono de bandeja, y las versiones nuevas se instalan a mano.

**Desde el código** (Go 1.26+, sin compilador de C; Windows, Linux o macOS): `go build -trimpath -o huddle ./cmd/huddle` y `./huddle setup`.

Los comandos `huddle …` se escriben en una terminal. El instalador no agrega `huddle` al PATH: Agent Huddle los muestra con la ruta completa, listos para copiar.

## Cómo funciona y privacidad

```
Claude Code ──hook async (exec, sin shell)──► huddle hook ──► 127.0.0.1:7357 ──► SQLite + reglas ──► ventana (SSE)
                                                  └── si Huddle está cerrado ──► spool ──┘
```

- **Cero tokens y sin efectos en Claude:** no llama a ningún modelo; los hooks son asíncronos, no producen salida y siempre terminan bien. La única excepción es el reparto de tareas, que viene apagado: el plan y el informe gastan uso de la cuenta, la clave o el proveedor que tengas en Claude Code, igual que las tareas que Claude propone desde sus sesiones, y cada tarea que aprobás gasta de la IA que la hace.
- **Solo metadatos, solo en tu PC:** herramienta, archivo, comando recortado y con secretos redactados, resultado y duración. Nunca el contenido de archivos ni las salidas. Se borran a los 30 días.
- **Seguro por defecto:** la ingesta solo acepta conexiones locales con token; CSP estricta; el modo celular pide código y bloquea intentos repetidos.
- **Probado:** tests con `-race`, `go vet`, staticcheck y un kit de conformidad para adaptadores en cada push. Compatible con Claude Code 2.1.325 y 2.1.332; Codex 0.154.0, Gemini CLI 0.45.2 y Copilot CLI 1.0.69 (experimentales).

[Seguridad](SECURITY.md)

## Proyecto independiente

Agent Huddle es un proyecto independiente: no es de Anthropic, OpenAI, Google ni GitHub, ni está avalado por esas empresas. Cada IA trabaja con su programa oficial y con tu propia cuenta, clave o proveedor. El uso corre por tu cuenta y se rige por tus términos con cada empresa. Claude y Claude Code son marcas de Anthropic; los demás nombres son marcas de sus dueños.

## Licencia

[MIT](LICENSE) © 2026 Fabricio Pereira. El ícono está en [`assets/branding/`](assets/branding/).
