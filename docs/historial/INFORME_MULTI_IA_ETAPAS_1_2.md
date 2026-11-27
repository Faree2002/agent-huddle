# Informe — Arquitectura multi-IA, etapas 1 y 2

| | |
|---|---|
| Fecha | 2026-11-26 |
| Rama | `multi-ia` (local, **sin push**), basada en `diseno-multi-ia` ← `auditoria-seguridad` |
| Alcance | Etapa 1 (núcleo independiente) y etapa 2 (migración de Claude Code al adaptador). **Detenido aquí** por la condición acordada: primero el núcleo con Claude Code funcionando perfecto, después revisión, después los demás proveedores. |
| Resultado | ✅ Todas las verificaciones pasaron. Claude Code funciona igual que antes, incluidas las instalaciones existentes. |

## 1. Qué se implementó

### Etapa 1: núcleo independiente
- **`internal/core`:** modelo neutral.
  - Evento canónico con `schema_version`, 21 tipos canónicos y 12 categorías de herramientas.
  - Procedencia (`confirmed`/`reported`/`inferred`) e identidad del proveedor (`verified`/`declared`/`legacy`).
  - Contrato `Adapter`, capacidades con 5 estados y 18 claves, sobre versionado.
  - Validación de eventos y validación de adaptadores. Esta última impide habilitar capacidades de control.
- **`internal/pipeline`:** ingesta común a todos los proveedores.
  - Versiones de sobre, proveedor registrado, tamaño, verificación de forma.
  - Aislamiento con `recover` y validación.
  - Rechazos con motivo, solo metadatos.
- **`internal/providers`:** registro explícito, `Validate()` al iniciar y kit de conformidad (`conformance/`).
- **`internal/sanitize`:** redacción y descarte de contenido, ahora reutilizable por todos los adaptadores.
- **Base de datos v2:** migración aditiva y transaccional; tabla `rejects`; deduplicación; rechazo de bases de una versión más nueva.
- **Endpoints nuevos:** `/api/providers` (proveedores y capacidades) y `/api/diagnostics` (rechazos de las últimas 24 h). `huddle status` muestra los proveedores y los rechazos.

### Etapa 2: adaptador Claude Code
- La lógica de Claude se movió **sin cambios de comportamiento** a `internal/providers/claudecode`, y se agregó el mapeo a tipos y categorías canónicas.
- `CheckShape` impide que payloads de Codex, Copilot o Gemini se registren como Claude.
- **Hook:**
  - `huddle hook --provider claude-code` produce sobres v2;
  - sin `--provider` (instalaciones existentes) sigue produciendo sobres v1, aceptados como `legacy`;
  - con un proveedor desconocido no guarda nada.
- `install-hooks` escribe entradas con `--provider claude-code` y actualiza las antiguas en el lugar, sin duplicar.

## 2. Archivos

**Nuevos:**
- `internal/core/{event.go,adapter.go,core_test.go}`
- `internal/pipeline/{pipeline.go,pipeline_test.go}`
- `internal/providers/registry.go`
- `internal/providers/claudecode/{adapter.go,detail.go,conformance_test.go,bench_test.go}`
- `internal/providers/conformance/{conformance.go,race_on.go,race_off.go}`
- `internal/sanitize/sanitize.go`
- `internal/store/migration_test.go`
- `docs/ADR.md` y este informe

**Movidos:**
- `internal/ingest/ingest_test.go` → `internal/sanitize/sanitize_test.go`
- `internal/hookcli/hook_test.go` → `internal/providers/claudecode/slim_test.go`

**Eliminado:** `internal/ingest/ingest.go`. Su lógica quedó en `claudecode` y `sanitize`.

**Modificados:**
- `cmd/huddle/main.go`
- `internal/hookcli/hook.go`
- `internal/install/{install.go,install_test.go}`
- `internal/server/{server.go,server_test.go}`
- `internal/store/{schema.go,store.go,queries.go,store_test.go}`
- Documentación: `docs/AI_*.md`, `docs/ARQUITECTURA.md`, `CONTRIBUTING.md`, `SECURITY_AUDIT.md`

**Sin cambios:** la interfaz (`web/`), `internal/projects`, `internal/proc`, `internal/config` y `internal/server/lan.go`.

## 3. Decisiones técnicas
Ver [ADR.md](../ADR.md): 16 decisiones implementadas y 2 propuestas. Las más relevantes:
- adaptadores compilados (ADR-02);
- sobre versionado más verificación de forma (ADR-04 y ADR-05);
- migración aditiva (ADR-09);
- deduplicación solo con id natural (ADR-11);
- recortar antes de redactar (ADR-14).

## 4. Pruebas ejecutadas y resultados

