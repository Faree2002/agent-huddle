#!/usr/bin/env bash
# Builds the macOS installer that opens with a double click: one app for Apple Silicon and Intel.
# It needs the tools of macOS. The signature is ad hoc (there is no Apple account), so the system
# asks the user to allow it the first time.
# Usage: scripts/build-macos-app.sh 1.1.0   → dist/AgentHuddle-1.1.0-macos.zip
set -euo pipefail
VERSION="${1:?uso: $0 VERSION}"
cd "$(dirname "$0")/.."
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
APP="$WORK/Instalar Agent Huddle.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources" dist
export CGO_ENABLED=0 GOOS=darwin
for ARCH in arm64 amd64; do
  GOARCH=$ARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o "$WORK/$ARCH" ./cmd/huddle &
done
wait
lipo -create -output "$APP/Contents/MacOS/huddle" "$WORK/arm64" "$WORK/amd64"
cp LICENSE "$APP/Contents/Resources/LICENSE.txt"
GOARCH=arm64 scripts/third-party-notices.sh "$WORK/arm64" > "$APP/Contents/Resources/THIRD_PARTY_NOTICES.txt"
sips -s format icns web/icon-512.png --out "$APP/Contents/Resources/app.icns" >/dev/null
# LSUIElement: the installer only shows dialogs, so it has no icon in the Dock.
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>com.github.faree2002.agent-huddle.installer</string>
  <key>CFBundleName</key><string>Instalar Agent Huddle</string>
  <key>CFBundleExecutable</key><string>huddle</string>
  <key>CFBundleIconFile</key><string>app</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>${VERSION%%-*}</string>
  <key>CFBundleVersion</key><string>${VERSION%%-*}</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>LSUIElement</key><true/>
</dict></plist>
PLIST
codesign --force --sign - "$APP"
codesign --verify --strict "$APP"
OUT="$PWD/dist/AgentHuddle-${VERSION}-macos.zip"
rm -f "$OUT"
ditto -c -k --keepParent "$APP" "$OUT"
echo "Listo: $OUT"
