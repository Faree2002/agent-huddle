# Agent Huddle — Etapas

## Etapa 1 — Núcleo de observación ✅ (esta entrega)

**Objetivo:** recibir eventos reales de Claude Code en tiempo real, registrar sesiones, identificar agentes, agrupar por proyecto y mostrar estados. Cero tokens, sin modificar a Claude.

**Implementado**
- Forwarder de hooks `huddle hook`: asíncrono, forma exec (sin shell en Windows), siempre silencioso; recorta contenido antes de salir del proceso; *spool* cuando Huddle está cerrado.
- `install-hooks` / `uninstall-hooks` / `status`: idempotente, backup, conserva orden y resto de la configuración, `--dry-run`.
- Normalización solo de metadatos + redacción de secretos (claves API, tokens, Bearer, JWT, credenciales en URL, `password=`…).
- Máquina de estados por reglas: trabajando, ejecutando herramienta, esperando permiso, esperando respuesta, finalizado, error de API, cerrada, **proceso perdido** (verificado con el SO).
- Relaciones padre→subagente: *inferida* al iniciar, *verificada* con `tool_response.agentId`.
- Solicitudes observadas (permisos y preguntas) con resolución confirmada o inferida.
- Agrupación por raíz Git (worktrees juntos) o por directorio.
- Tolerancia a desorden de eventos asíncronos (no retrocede el estado).
- UI: contadores, árbol de proyectos, cola de intervención (solo lectura), tabla de agentes jerárquica, errores y bloqueos, actividad en vivo, detalle del agente con identidad técnica original, alias/rol propios de Huddle. Oscuro por defecto, claro/automático. Vista móvil con pestañas. i18n (español).
- Seguridad: solo `127.0.0.1`, token de ingesta, chequeo de `Host` (anti DNS-rebinding), `Origin` en escrituras, CSP estricta.

**Pruebas**
- Unitarias (`go test ./...`): replay de una sesión **real** capturada, desorden, permisos/preguntas, fallos consecutivos, StopFailure, proceso perdido y reanudación, padre inferido→verificado, redacción, instalación/desinstalación, JSON inválido, token, Host, Origin, hook→servidor→SSE, spool.
- Integración con **Claude Code 2.1.325 real** (Linux): dos sesiones simultáneas en repo + worktree, subagente Explore, fallo de herramienta, Huddle cerrado (6 eventos en spool → ingeridos como diferidos), `kill -9` del proceso de Claude → "proceso perdido" en ~30 s.
- UI verificada con Chromium (escritorio y móvil) sin errores de consola.

**Limitaciones conocidas**
- No probado aún en **Windows real** (compilado para Windows; prueba manual pendiente: criterio de aceptación).
- Instalador `AgentHuddle-Setup-<versión>.exe` (NSIS) y app con ventana WebView2 + bandeja (`huddlew.exe app`): compilados y empaquetados desde Linux; falta probarlos en Windows real (asistente, diálogo de hooks, ventana, bandeja, instancia única, desinstalador).
- Instalador de consola (`huddle setup`, `install.ps1`, accesos directos con PowerShell, hooks vía `huddlew.exe` sin consola): probado en Linux; en Windows falta verificar el acceso directo, que no parpadee ninguna ventana y `install.ps1` contra una release publicada.
- El acceso desde el celular requiere red local + autenticación de UI: **no habilitado** todavía (solo `127.0.0.1`).
- Sin detección de bloqueo por umbrales, ni consumo de tokens, ni recuperación desde transcripts (etapa 2).
- Mientras el modelo genera una respuesta larga no hay eventos: se ve "Pensando / respondiendo · hace X".
- PID reutilizado por el SO podría ocultar una sesión perdida (raro; documentado).
- Teammates in-process de Agent Teams: soportados por hooks, no probados aún con un team real.

## Etapa 2 — Detección y consumo (siguiente)
- Reglas de bloqueo configurables (2 min permiso, 5 min sin actividad salvo herramienta en curso, 3 fallos, repetición, errores de API inmediatos) con severidades.
- Consumo de tokens por agente/sesión (OpenTelemetry local + transcripts para teammates).
- Recuperación de sesiones previas desde transcripts, marcada como **recuperado**.
- ✅ Adelantado: acceso desde el celular en la red local (`serve --lan`) con código de acceso, bloqueo por intentos y cookie de sesión. Pendiente de validar en un Wi-Fi real.
- ✅ Hecho en la auditoría: retención de **30 días** (`retention_days`), con redacción de datos sensibles y sin copiar los transcripts originales.

## Etapa 3 — Intervención
- Aprobaciones desde Huddle con ventana de 60 s y respaldo al diálogo normal; nunca auto-aprobar.
- Reglas de comandos peligrosos (confirmación manual forzada) + defensa en capas con `permissions.ask` nativo.
- Pausa antes de la próxima herramienta (individual y global).
- Registro de intervenciones (solicitada → aplicada | fallida | no soportada | expirada). Niveles Observar/Intervenir/Controlar.
- Prueba obligatoria previa: `ask` en modo `bypassPermissions`.

## Etapa 4 — Control, notificaciones y coordinación
- Cancelación limpia donde esté soportada (`claude stop` para sesiones en segundo plano); forzada solo como opción avanzada.
- Notificaciones del navegador + bandeja de Windows.
- Mapa de agentes (verificado = línea continua, inferido = punteada con motivo).
- Conflictos (mismo archivo en worktrees, `git merge-tree`, conflicto confirmado) y tareas duplicadas, informativos.
