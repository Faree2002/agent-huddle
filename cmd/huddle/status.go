package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/providers"
	"github.com/Faree2002/agent-huddle/internal/store"
)

// status is `huddle status`. huddle doctor prints the same report first and then its checks.
func status() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	printStatus(os.Stdout, cfg)
	return nil
}

// probeServer asks 127.0.0.1:port for /api/health. answered is false when no HTTP server
// replies; health holds the decoded reply otherwise. healthy (main.go) also requires a 200.
func probeServer(port int) (health map[string]any, answered bool) {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil {
		return nil, false
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	_ = json.Unmarshal(b, &health)
	return health, true
}

// spoolPending counts the events waiting in the spool (the hook's *.json files).
func spoolPending(dir string) (int, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".json") {
			n++
		}
	}
	return n, nil
}

func printStatus(w io.Writer, cfg *config.Config) {
	fmt.Fprintln(w, "Agent Huddle", version)
	fmt.Fprintln(w, "Datos:", cfg.DataDir)
	var names []string
	for _, a := range providers.All() {
		names = append(names, a.Info().Name)
	}
	fmt.Fprintln(w, "Proveedores:", strings.Join(names, ", "))

	if h, answered := probeServer(cfg.Port); !answered {
		fmt.Fprintf(w, "Servidor: NO responde en 127.0.0.1:%d (los eventos se acumulan en el spool)\n", cfg.Port)
	} else {
		fmt.Fprintf(w, "Servidor: activo en http://127.0.0.1:%d (versión %v)\n", cfg.Port, h["version"])
	}

	if sp, err := claudeSettingsPath(); err == nil {
		inst, missing, disabled, err := install.Status(sp)
		switch {
		case err != nil:
			fmt.Fprintln(w, "Hooks: no se pudo leer", sp, "-", err)
		case len(missing) == 0:
			fmt.Fprintf(w, "Hooks: instalados en %s (%d eventos)\n", sp, len(inst))
		case len(inst) == 0:
			fmt.Fprintln(w, "Hooks: NO instalados. Ejecutá: huddle install-hooks")
		default:
			fmt.Fprintf(w, "Hooks: incompletos, faltan %s. Ejecutá: huddle install-hooks\n", strings.Join(missing, ", "))
		}
		if disabled {
			fmt.Fprintln(w, "ATENCIÓN: disableAllHooks=true en settings.json; Claude Code no ejecutará ningún hook.")
		}
	}

	if p, err := install.Codex.Path(); err == nil {
		inst, missing, _, err := install.Codex.Status(p)
		trust, terr := install.ReadCodexTrust(p)
		switch {
		case err != nil:
			fmt.Fprintln(w, "Hooks de Codex: no se pudo leer", p, "-", err)
		case len(inst) == 0: // optional: nothing to report
		case len(missing) > 0:
			fmt.Fprintf(w, "Hooks de Codex: incompletos, faltan %s. Ejecutá: huddle install-hooks --provider codex\n", strings.Join(missing, ", "))
		case terr != nil:
			fmt.Fprintln(w, "Hooks de Codex: instalados;", terr)
		case trust.AllOff || len(trust.Off) > 0:
			fmt.Fprintln(w, "Hooks de Codex: instalados, pero desactivados en Codex")
		case len(trust.Pending) > 0:
			fmt.Fprintln(w, "Hooks de Codex: instalados, falta aprobarlos. Abrí Codex y escribí /hooks")
		default:
			fmt.Fprintf(w, "Hooks de Codex: instalados (%d eventos), con una aprobación guardada en Codex\n", len(inst))
		}
	}

	for _, t := range []install.Target{install.Gemini, install.Copilot} {
		p, err := t.Path()
		if err != nil {
			continue
		}
		inst, missing, disabled, err := t.Status(p)
		switch {
		case err != nil:
			fmt.Fprintf(w, "Hooks de %s: no se pudo leer %s - %v\n", t.Name, p, err)
		case len(inst) == 0: // optional: nothing to report
		case len(missing) > 0:
			fmt.Fprintf(w, "Hooks de %s: incompletos, faltan %s. Ejecutá: huddle install-hooks --provider %s\n", t.Name, strings.Join(missing, ", "), t.Provider)
		case disabled:
			fmt.Fprintf(w, "Hooks de %s: instalados, pero desactivados ahí\n", t.Name)
		default:
			fmt.Fprintf(w, "Hooks de %s: instalados (%d eventos)\n", t.Name, len(inst))
		}
	}

	n, found := 0, false
	for _, dir := range cfg.SpoolDirs() {
		if k, err := spoolPending(dir); err == nil {
			n, found = n+k, true
		}
	}
	if found {
		fmt.Fprintf(w, "Spool: %d eventos pendientes de ingesta\n", n)
	}
	if _, err := os.Stat(cfg.DBPath()); err == nil {
		// Read-only: a diagnostic must never migrate or modify the database.
		st, err := store.OpenReadOnly(cfg.DBPath())
		if err != nil {
			fmt.Fprintln(w, "Base de datos: no se pudo abrir:", err)
		} else {
			if v := st.SchemaVersion(); v != store.SchemaVersion {
				fmt.Fprintf(w, "Base de datos: esquema %d (esta versión usa %d; se actualiza al abrir la app)\n", v, store.SchemaVersion)
			}
			if s, err := st.Stats(); err == nil {
				fmt.Fprintf(w, "Base de datos: %d proyectos, %d sesiones, %d agentes, %d eventos\n", s["projects"], s["sessions"], s["agents"], s["events"])
			}
			if rej, err := st.RejectStats(time.Now().Add(-24 * time.Hour).UnixNano()); err == nil && len(rej) > 0 {
				fmt.Fprintln(w, "Eventos rechazados en las últimas 24 h (posible cambio de formato de un proveedor):")
				for _, r := range rej {
					fmt.Fprintf(w, "  %s / %s: %d — %s\n", r.Provider, r.Reason, r.Count, r.Detail)
				}
			}
			st.Close()
		}
	}
}
