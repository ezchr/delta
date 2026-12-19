# Third-party code

The Java protocol is [go-mcjava](https://github.com/ezchr/go-mcjava) (MIT), a normal module
dependency in `core/go.mod`. The bridge writes the newest Java version's ids through its `latest`
package; see `tools/javarenumber/README.md` for moving the Java tables when go-mcjava adds a version.

The Bedrock client is [gophertunnel](https://github.com/Sandertv/gophertunnel) (MIT), through the
`replace` in `core/go.mod` to [ezchr/gophertunnel](https://github.com/ezchr/gophertunnel): upstream
plus the changes Delta needs (a Disconnect's reason code as `DisconnectReason`, `Conn.LoginStages`,
`LoginChunkRadius`, pack caches that vouch by UUID and version alone, and recovery from a panic in a
dialed connection's read loop). Offline logins over NetherNet need no patch any more: gophertunnel
hands the login's key to `DialContextIdentity` with an empty token, and the bridge's loopback
NetherNet transport (`core/bridge/nethernet.go`) self-signs its identity with it (a BDS with
`transport=nethernet` closes the connection when the identity key is not the Login's).

Dragonfly is vendored under `core/third_party/dragonfly` and wired in with a `replace` directive in
`core/go.mod`. Only the packages the core links are kept; tests of the vendored code were removed.

| Directory | Module | What | License |
|---|---|---|---|
| `core/third_party/dragonfly` | `github.com/df-mc/dragonfly` | `server/world/chunk`, `server/block/cube`, `server/textcolour` | MIT |

The particle tables in `bedrockpack/particles/particles_gen.go` are made from the mappings of
[Geyser](https://github.com/GeyserMC/Geyser) (MIT): the licence is next to them, `LICENSE-Geyser`.

Drawn JSON UI screens are laid out by [jsonui](https://github.com/theperlinproject/jsonui) (MIT,
Perlin) in the `delta-jsonui` helper (`jsonui-helper/`), a separate C++ program: Delta's Go binaries
do not link it. CMake fetches jsonui from the fork [ezchr/jsonui](https://github.com/ezchr/jsonui) (Delta's fixes on top of upstream, as separate commits) at the commit pinned in `jsonui-helper/CMakeLists.txt`; its
licence is `jsonui-helper/LICENSE-perlin-jsonui`. The Go engine it replaces stays in
`bedrockpack/jsonui` and is used when the helper is missing or fails.

## Updating

gophertunnel: point the `replace` at a newer commit of the fork (`go mod edit -replace
github.com/sandertv/gophertunnel=github.com/ezchr/gophertunnel@<commit>`, `go mod tidy`). Dragonfly:
copy the new versions of the same directories over these and run `go mod tidy`. Then the tests in
`core/`. When the Bedrock or Java protocol version changes, the generated tables in
`core/internal/{blocks,javamap,sounds,javapack}` and `bridge/recipesets_gen.go` may have to be
regenerated as well.

## Bundled native hook (online identity)

`plugin/src/endstone_delta/auth/libxuidforward.so` and `auth/profiles/*.json` are the
owner's **xuidforward** native shim and its BDS build profiles, bundled so Delta
ships as one plugin. The shim patches BDS's login path to write a stable XUID for an accepted
self-signed (loopback) login (see docs/LOGIN.md). `auth/login_body.py` is vendored from the same
project (the Login-packet parser), with one addition: it also reads the `Nonce` claim that carries
Delta's per-start trust secret. `auth/beacon_claim.py` is vendored unchanged from xuidforward too (checking Beacon's signed login).
`auth/hook.py` is Delta's own code (load, self-check,
install, and the loopback+secret trust gate). The bundled `.so` and profiles were checked for any
of the owner's network names/paths and contain none (the shim carries only generic strings).

The shim is built from the xuidforward source with libc++ linked in and against glibc 2.17
(`zig c++ -target x86_64-linux-gnu.2.28 -std=c++20 -O2 -fPIC -shared ... -s`), so it loads on
hosts without `libc++.so.1`. It needs only libc, libm, libpthread and libdl. Delta passes every
hook setting explicitly when it installs the hook (`xf_install`), so the shim's own defaults do
not apply.
