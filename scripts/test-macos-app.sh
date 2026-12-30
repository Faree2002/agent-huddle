#!/usr/bin/env bash
# Installs, opens, uses, quits and uninstalls Agent Huddle on a real macOS. It changes the home of
# the user who runs it, so it only runs on a disposable CI machine.
set -euo pipefail
[[ "${CI:-}" == true && "$(uname)" == Darwin ]] || { echo "solo para la CI en macOS" >&2; exit 1; }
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
echo "macOS: instalar, abrir, recibir eventos, salir y desinstalar: OK"
