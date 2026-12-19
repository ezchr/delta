#!/bin/sh
# Builds the native core and the plugin wheel for Windows (win_amd64). Run from Git Bash
# with Go and a MinGW-w64 gcc on PATH (cgo needs it for -buildmode=c-shared).
#   ./build-windows.sh -> dist/endstone_delta-<version>-py3-none-win_amd64.whl
set -e
cd "$(dirname "$0")"
VERSION=${VERSION:-0.1.0.dev0}
mkdir -p build dist
(cd core && CGO_ENABLED=1 GOOS=windows GOARCH=amd64 go build $GOFLAGS_EXTRA -buildmode=c-shared -buildvcs=false -trimpath \
	-ldflags "-s -w -X main.version=$VERSION" -o ../build/delta-windows-amd64.dll ./cmd/libdelta)
rm -f build/*.h
# The drawn screens' layout helper (jsonui-helper/): JSONUI_HELPER names a built one, else it is
# built here when CMake and a C++23 compiler are there; without it Delta lays screens out in Go.
HELPER=${JSONUI_HELPER:-}
if [ -z "$HELPER" ] && command -v cmake >/dev/null 2>&1; then
	if cmake -S jsonui-helper -B build/jsonui -DCMAKE_BUILD_TYPE=Release >/dev/null && cmake --build build/jsonui --config Release; then
		HELPER=$(ls build/jsonui/delta-jsonui.exe build/jsonui/Release/delta-jsonui.exe 2>/dev/null | head -1)
	fi
fi
[ -n "$HELPER" ] || echo "note: no delta-jsonui helper built; the wheel lays drawn screens out with the Go engine" >&2
python tools/mkwheel.py --version "$VERSION" --plat win_amd64 --native build/delta-windows-amd64.dll --out dist ${HELPER:+--helper "$HELPER"}
