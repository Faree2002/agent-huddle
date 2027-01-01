package claudecode

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRequestOfARelayedPrompt(t *testing.T) {
	const open = `<relay from="coordinator" session="session_1" current-time="2027-01-01T10:00:00Z" reason="spawn">` + "\n  The messages below are picked.\n"
	const cited = `<cited id="c1" author="user" name="Ana" at="x">` + "\n  arreglá el botón &amp; probalo\n</cited>\n"
	for in, want := range map[string]string{
		open + cited + "<note>\n Es del PR 1.\n</note>\n</relay>":                                                                    "arreglá el botón & probalo",
		"Un mensaje de otra sesión.\n<coordinator-relay>\n" + open + "<note>\n Revisá el PR 1.\n</note></relay></coordinator-relay>": "Revisá el PR 1.",
		`<wake reason="mention"><message from="human" id="m">hola</message></wake>`:                                                  "hola",
		open + `<cited id="c1" author="user" name="Ana">cortado a la mi`:                                                             "cortado a la mi",
		`<relay from="coordinator" session="session_1`:                                                                               "",
		// Anything else stays as the user wrote it.
		"el <button> no anda\ny <note>esto</note>": "el <button> no anda\ny <note>esto</note>",
	} {
		if got := request(in); got != want {
			t.Errorf("%q\n da %q\n want %q", in, got, want)
		}
	}
	// A long introduction must not push the request out of what the hook keeps.
	raw, _ := json.Marshal(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": open + strings.Repeat("x ", 20000) + cited})
	b, err := Adapter{}.Slim(raw)
	if err != nil || !strings.Contains(string(b), "arreglá el botón") || strings.Contains(string(b), "relay") {
		t.Errorf("%v %.200s", err, b)
	}
}
