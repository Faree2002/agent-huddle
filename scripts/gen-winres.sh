#!/usr/bin/env bash
# Regenerates cmd/huddle/rsrc_windows_amd64.syso (icon + version info embedded in huddle.exe and
# huddlew.exe). Requires GNU windres: apt install binutils-mingw-w64-x86-64 (Debian/Ubuntu).
# The .syso is committed, so a normal `go build` does not need windres.
set -euo pipefail
cd "$(dirname "$0")/.."
x86_64-w64-mingw32-windres --preprocessor=cpp --preprocessor-arg=-xc --preprocessor-arg=-P -O coff --include-dir assets/branding \
  -i cmd/huddle/winres/huddle.rc -o cmd/huddle/rsrc_windows_amd64.syso
echo "Listo: cmd/huddle/rsrc_windows_amd64.syso"
