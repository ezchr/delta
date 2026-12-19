#!/bin/sh
# Builds the native core and the plugin wheel (linux-amd64).
#   ./build.sh                 -> dist/endstone_delta-<version>-py3-none-linux_x86_64.whl
# Environment: VERSION (PEP 440, default 0.1.0.dev0), GOFLAGS_EXTRA, BUILD_WRAP (a command
# prefix such as "flock /tmp/build.lock nice -n 19" on a shared machine).
set -e
cd "$(dirname "$0")"
VERSION=${VERSION:-0.1.0.dev0}
mkdir -p build dist
(cd core && CGO_ENABLED=1 GOOS=linux GOARCH=amd64 $BUILD_WRAP go build $GOFLAGS_EXTRA -buildmode=c-shared -buildvcs=false -trimpath \
	-ldflags "-s -w -X main.version=$VERSION" -o ../build/libdelta-linux-amd64.so ./cmd/libdelta)
rm -f build/*.h
# The drawn screens' layout helper (jsonui-helper/): JSONUI_HELPER names a built one, else it is
# built here when CMake and a C++23 compiler are there; without it Delta lays screens out in Go.
HELPER=${JSONUI_HELPER:-}
if [ -z "$HELPER" ] && command -v cmake >/dev/null 2>&1; then
	if cmake -S jsonui-helper -B build/jsonui -DCMAKE_BUILD_TYPE=Release >/dev/null && cmake --build build/jsonui --config Release; then
		HELPER=$(ls build/jsonui/delta-jsonui build/jsonui/Release/delta-jsonui 2>/dev/null | head -1)
	fi
fi
[ -n "$HELPER" ] || echo "note: no delta-jsonui helper built; the wheel lays drawn screens out with the Go engine" >&2
python3 tools/mkwheel.py --version "$VERSION" --plat linux_x86_64 --native build/libdelta-linux-amd64.so --out dist ${HELPER:+--helper "$HELPER"}
