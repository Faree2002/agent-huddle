# Agent Huddle

Centro de operaciones local para supervisar agentes de **Claude Code** en tiempo real, **sin consumir tokens adicionales**.

Huddle no usa modelos para supervisar: escucha los hooks que Claude Code ya ejecuta, aplica reglas locales y muestra el estado en una web en `http://127.0.0.1:7357`.

> Estado: **Etapa 1 — núcleo de observación**. Huddle observa; todavía no aprueba, pausa ni cancela. Ver [docs/ETAPAS.md](docs/ETAPAS.md).

## Instalación en Windows

1. Copiá `huddle.exe` a una carpeta fija, por ejemplo `C:\Tools\AgentHuddle\huddle.exe`. **No lo muevas después**: los hooks guardan esa ruta (si lo movés, volvé a correr el paso 2).
2. Registrá los hooks (hace backup de tu `settings.json` y no toca nada más):
   ```powershell
   C:\Tools\AgentHuddle\huddle.exe install-hooks --dry-run   # ver qué cambiaría
   C:\Tools\AgentHuddle\huddle.exe install-hooks
   ```
3. Iniciá Huddle y abrí el navegador:
   ```powershell
   C:\Tools\AgentHuddle\huddle.exe serve --open
   ```
4. Usá Claude Code como siempre. Las sesiones aparecen solas.

### Verlo desde el celular (misma red Wi-Fi)

```powershell
C:\Tools\AgentHuddle\huddle.exe serve --lan
```

La consola muestra la dirección (`http://<IP-de-la-PC>:7357`) y un **código de acceso** de 8 caracteres. Abrí esa dirección en el navegador del celular e ingresá el código (una vez cada 30 días por dispositivo). Si Windows pregunta por el firewall, permití el acceso en redes **privadas**.

Sin `--lan`, Huddle solo responde en la propia PC. Con `--lan`: los hooks siguen aceptándose solo desde la PC, 5 códigos incorrectos bloquean ese dispositivo 5 minutos, y solo se aceptan direcciones de red privada. La conexión es HTTP sin cifrar: usalo en un Wi-Fi de confianza. Para cambiar el código, borrá `lan-code` en la carpeta de datos.

Diagnóstico: `huddle.exe status`. Desinstalar hooks: `huddle.exe uninstall-hooks`.

Datos en `%LOCALAPPDATA%\AgentHuddle` (base SQLite, token, spool). Si Huddle está cerrado, los eventos se guardan en el spool y se cargan al abrirlo (marcados como **diferidos**).

## Cómo funciona

```
Claude Code ──hook async (exec, sin shell)──► huddle.exe hook ──► 127.0.0.1:7357 ──► SQLite + reglas ──► UI (SSE)
                                                   └─ si Huddle está cerrado ─► spool ─┘
```

- **0 tokens adicionales**: no hay hooks `prompt`/`agent`, ni llamadas a modelos.
- **No altera a Claude**: hooks asíncronos, sin salida, siempre `exit 0`.
- **Solo metadatos**: herramienta, comando/archivo (recortado y con secretos redactados), resultado, duración. Nunca contenidos de archivos ni salidas completas; el detalle completo queda en el transcript de Claude.
- **Confirmado vs. inferido**: p. ej., la relación padre→subagente se marca *inferida* hasta que Claude Code la confirma.

Arquitectura completa: [docs/ARQUITECTURA.md](docs/ARQUITECTURA.md).

## Desarrollo

Requiere Go 1.26+ (el toolchain se descarga solo).

```bash
go test ./...
go build -o huddle ./cmd/huddle                                   # Linux/macOS
GOOS=windows GOARCH=amd64 go build -ldflags "-s -w" -o huddle.exe ./cmd/huddle
```
