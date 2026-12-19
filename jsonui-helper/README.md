# delta-jsonui

The JSON UI layout helper of Delta's drawn screens: [Perlin's jsonui](https://github.com/theperlinproject/jsonui)
(MIT, `LICENSE-perlin-jsonui`; built from the fork [ezchr/jsonui](https://github.com/ezchr/jsonui) at the commit pinned in `CMakeLists.txt`) behind newline-delimited JSON on
stdin/stdout. Delta (pure Go) starts it as a subprocess, loads the packs once and asks for a laid-out
control tree per form; see `main.cpp` for the protocol and `bedrockpack/javapack/uidraw_perlin.go` for the
Go side. Without the helper, Delta lays screens out with its own Go engine (`bedrockpack/jsonui`).

Build (CMake 3.25+, a C++23 compiler, network for the pinned jsonui sources):

    # Windows (MSVC 2022) or Linux (GCC 13+ / Clang 18+)
    cmake -S jsonui-helper -B build/jsonui -G Ninja -DCMAKE_BUILD_TYPE=Release
    cmake --build build/jsonui
    # Linux x86-64 from anywhere with Zig 0.14 (static musl binary)
    cmake -S jsonui-helper -B build/jsonui-linux -G Ninja -DCMAKE_BUILD_TYPE=Release \
      -DCMAKE_TOOLCHAIN_FILE=jsonui-helper/cmake/zig-linux-x86_64.cmake -DZIG=zig

Install: put `delta-jsonui` (`delta-jsonui.exe`) next to Delta's executable (`plugins/delta/` for the
Beacon plugin, beside `formlab.exe` for formlab), and the game's fonts beside it in `jsonui-fonts/`:

    delta-jsonui --extract-fonts "<Minecraft install>/data/resource_packs/vanilla" jsonui-fonts

(the fonts are Mojang's: take them from your own install, they are not in this repository).
Settings: `DELTA_JSONUI_HELPER` (path), `DELTA_JSONUI_FONTS` (fonts folder), `DELTA_JSONUI_CACHE`
(where the packs are written out for it), `DELTA_JSONUI=off` (Go engine only).
