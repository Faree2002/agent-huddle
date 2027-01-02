#!/usr/bin/env bash
# Regenerates cmd/huddle/rsrc_windows_amd64.syso (icon + version info embedded in huddle.exe and
# huddlew.exe). Requires GNU windres: apt install binutils-mingw-w64-x86-64 (Debian/Ubuntu).
# The .syso is committed, so a normal `go build` does not need windres.
# Usage: scripts/gen-winres.sh [VERSION]. With VERSION, the version info carries it instead of the
# one in huddle.rc; scripts/build-release.sh does that for each release and then restores the file.
set -euo pipefail
cd "$(dirname "$0")/.."
RC=cmd/huddle/winres/huddle.rc
if [ -n "${1:-}" ]; then
  # Windows wants four numeric parts: 0.5.0-dev.abc → 0,5,0,0
  QUAD="$(echo "$1" | sed -E 's/^([0-9]+)\.([0-9]+)\.([0-9]+).*/\1,\2,\3,0/')"
  RC="$(mktemp)"
  trap 'rm -f "$RC"' EXIT
  sed -E -e "s/^((FILE|PRODUCT)VERSION +)[0-9,]+/\1$QUAD/" \
    -e "s/(\"(File|Product)Version\", +)\"[^\"]*\"/\1\"$1\"/" cmd/huddle/winres/huddle.rc > "$RC"
fi
x86_64-w64-mingw32-windres --preprocessor=cpp --preprocessor-arg=-xc --preprocessor-arg=-P -O coff --include-dir assets/branding \
  -i "$RC" -o cmd/huddle/rsrc_windows_amd64.syso
echo "Listo: cmd/huddle/rsrc_windows_amd64.syso"
