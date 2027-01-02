#!/usr/bin/env bash
# Builds the release packages. Windows: huddle.exe (console) + huddlew.exe (no console, for hooks).
# macOS: one huddle for Apple Silicon and one for Intel.
# Usage: scripts/build-release.sh 0.5.0   → dist/AgentHuddle-0.5.0-windows-amd64.zip,
#   dist/AgentHuddle-Setup-0.5.0.exe (if makensis is installed: apt install nsis) and SHA256SUMS.txt
set -euo pipefail
VERSION="${1:?uso: $0 VERSION (ej. 0.4.0)}"
cd "$(dirname "$0")/.."
OUT="dist/AgentHuddle-${VERSION}-windows-amd64"
rm -rf "$OUT" "$OUT.zip"
mkdir -p "$OUT"
export GOOS=windows GOARCH=amd64 CGO_ENABLED=0
# The version in the properties of both .exe is the one being built (apt install binutils-mingw-w64-x86-64).
SYSO=cmd/huddle/rsrc_windows_amd64.syso
if command -v x86_64-w64-mingw32-windres >/dev/null; then
  SYSO_BACKUP="$(mktemp)"
  cp "$SYSO" "$SYSO_BACKUP"
  trap 'cat "$SYSO_BACKUP" > "$SYSO"; rm -f "$SYSO_BACKUP"' EXIT
  scripts/gen-winres.sh "$VERSION"
else
  echo "windres no está instalado: las propiedades de los .exe no llevan la versión $VERSION (apt install binutils-mingw-w64-x86-64)" >&2
fi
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
for ARCH in arm64 amd64; do
  MAC="AgentHuddle-${VERSION}-macos-${ARCH}"
  rm -rf "dist/$MAC" "dist/$MAC.tar.gz"
  mkdir -p "dist/$MAC"
  GOOS=darwin GOARCH=$ARCH go build -trimpath -ldflags "$LD" -o "dist/$MAC/huddle" ./cmd/huddle
  cp LICENSE "dist/$MAC/LICENSE.txt"
  GOOS=darwin GOARCH=$ARCH scripts/third-party-notices.sh "dist/$MAC/huddle" > "dist/$MAC/THIRD_PARTY_NOTICES.txt"
  tar -C dist --owner=0 --group=0 -czf "dist/$MAC.tar.gz" "$MAC"
  ASSETS+=("$MAC.tar.gz")
done
# The double-click installer of macOS is built on a Mac (scripts/build-macos-app.sh) before this.
if [ -f "dist/AgentHuddle-${VERSION}-macos.zip" ]; then ASSETS+=("AgentHuddle-${VERSION}-macos.zip"); fi
(cd dist && sha256sum "${ASSETS[@]}" > SHA256SUMS.txt)
echo "Listo: ${ASSETS[*]/#/dist/}"
cat dist/SHA256SUMS.txt
