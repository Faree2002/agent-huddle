<p align="center"><img src="assets/branding/agent-huddle-512.png" alt="" width="96" height="96"></p>

<h1 align="center">Agent Huddle</h1>

<p align="center">
Consola local para supervisar en tiempo real a tus agentes de IA (hoy <b>Claude Code</b>) <b>sin gastar ni un token extra</b>.
</p>

<p align="center">
<a href="https://github.com/Faree2002/agent-huddle/actions/workflows/ci.yml"><img src="https://github.com/Faree2002/agent-huddle/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/licencia-MIT-blue.svg" alt="Licencia MIT"></a>
<img src="https://img.shields.io/badge/Go-1.26-00ADD8.svg" alt="Go 1.26">
<img src="https://img.shields.io/badge/Windows%20%C2%B7%20Linux%20%C2%B7%20macOS-lightgrey.svg" alt="Windows, Linux, macOS">
</p>

<p align="center"><a href="README.en.md">English</a> · <a href="CHANGELOG.md">Cambios</a> · <a href="docs/ARQUITECTURA.md">Arquitectura</a></p>

![Consola de Agent Huddle: un permiso pendiente, tests fallando en bucle, subagentes trabajando y la actividad en vivo](docs/media/consola.png)

<sub>Capturas hechas con datos de demostración enviados por el hook real.</sub>

Cuando tenés varias sesiones de Claude Code abiertas (con subagentes, worktrees y tareas en segundo plano) es fácil no ver que una está esperando permiso hace diez minutos o que otra repite el mismo test fallido. Agent Huddle lo junta todo en una sola pantalla, en la PC o en el celular.

No usa modelos de IA para supervisar: escucha los [hooks](https://code.claude.com/docs/en/hooks) que Claude Code ya ejecuta, aplica reglas locales y muestra el estado en `http://127.0.0.1:7357`. Es un solo ejecutable en Go, sin servicios en la nube y sin dependencias de C.

> **Estado: observación (v0.4).** Huddle muestra lo que hacen tus agentes, pero no aprueba permisos ni pausa ni cancela: esas funciones están desactivadas hasta pasar una auditoría propia. Hoja de ruta: [docs/ETAPAS.md](docs/ETAPAS.md).

## Qué hace

- **Necesita tu atención**, arriba de todo: permisos y preguntas pendientes, herramientas que fallan en bucle, errores de API y **procesos perdidos** (Claude se cerró sin avisar). Si hay algo, el ícono de la pestaña se pone naranja.
- **Agentes en vivo**: sesión principal, subagentes y teammates, con la herramienta que están usando y hace cuánto. Agrupados por repositorio Git (los worktrees quedan juntos).
- **Confirmado vs. inferido**: cada dato dice de dónde sale. La relación padre → subagente, por ejemplo, se marca *inferida* hasta que Claude Code la confirma.
- **Detalle bajo demanda** de cada agente, alias y roles propios de Huddle (no tocan a Claude), historial de errores y actividad en vivo.
- **Celular en la red local** con código de acceso (`serve --lan`), y paneles configurables desde **Ajustes**.
- **No pierde eventos**: si Huddle está cerrado, el hook los guarda y se cargan al abrirlo, marcados como *diferidos*.
- **Preparado para varios proveedores**: el núcleo trabaja con eventos canónicos y cada IA entra por un adaptador con su kit de pruebas de conformidad. Claude Code es el primero; el estado de Codex, Gemini CLI, Cursor y Copilot está en [docs/AI_PROVIDER_COMPATIBILITY.md](docs/AI_PROVIDER_COMPATIBILITY.md).

<table>
<tr>
<td width="68%"><img src="docs/media/detalle.png" alt="Detalle de un subagente: tarea asignada, padre verificado, proveedor y capacidades"></td>
<td><img src="docs/media/celular.png" alt="Vista de celular con el panel de atención"></td>
</tr>
<tr>
<td align="center"><sub>Detalle de un subagente, con el origen de cada dato</sub></td>
<td align="center"><sub>Vista de celular</sub></td>
</tr>
</table>

## Instalación y uso

**Windows:** bajá `AgentHuddle-<versión>-windows-amd64.zip` de [Releases](https://github.com/Faree2002/agent-huddle/releases), descomprimilo y abrí **`huddle.exe`**. El instalador copia el programa a tu usuario, te muestra los cambios en la configuración de Claude Code y **pregunta antes de aplicarlos** (con copia de seguridad y sin tocar otros hooks), y crea el acceso directo **Agent Huddle**. Después usás Claude Code como siempre: las sesiones aparecen solas. Para verlo en el celular, en la misma Wi-Fi: `huddle.exe serve --lan`, que muestra la dirección y un código de acceso. Para desinstalar: `huddle.exe uninstall`.

**Desde el código** (Go 1.26+, sin compilador de C; Windows, Linux o macOS): `go build -trimpath -o huddle ./cmd/huddle` y `./huddle setup`.

Más detalle (hooks a mano, configuración, archivos de datos, modo red local): [docs/GUIA.md](docs/GUIA.md).

## Cómo funciona y privacidad

```
Claude Code ──hook async (exec, sin shell)──► huddle hook ──► 127.0.0.1:7357 ──► SQLite + reglas ──► UI (SSE)
                                                  └── si Huddle está cerrado ──► spool ──┘
```

- **Cero tokens y sin efectos en Claude:** no llama a ningún modelo; los hooks son asíncronos, no producen salida y siempre terminan bien.
- **Solo metadatos, solo en tu PC:** herramienta, archivo, comando recortado y con secretos redactados, resultado y duración. Nunca el contenido de archivos ni las salidas. Se borran a los 30 días.
- **Seguro por defecto:** la ingesta solo acepta conexiones locales con token; CSP estricta; el modo celular pide código y bloquea intentos repetidos.
- **Probado:** tests con `-race`, `go vet`, staticcheck y un kit de conformidad para adaptadores en cada push. Compatible con Claude Code 2.1.325 y 2.1.332.

[Arquitectura](docs/ARQUITECTURA.md) · [Decisiones](docs/ADR.md) · [Seguridad](SECURITY.md) · [Contribuir](CONTRIBUTING.md) · [Cambios](CHANGELOG.md)

## Licencia

[MIT](LICENSE) © 2026 Fabricio Pereira. El ícono está en [`assets/branding/`](assets/branding/).
