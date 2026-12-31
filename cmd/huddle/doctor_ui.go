package main

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/server"
)

// uiRepairs names the repairs the UI offers. The user confirms each one there.
var uiRepairs = map[repair]string{repairHooks: "hooks", repairDisabled: "disabled", repairSpool: "spool"}

// doctorItems is the review of "huddle doctor" for the UI: a problem with a repair carries what
// the repair would change instead of the command to type.
func doctorItems(cfg *config.Config, env doctorEnv) []server.DoctorItem {
	var out []server.DoctorItem
	for _, f := range doctorChecks(cfg, env) {
		it := server.DoctorItem{Level: "ok", Area: f.area, Text: f.msg}
		switch f.level {
		case lvInfo:
			it.Level, it.Hint = "info", f.hint
		case lvFail:
			it.Level, it.Hint = "fail", f.hint
			name, ok := uiRepairs[f.repair]
			if f.repair == repairHooks && !fileExists(env.hookExe) {
				ok, it.Hint = false, "no se encontró el programa instalado: reinstalá Agent Huddle"
			}
			if ok {
				it.Repair, it.Hint, it.Preview = name, "", repairPreview(cfg, env, f.repair)
			}
		}
		out = append(out, it)
	}
	return out
}

func repairPreview(cfg *config.Config, env doctorEnv, r repair) string {
	sp, err := claudeSettingsPath()
	if err != nil {
		return err.Error()
	}
	switch r {
	case repairHooks:
		res, err := install.Install(sp, env.hookExe, true)
		if err != nil {
			return err.Error()
		}
		return fmt.Sprintf("Archivo: %s\nPrograma: %s\n%s", sp, env.hookExe, strings.TrimSpace(res.DescribeChanges()))
	case repairDisabled:
		return fmt.Sprintf("Archivo: %s\nSe quita \"disableAllHooks\": true. También vuelven a correr los hooks de otros programas.", sp)
	case repairSpool:
		return "Los archivos dañados se mueven a la carpeta \"bad\" que está dentro de " + strings.Join(cfg.SpoolDirs(), " y de ") + ". No se borran."
	}
	return ""
}

// repairFromUI runs one repair the user already confirmed in the UI and returns what it did.
func repairFromUI(cfg *config.Config, env doctorEnv, name string) string {
	env.confirm = func(string) bool { return true }
	for r, n := range uiRepairs {
		if n == name {
			var b bytes.Buffer
			applyRepair(&b, cfg, env, r)
			return strings.TrimSpace(b.String())
		}
	}
	return ""
}
