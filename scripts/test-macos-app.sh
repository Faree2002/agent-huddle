#!/usr/bin/env bash
# Installs, opens, uses, quits and uninstalls Agent Huddle on a real macOS. It changes the home of
# the user who runs it, so it only runs on a disposable CI machine.
set -euo pipefail
[[ "${CI:-}" == true && "$(uname)" == Darwin ]] || { echo "solo para la CI en macOS" >&2; exit 1; }
ZIP="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")"
BIN="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
APP="$HOME/Applications/Agent Huddle.app"
EXE="$HOME/.local/share/agent-huddle/bin/huddle"
URL=http://127.0.0.1:7357/
up() { curl -fsS -m 2 -o /dev/null "$URL" 2>/dev/null; }
wait_for() { for _ in $(seq 40); do if "$@"; then return 0; fi; sleep 0.5; done; return 1; }
down() { ! up; }

"$BIN" setup --yes
codesign --verify --strict "$APP"
grep -q "$EXE" "$HOME/.claude/settings.json"

open "$APP"
wait_for up || { echo "la app no abrió Huddle" >&2; exit 1; }
printf '%s' '{"session_id":"mac-1","hook_event_name":"UserPromptSubmit","cwd":"/tmp","prompt":"hola"}' | "$EXE" hook --provider claude-code
seen() { "$EXE" status | grep -q '1 sesiones'; }
wait_for seen || { "$EXE" status; echo "no llegó el evento" >&2; exit 1; }
open "$APP" # opening it again must not start a second one nor stop the first
sleep 4; up
codesign --verify --strict "$APP" # running it must not break its signature

osascript -e 'with timeout of 20 seconds' -e 'tell application id "com.github.faree2002.agent-huddle" to quit' -e 'end timeout'
wait_for down || { echo "Huddle siguió abierto después de salir" >&2; exit 1; }

"$EXE" uninstall --yes
[[ ! -e "$APP" ]]
! grep -q "$EXE" "$HOME/.claude/settings.json"
# The downloaded installer, opened as with a double click: it installs and opens the app without a
# terminal, and does not touch the AI tools.
TMP="$(mktemp -d)"
ditto -x -k "$ZIP" "$TMP"
INST="$TMP/Instalar Agent Huddle.app"
codesign --verify --strict "$INST"
lipo "$INST/Contents/MacOS/huddle" -verify_arch arm64 x86_64
install_app() {
  # A quick installer can end before "open" finds it to wait for it: what counts is the result.
  open -W --stdout "$TMP/log" --stderr "$TMP/log" "$INST" --args install-app --yes || true
  wait_for up || { echo "el instalador no abrió Agent Huddle:" >&2; cat "$TMP/log" >&2; exit 1; }
}
install_app
codesign --verify --strict "$APP"
! grep -qs "$EXE" "$HOME/.claude/settings.json"
post() { curl -fsS -m 10 -H 'Content-Type: application/json' -H "Origin: ${URL%/}" -d "$1" "${URL}api/hooks" >/dev/null; }
mkdir -p "$HOME/.codex"
curl -fsS "${URL}api/hooks" | grep -q '"codex":true'
for P in claude-code codex; do post "{\"provider\":\"$P\",\"apply\":true}"; done
grep -q "$EXE" "$HOME/.claude/settings.json"
grep -q "$EXE" "$HOME/.codex/hooks.json"
OLD="$(pgrep -f "$EXE app")"
install_app # over an open one: the new version must be the one that runs
[[ "$(pgrep -f "$EXE app")" != "$OLD" ]]
osascript -e 'tell application id "com.github.faree2002.agent-huddle" to quit'
wait_for down
"$EXE" uninstall --yes
[[ ! -e "$APP" ]]
! grep -qs "$EXE" "$HOME/.codex/hooks.json"
echo "macOS: instalar, abrir, recibir eventos, salir y desinstalar: OK"
