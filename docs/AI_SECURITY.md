# Seguridad en la arquitectura multi-IA (propuesta)

> **Estado: propuesta para revisión.** Complementa [SECURITY.md](../SECURITY.md) y [SECURITY_AUDIT.md](historial/SECURITY_AUDIT.md).

Sumar proveedores **no puede debilitar** ninguno de los controles existentes. Cada adaptador hereda las mismas reglas y algunas nuevas, propias de tener varias fuentes de eventos.

## 1. Principios heredados (obligatorios para todo adaptador)

| Control | Dónde se aplica |
|---|---|
| Validación de entradas y límites de tamaño (stdin ≤ 16 MB; campos recortados) | Hook (`Slim`) y núcleo |
| Descartar contenido de archivos y salidas de herramientas | Hook (`Slim`), antes de red o disco |
| Redacción de secretos | Hook y núcleo (doble capa) |
| Nunca ejecutar comandos derivados de un evento | Adaptadores. `Normalize` es una función pura. |
| Ingesta solo local, con token; nunca alcanzable desde la red | Núcleo (sin cambios) |
| Aislamiento de datos por usuario del sistema (carpeta 0700, archivos 0600) | Núcleo (sin cambios) |
| Retención (30 días por defecto) | Núcleo (sin cambios) |
| Hook silencioso, `exit 0`, sin salida que el agente pueda leer | Hook genérico |

## 2. Riesgos nuevos y su mitigación

| Riesgo | Descripción | Mitigación |
|---|---|---|
| **Atribución errónea de proveedor** | Codex importa hooks de Claude, y Copilot CLI lee el `.claude/settings.json` del repo: eventos de una herramienta pueden llegar por la configuración de otra. | `--provider` explícito, verificación de forma (`CheckShape`), estado `provider_mismatch` visible y nunca mezclado. |
| **Colisión de identificadores** | Dos proveedores con el mismo `session_id`. | Claves internas compuestas `(provider, session_id)`. |
| **Suplantación de eventos** | Un proceso local con el token podría enviar eventos falsos con cualquier `provider`. | Igual que hoy: el token protege contra la web y la red, no contra malware con tu usuario (fuera del modelo de amenazas). Los eventos solo afectan a la visualización; no disparan acciones. |
| **Latencia en hooks síncronos** | Un hook lento frena a Gemini, Copilot o Cursor en cada herramienta: degrada el servicio y "modifica a la IA". | Modo `SpoolFirst` sin red; presupuesto < 50 ms medido en el kit de conformidad. |
| **Hook en carpetas de proyectos no confiables** | Los proveedores que leen hooks del repo (Copilot `.github/hooks`, Gemini `.gemini/settings.json`) ejecutarían lo que alguien commiteó. | Huddle instala **solo** en la configuración de **usuario**, nunca en archivos del repositorio. Respeta los mecanismos de confianza de cada proveedor y no los evita. |
| **Saltear la aprobación de hooks** | Escribir el hash de confianza de Codex o Gemini para que el hook corra sin que el usuario lo apruebe. | **Prohibido.** El instalador informa `requires_config` y le explica al usuario cómo aprobarlo. |
| **Configuración corrupta de otra herramienta** | El instalador edita archivos que no son de Huddle (TOML de Codex, JSON de Gemini o Copilot). | Motor común: backup, escritura atómica, aborta ante formato inválido, solo toca entradas marcadas, `--dry-run`. Tests con configuraciones reales anonimizadas. |
| **Comillado de comandos** | Proveedores sin forma exec (Codex `commandWindows`, Gemini `command`) interpretan el comando con una shell. | Comillado probado para rutas con espacios y caracteres especiales; forma exec siempre que exista; la ruta del exe se valida (absoluta, sin saltos de línea). |
| **Payloads hostiles o versiones nuevas** | Campos con tipos inesperados, anidamientos profundos o tamaños enormes. | Parseo tolerante con límites de profundidad; `unknown` en vez de error; fuzzing de `Normalize` en el kit. |
| **Telemetría como fuente secundaria** | OTel puede incluir prompts si el usuario lo activó en el proveedor. | Fuera de la etapa 2. Si se agrega, se aplica la misma lista blanca de `metadata` y se ignoran los atributos de contenido. |
| **Proveedores en la nube** | Copilot cloud agent y similares no pueden llegar a `127.0.0.1`. | Marcados **No compatible**. No se abre Huddle a internet para soportarlos. |

## 3. Capacidades de control (etapa 4)

Cualquier función que envíe instrucciones, apruebe, pause o interrumpa agentes:

1. Empieza **deshabilitada** (`unavailable`) aunque el proveedor la soporte.
2. Requiere una **auditoría de seguridad independiente** por proveedor. Como mínimo debe cubrir:
   - quién puede disparar la acción (local, `--lan` o nadie);
   - qué pasa si Huddle no responde (fail-safe: nunca auto-aprobar);
   - CSRF y suplantación desde la UI;
   - registro de auditoría de cada intervención (qué, quién, cuándo, resultado real).
3. Se habilita por proveedor y por nivel (Observar / Intervenir / Controlar), como se definió en la etapa 1.
4. **Nunca** desde el modo `--lan` sin una revisión adicional de autenticación (hoy es HTTP sin cifrar).

## 4. Checklist de seguridad para un adaptador nuevo

- [ ] `Slim` descarta todos los campos de contenido del proveedor (lista documentada) y pasa el test de fuga.
- [ ] `Normalize` es pura (sin E/S) y pasa el fuzzing.
- [ ] `CheckShape` rechaza los payloads de los demás proveedores.
- [ ] El instalador solo escribe en la configuración de usuario documentada, con backup y `--dry-run`.
- [ ] No evita mecanismos de confianza del proveedor.
- [ ] Comandos en forma exec o con comillado probado (Windows y Unix).
- [ ] Hooks síncronos → `SpoolFirst` y presupuesto < 50 ms verificado.
- [ ] Ninguna capacidad `control.*` habilitada.
- [ ] Fixtures anonimizados, sin secretos (pasan `gitleaks`).
