#!/usr/bin/env bash
# Prints the license texts of every third-party module compiled into the given Go binary
# (read from the binary's own build info, so the list always matches what ships).
# Usage: scripts/third-party-notices.sh dist/.../huddle.exe > THIRD_PARTY_NOTICES.txt
set -euo pipefail
BIN="${1:?uso: $0 BINARIO}"
echo "Agent Huddle incluye los siguientes componentes de terceros, cada uno bajo su propia licencia."
echo
go version -m "$BIN" | awk '$1 == "dep" { print $2 "@" $3 }' | while read -r mod; do
  dir="$(go mod download -json "$mod" | sed -n 's/^[[:space:]]*"Dir": "\(.*\)",$/\1/p')"
  # All of them: modernc.org/libc and sqlite keep the licenses of what they include (musl,
  # go-netdb, SQLite) in separate files such as LICENSE-3RD-PARTY.md.
  lics="$(ls "$dir" 2>/dev/null | grep -iE '^(LICEN[CS]E|COPYING|NOTICE|PATENTS)([-.].*)?$' || true)"
  echo "================================================================================"
  echo "$mod"
  echo "================================================================================"
  if [ -z "$lics" ]; then echo "(licencia no encontrada en el módulo; ver su repositorio)"; fi
  for lic in $lics; do
    echo "--- $lic"
    cat "$dir/$lic"
    echo
  done
  echo
done
# The Go runtime and standard library are compiled into the binary too.
echo "================================================================================"
echo "Go ($(go version "$BIN" | awk '{ print $NF }'))"
echo "================================================================================"
cat "$(go env GOROOT)/LICENSE"
echo
# go-webview2 embeds Microsoft's WebView2Loader.dll, which has its own license.
WV="$(go version -m "$BIN" | awk '$1 == "dep" && $2 == "github.com/jchv/go-webview2" { print $2 "@" $3 }')"
if [ -n "$WV" ]; then
  dir="$(go mod download -json "$WV" | sed -n 's/^[[:space:]]*"Dir": "\(.*\)",$/\1/p')"
  echo "================================================================================"
  echo "Microsoft WebView2Loader.dll (incluido por $WV)"
  echo "================================================================================"
  cat "$dir/webviewloader/sdk/LICENSE.txt"
  echo
fi
# The fonts of the interface are embedded in the binary too.
echo "================================================================================"
echo "Bricolage Grotesque, Instrument Sans (web/fonts)"
echo "================================================================================"
cat "$(dirname "$0")/../web/fonts/OFL.txt"
echo
