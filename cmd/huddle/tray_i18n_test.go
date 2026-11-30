package main

import (
	"strings"
	"testing"
)

func TestTrayLangFromTag(t *testing.T) {
	for tag, want := range map[string]string{"en-US": "en", "en": "en", "EN-gb": "en", "es-AR": "es", "es-ES": "es", "de-DE": "es", "": "es"} {
		if got := trayLangFromTag(tag); got != want {
			t.Errorf("trayLangFromTag(%q) = %q, want %q", tag, got, want)
		}
	}
}

// Every text the tray and the phone dialog show comes from web/i18n, in both languages.
func TestTrayTextsTranslated(t *testing.T) {
	keys := []string{"tray.open", "tray.open_tip", "tray.phone", "tray.phone_tip", "tray.update", "tray.update_tip",
		"tray.quit", "tray.quit_tip", "tray.providers", "tray.providers_tip", "tray.installing", "tray.up_to_date", "tray.update_failed", "tray.update_install", "tray.update_install_tip", "tray.update_postpone", "tray.update_postpone_tip",
		"tray.update_noauto", "tray.update_noauto_tip", "tray.update_to", "tray.update_available", "phone.title", "phone.intro", "phone.no_ip", "phone.code", "phone.notes"}
	es, en := loadTrayDict("es"), loadTrayDict("en")
	for _, k := range keys {
		if es[k] == "" || en[k] == "" {
			t.Errorf("key %q missing (es=%q en=%q)", k, es[k], en[k])
		}
		if es[k] == en[k] {
			t.Errorf("key %q is not translated: %q", k, en[k])
		}
	}
	if got := trayFormat(en, "phone.code", "code", "ABCD2345"); got != "Access code: ABCD2345" {
		t.Errorf("trayFormat = %q", got)
	}
	if got := trayFormat(en, "no.such.key"); got != "no.such.key" {
		t.Errorf("missing key = %q, want the key itself", got)
	}
	if d := loadTrayDict("xx"); d["tray.quit"] != es["tray.quit"] {
		t.Errorf("unknown language does not fall back to Spanish: %q", d["tray.quit"])
	}
}

func TestPhoneTextEnglish(t *testing.T) {
	got := phoneMessage(loadTrayDict("en"), []string{"http://192.168.1.10:7357"}, "ABCD2345")
	for _, want := range []string{"open this in its browser", "http://192.168.1.10:7357", "Access code: ABCD2345", "private networks"} {
		if !strings.Contains(got, want) {
			t.Errorf("phone text lacks %q:\n%s", want, got)
		}
	}
	if none := phoneMessage(loadTrayDict("en"), nil, "X"); !strings.Contains(none, "no local network IP") {
		t.Errorf("no-IP text: %s", none)
	}
}
