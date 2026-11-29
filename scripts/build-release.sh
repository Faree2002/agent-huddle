#!/usr/bin/env bash
# Builds the Windows release package: huddle.exe (console) + huddlew.exe (no console, for hooks).
# Usage: scripts/build-release.sh 0.5.0   → dist/AgentHuddle-0.5.0-windows-amd64.zip,
#   dist/AgentHuddle-Setup-0.5.0.exe (if makensis is installed: apt install nsis) and SHA256SUMS.txt
set -euo pipefail
VERSION="${1:?uso: $0 VERSION (ej. 0.4.0)}"
cd "$(dirname "$0")/.."
OUT="dist/AgentHuddle-${VERSION}-windows-amd64"
rm -rf "$OUT" "$OUT.zip"
mkdir -p "$OUT"
export GOOS=windows GOARCH=amd64 CGO_ENABLED=0
LD="-s -w -X main.version=${VERSION}"
go build -trimpath -ldflags "$LD" -o "$OUT/huddle.exe" ./cmd/huddle
go build -trimpath -ldflags "$LD -X main.silentBuild=true -H windowsgui" -o "$OUT/huddlew.exe" ./cmd/huddle
cp LICENSE "$OUT/LICENSE.txt"
scripts/third-party-notices.sh "$OUT/huddle.exe" > "$OUT/THIRD_PARTY_NOTICES.txt"
cat > "$OUT/LEEME.txt" <<TXT
Agent Huddle ${VERSION}

Para instalar: hacé doble clic en huddle.exe y seguí las preguntas.
El instalador copia el programa a %LOCALAPPDATA%\Programs\AgentHuddle, te muestra los
cambios en los hooks de Claude Code antes de hacerlos y crea el acceso directo "Agent Huddle".

huddlew.exe es el mismo programa sin ventana de consola: lo usan los hooks para que no
aparezca ninguna ventana con cada evento. No hace falta abrirlo.
TXT
(cd dist && zip -qr "$(basename "$OUT").zip" "$(basename "$OUT")")
ASSETS=("$(basename "$OUT").zip")

SETUP="AgentHuddle-Setup-${VERSION}.exe"
rm -f "dist/$SETUP"
if command -v makensis >/dev/null; then
  # Windows wants four numeric parts: 0.5.0-dev.abc → 0.5.0.0
  QUAD="$(echo "$VERSION" | sed -E 's/^([0-9]+)\.([0-9]+)\.([0-9]+).*/\1.\2.\3.0/')"
  makensis -V2 -DVERSION="$VERSION" -DVERSION_QUAD="$QUAD" -DSRCDIR="$PWD/$OUT" -DICON="$PWD/assets/branding/agent-huddle.ico" \
    -DOUTFILE="$PWD/dist/$SETUP" installer/agent-huddle.nsi
  ASSETS+=("$SETUP")
else
  echo "makensis no está instalado: no se genera $SETUP (apt install nsis)" >&2
fi
(cd dist && sha256sum "${ASSETS[@]}" > SHA256SUMS.txt)
echo "Listo: ${ASSETS[*]/#/dist/}"
cat dist/SHA256SUMS.txt
