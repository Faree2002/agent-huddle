# Política de seguridad

## Reportar una vulnerabilidad

**No abras un issue público** para problemas de seguridad.

Usá el reporte privado de GitHub: pestaña **Security** del repositorio, opción **Report a vulnerability**. El mantenedor tiene que habilitar *Private vulnerability reporting* antes de que el repositorio sea público.

Incluí:

- versión de Agent Huddle (`huddle version`) y sistema operativo;
- pasos para reproducir el problema;
- impacto esperado (qué podría hacer un atacante y desde dónde: la misma PC, la red local, una página web);
- si el problema expone datos, una prueba que **no** incluya datos reales.

Es un proyecto mantenido por una persona, sin tiempos de respuesta garantizados. Se intentará confirmar la recepción en pocos días y coordinar la publicación del arreglo antes de divulgar detalles.

## Versiones soportadas

Solo la última versión de la rama `main` recibe correcciones de seguridad.

## Modelo de amenazas

Agent Huddle corre **en tu PC, con tu usuario**.

| Superficie | Protección |
|---|---|
| Ingesta de eventos (`POST /api/ingest`) | Solo desde la propia PC, con token aleatorio guardado en un archivo de tu usuario. Inalcanzable desde la red, incluso con `--lan`. |
| Interfaz y API en `127.0.0.1` | Validación de `Host` (contra DNS rebinding), `Origin` en escrituras, CSP estricta, `X-Frame-Options: DENY`. |
| Modo `--lan` (opcional) | Solo IPs privadas. Código de acceso de 8 caracteres (~40 bits). Bloqueo por dispositivo y global. Cookie `HttpOnly` y `SameSite=Strict`. |
| Hook que ejecuta Claude Code | Forma exec (sin shell). Descarta el contenido de archivos y las salidas antes de enviar. Redacta secretos. Siempre termina en silencio con `exit 0`. |
| Datos guardados | Herramienta, archivo, comando, resultado y duración, más recortes de lo que le escribís al agente, de su mensaje final y de los errores. Los secretos se redactan por patrones. No se guarda el contenido de los archivos ni las salidas completas. Se borra a los `retention_days`. Las tareas del reparto se guardan aparte. |
| Reparto de tareas (opcional, apagado por defecto) | Agent Huddle no inicia Claude ni usa su cuenta. Claude, desde sus propias sesiones, solo puede proponer y leer los resultados de lo que propuso, con el token local. Encenderlo, aprobar una tarea y borrar una que ya se ejecutó exigen un «Sí» en un cuadro de Windows. Codex trabaja en una copia aparte, con su sandbox, sin tu configuración de Codex ni claves de API en el entorno, y se cierra a los 20 minutos. Los filtros de Git del proyecto (por ejemplo, Git LFS) no se ejecutan: la copia tiene los archivos como los guarda Git. Los cambios nunca se aplican solos. No disponible desde el celular. |
| Gemini en el reparto (opcional, apagado por defecto) | Se usa Antigravity CLI, el programa oficial de Google sin modificar, en una versión fija que se baja al activarlo; su SHA-256 se comprueba al bajarlo y antes de cada tarea. Inicia la sesión por su cuenta en el navegador: Agent Huddle no lee tu contraseña ni la sesión. Tiene carpeta propia y no recibe claves del entorno. Solo puede usar la terminal, dentro de su sandbox: un control de Agent Huddle responde antes de cada acción y la deja anotada, y la tarea no empieza si ese control no contesta. |
| Nano Banana en el reparto (opcional, apagado por defecto) | No es un agente: Agent Huddle manda el texto del pedido a la API de Google por HTTPS y guarda la imagen que vuelve, si de verdad es PNG o JPEG, con un nombre que elige Agent Huddle. No pasa por Antigravity ni cambia su control. Guardar la clave, activarlo y cada imagen exigen un «Sí» en un cuadro de Windows, que avisa el costo. La clave se cifra con DPAPI para tu usuario de Windows, no vuelve a la interfaz ni va a los registros, y no se siguen redirecciones con ella. Un pedido nunca se repite solo, y pide a Google que no lo guarde en los registros del proyecto (`store: false`). |
| Actualizaciones | `SHA256SUMS.txt` firmado con minisign (Ed25519). La clave pública va embebida en el programa (`internal/update/minisign.pub`); la secreta solo existe como secreto del workflow de releases. Sin firma válida no se descarga ni se instala nada, y cada rechazo queda en `logs\update.log`. |

### Fuera de alcance / limitaciones conocidas

- **Reparto de tareas:** el sandbox de Codex en Windows impide escribir fuera de la copia, pero **no impide leer otros archivos de tu usuario ni usar la red**. Aprobá solo tareas que entiendas y revisá los cambios antes de aplicarlos.
- **Gemini:** en las pruebas con Antigravity CLI 1.6.7 no pudo leer archivos del usuario ni escribir fuera de la copia, usar la red ni leer su propia sesión; sí pudo leer algunos archivos propios del programa de Google. Pero si el control falla en medio de una tarea, Antigravity sigue sin él: Agent Huddle lo detecta al terminar esa acción y corta la tarea, no lo impide antes. Google recibe lo que lee del proyecto y la ruta de la copia, que incluye tu nombre de usuario de Windows. Según tu cuenta, su personal puede verlo y Google puede usarlo para mejorar sus productos: no lo uses con datos confidenciales ([términos](https://antigravity.google/terms)).
- **Nano Banana:** Agent Huddle no pone un tope de gasto: eso se controla en Google Cloud. Detener una tarea no evita el cobro si el pedido ya salió. Otro programa que corra con tu usuario puede descifrar la clave.
- **Otros usuarios de la misma PC** pueden leer la interfaz en `127.0.0.1` (el historial, con esos recortes), porque no hay login en modo local.
- **Malware que ya corre con tu usuario** puede leer el token, modificar `huddle.exe` o tu `settings.json`. Huddle no defiende contra eso.
- El modo `--lan` usa **HTTP sin cifrar**: alguien en la misma red podría ver el tráfico o reutilizar la cookie.
- La redacción de secretos es por patrones: reduce el riesgo, pero no garantiza detectar todo.
