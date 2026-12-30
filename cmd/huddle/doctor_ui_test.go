package main

import (
	"os"
	"strings"
	"testing"
)

func findItem(t *testing.T, sb *sandbox, repair string) (text, hint, preview string, ok bool) {
	t.Helper()
	for _, i := range doctorItems(sb.cfg(t), sb.env(nil)) {
		if i.Repair == repair {
			return i.Text, i.Hint, i.Preview, true
		}
	}
	return "", "", "", false
}

func TestRepairFromUIFixesOnlyWhatWasConfirmed(t *testing.T) {
	sb := healthySandbox(t)
	if err := os.WriteFile(sb.settings, []byte(`{"disableAllHooks": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, hint, preview, ok := findItem(t, sb, "hooks")
	if !ok || hint != "" || !strings.Contains(preview, sb.settings) || !strings.Contains(preview, "SessionStart") {
		t.Fatalf("hooks item: hint %q, preview %q", hint, preview)
	}
	if b, _ := os.ReadFile(sb.settings); string(b) != `{"disableAllHooks": true}` {
		t.Fatal("reviewing changed settings.json")
	}
	repairFromUI(sb.cfg(t), sb.env(nil), "hooks")
	if _, _, _, still := findItem(t, sb, "hooks"); still {
		t.Error("the hooks were not registered again")
	}
	if _, _, _, still := findItem(t, sb, "disabled"); !still {
		t.Error("disableAllHooks was removed without being asked for")
	}
	repairFromUI(sb.cfg(t), sb.env(nil), "disabled")
	if _, _, _, still := findItem(t, sb, "disabled"); still {
		t.Error("disableAllHooks is still there")
	}
	if out := repairFromUI(sb.cfg(t), sb.env(nil), "webview2"); out != "" {
		t.Errorf("unknown repair ran: %q", out)
	}
}

func TestNoHooksRepairWithoutTheProgram(t *testing.T) {
	sb := healthySandbox(t)
	if err := os.Remove(sb.hookExe); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := findItem(t, sb, "hooks"); ok {
		t.Error("offered to register hooks that run a missing program")
	}
}