| Verificación | Resultado |
|---|---|
| Tests existentes (store, server, install, projects, redacción) | ✅ Pasan **sin cambiar ninguna expectativa**. Los eventos ahora entran por la canalización nueva con sobres v1, como una instalación real existente. |
| Tests nuevos: núcleo, canalización, migración, deduplicación, colisiones, procedencia, rechazos, actualización de hooks | ✅ |
| Kit de conformidad sobre `claude-code` (12 pruebas, fixture real) | ✅ |
| `go vet` (Linux y Windows) | ✅ Sin hallazgos |
| `staticcheck` (Linux y Windows) | ✅ Sin hallazgos |
| `go test -race -count=1 ./...` (8 paquetes) | ✅ |
| Compilación para Windows (`GOOS=windows`) | ✅ 11,8 MB |
| `gitleaks` (árbol) | ✅ Sin hallazgos |
| **Migración de la base real de la etapa 1** (6 sesiones reales) | ✅ v1→v2; 0 eventos `unknown`; padres confirmados conservados |
| **Claude Code 2.1.332 real con hooks nuevos** (subagente Explore) | ✅ Identidad `verified`, padre `confirmed` |
| **Claude Code real con el ejecutable y los hooks viejos (0.2.0)** | ✅ Funciona; identidad `legacy` |
| Payloads con forma de Codex y de Copilot por el hook de Claude | ✅ Rechazados (`provider_mismatch`); ninguna sesión creada |
| Interfaz sobre datos migrados y nuevos (Chromium) | ✅ Sin errores de consola |
| Latencia del hook completo (20 ejecuciones reales) | ✅ Mediana 5,8 ms, máximo 7,5 ms |

### Problemas encontrados y corregidos durante la etapa
1. **`Slim` tardaba 533 ms con prompts de 1 MB:** redactaba antes de recortar. Ahora recorta primero, con un margen de 512 bytes para no dejar secretos partidos (ADR-14). Este problema existía desde la etapa 1; lo encontró el kit de conformidad.
2. **La deduplicación por contenido habría colapsado 3 fallos idénticos reales en uno.** Se restringió a eventos con un id natural (ADR-11).
3. **Un sobre v1 quedaba marcado como "verificado".** Ahora conserva `legacy`, para poder sugerir actualizar los hooks.

## 5. Problemas pendientes
- **Interfaz:** todavía no muestra el proveedor, las capacidades ni la identidad. Los datos ya están en la API (`provider`, `identity`, `parent_provenance`, `/api/providers`).
- `SessionStart`/`SessionEnd` de Codex que lleguen por hooks v1 migrados no se pueden distinguir de los de Claude (limitación documentada, impacto acotado).
- Validación en **Windows real** (pendiente desde la etapa 1).
- `govulncheck` sigue sin poder ejecutarse en este entorno.
- Pendientes de publicación (licencia, push, rama `descargas`): separados, a la espera de tu autorización.

## 6. Compatibilidad conseguida

| Proveedor | Estado |
|---|---|
| Claude Code | ✅ Adaptador estable, verificado con las versiones 2.1.325 y 2.1.332 y con instalaciones existentes |
| Codex CLI, Gemini CLI, Copilot CLI | Diseño listo y fuentes oficiales leídas. **No implementados** (esperan tu revisión). |
| Cursor | Sin verificar |

## 7. Próxima etapa (requiere tu aprobación)
1. **Adaptador Codex CLI**, el más cercano al esquema de Claude:
   - capturar fixtures con una sesión real de Codex (necesita Codex instalado y una cuenta);
   - instalador para `~/.codex/hooks.json`, informando que el usuario tiene que aprobar el hook en Codex.
2. **Interfaz:** insignia de proveedor, filtro por proveedor, capacidades en el detalle, identidad `legacy` con sugerencia de actualizar los hooks.
3. Después: Copilot CLI y Gemini CLI, en ese orden.

---

## Anexo (2026-11-26): interfaz multi-proveedor

Implementada a pedido, sin instalar ni integrar proveedores nuevos.

**Qué se implementó**
- **Insignia de proveedor** (sigla y color declarados por el adaptador) en el árbol de proyectos, la tabla de agentes, la actividad en vivo y el detalle.
- **Filtro por proveedor** en la barra lateral. Lo aplican también las intervenciones, las alertas y la actividad.
- **Detalle del agente**:
  - proveedor e **identificación** (verificada, declarada o heredada); las sesiones `legacy` muestran la sugerencia de ejecutar `huddle install-hooks`;
  - id de sesión del proveedor;
  - **capacidades** de observación y de control con su estado y su nota;
  - **procedencia del padre**: verificado, informado por el proveedor o inferido.
- **Resúmenes de eventos por tipo canónico**: la UI ya no depende de los nombres de eventos de Claude.
- **Alertas de eventos rechazados** (`/api/diagnostics`, actualizadas cada 30 s): "N eventos de X rechazados (motivo) — puede ser un cambio de formato del proveedor".
- **Tests nuevos:** `/api/providers` nunca anuncia capacidades de control; un payload ajeno se rechaza, aparece en diagnóstico y no crea una sesión.

**Verificado**
- Chromium, escritorio y celular, con datos migrados y una sesión real nueva de Claude Code 2.1.332: sin errores de consola, filtro funcionando, padre del subagente "verificado".
- Batería completa en verde: gofmt, vet y staticcheck (Linux y Windows), `-race` en 8 paquetes, compilación para Windows y gitleaks.

**Publicación (autorizada)**
- `main` publicado en GitHub: auditoría de seguridad más la licencia **MIT**.
- La rama `multi-ia` **no** se publicó, según tus instrucciones de implementación.
- Borrar la rama remota `descargas` está **bloqueado** por la política de red de la sesión (HTTP 403 por git y por API). Hay que borrarla a mano desde GitHub.
