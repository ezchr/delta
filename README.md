# Delta

**Delta plugin for Endstone: allows Java players to play on Endstone BDS servers.**

> **Linux and Windows.** Delta runs on Linux x86-64 servers (glibc 2.34 or newer, as on Ubuntu
> 22.04, Debian 12 and later) and Windows x64 servers (BDS 1.26.71.1 with Endstone 0.11.18, or BDS 1.26.70.3 with Endstone 0.11.17).

Delta is one [Endstone](https://github.com/EndstoneMC/endstone) plugin. Drop the wheel into
`plugins/`, start the server, and Java Edition players can join it next to Bedrock players. There
is no separate proxy to run: Delta works inside the server. Java players are ordinary players to
BDS, so commands, permissions, ops and other plugins work on them.

## What it does

- **Java 26.2, 26.3 and 26.4 clients.**
- **Accounts:** `online` (premium Mojang accounts only, the default), `hybrid` (premium players keep
  their account, cracked players can still join) or `offline`. Each player keeps one stable identity
  (XUID) on the server, so ops, permissions and saves stay with them.
- **Skins:** Java skins (classic or slim arms, and the cape) show to Bedrock players, and Java players
  see each other's skins. Cracked players get Steve.
- **Resource packs:** the server's Bedrock packs are converted to a Java pack when the first Java
  player joins: blocks, items, mobs, armour, 3D held items (swords, axes and such) and a
  vanilla-texture fallback for blocks Java doesn't have. Players get the normal Java download
  prompt and download from the Java port itself: nothing to set up, unless they join through a
  Java proxy ([CONFIG.md](docs/CONFIG.md#resource-packs-packs)).
- **Menus:** Bedrock forms open as Java dialogs; chest menus stay chest menus.
- **The world:** signs, item frames, floating text, leads, sounds and particles (mapped with
  Geyser's tables), flying, sneaking, sprinting. Block and attack reach match Bedrock's.
- **Both BDS transports:** NetherNet and RakNet, picked from `server.properties`. No extra Bedrock
  port is needed.

## Install

1. A Linux x86-64 or Windows x64 server with Endstone 0.11.18 running BDS 1.26.71.1, or Endstone
   0.11.17 running BDS 1.26.70.3 (both Bedrock protocol 2259). Delta speaks one Bedrock protocol: for Endstone 0.11.15 or 0.11.16 (BDS 1.26.60.6
   or 1.26.65.1, protocol 2225) use Delta 0.3.9.
2. Put the wheel for your system in the server's `plugins/` folder:
   `endstone_delta-<version>-py3-none-linux_x86_64.whl` on Linux,
   `endstone_delta-<version>-py3-none-win_amd64.whl` on Windows.
3. Keep `online-mode=false` in `server.properties` (Endstone's default). Delta checks Java accounts
   itself; BDS's own online mode would refuse Java players.
4. Start the server. Delta writes `plugins/delta/config.toml`; Java players join on port 25565 by
   default (`[java] listen`).

All settings: [docs/CONFIG.md](docs/CONFIG.md).

## Behind proxies

- **Java through Velocity:** add the server to Velocity like any Java server and give Delta the
  forwarding secret (`velocity_secret_file` under `[core.options]`). Velocity then checks the
  accounts, and `/server` moves Java players between Delta and your other servers.
- **Bedrock through Beacon or another proxy:** Bedrock players keep their real Xbox XUID. Delta
  trusts a proxy on the same machine by default, or one elsewhere by Beacon's signed login
  (`forwarding_secret_file` under `[bedrock]`).
- **Endstone endgate:** with `[proxies.endgate]` enabled in `endstone.toml`, the server takes only
  logins signed with the forwarding key. Give Delta the private key (`endgate_key_file` under
  `[bedrock]`; for Beacon, its `endstone-forwarding.key`) and Java players' logins are signed with it,
  with their real address. See [docs/CONFIG.md](docs/CONFIG.md#endstone-endgate-bedrock-endgate_key_file).

## Running inside Beacon

Delta can also run as a [Beacon](https://github.com/ezchr/beacon-proxy) plugin instead of an
Endstone plugin. Java players then join the Bedrock servers behind Beacon, and nothing is installed
on those servers: no Delta, no xuidforward. Beacon signs each Java player's login for the server
they go to with that server's forwarding (Endstone's endgate, or Beacon's claim), so its keys stay
in Beacon.

1. Build it: `cd core && go build -trimpath -ldflags "-X main.version=<version>" -o delta-beacon ./cmd/beacon-plugin`.
2. Make the folder `plugins/delta` next to `beacon.toml` and put in it `delta-beacon` and
   [`plugin.toml`](core/cmd/beacon-plugin/plugin.toml), and for drawn screens the `delta-jsonui`
   helper with its `jsonui-fonts/` ([jsonui-helper](jsonui-helper/README.md)); without it the Go
   layout engine draws them.
3. Add `[plugins.delta]` to `beacon.toml` (all keys optional):

   ```toml
   [plugins.delta]
   listen = "0.0.0.0:25565"   # the Java port, for every server
   route = "host"             # pick the server by the address the player typed, or "port"
   default = "lobby"          # the server for an address that names none
   # hosts = { "play.example.com" = "survival" }  # address -> server; else the first label
   #                                              # of the address is tried as a server name
   # ports = { lobby = 25566, survival = 25567 }  # route = "port": one Java port per server
   # servers = ["lobby", "survival"]              # only these; default: all but java-native
   motd = "My network"
   account_mode = "online"    # and any other core option (docs/CONFIG.md, [core.options])
   # connect = "beacon"         # Beacon with plugin API 3: its relay serves Java players like Bedrock ones
   ```

4. Restart Beacon. Its log shows `Delta ... inside Beacon` with the servers Java players can reach.

- Servers marked `java-native = true` in `beacon.toml` (Crossfly) speak Java themselves and are
  left out. Give one a `java-address = "host:port"` in `beacon.toml` and `/server` or `/send` to it
  sends the Java player there with a Java transfer.
- The servers run on the same machine as Beacon: Delta reaches them over loopback NetherNet, as the
  Endstone plugin does. RakNet and TCP servers are served too, but without login signing (only for
  servers with auth off); one with `forwarding = "endstone"` is left out rather than sent unsigned
  logins.
- `forwarding = "endstone"` servers need Beacon's `endstone-forwarding.pem` as
  `keys/forwarding_key.pem` and `[proxies.endgate] enabled = true`, as for Bedrock players.
  Servers with Beacon's claim need xuidforward (or Delta's Endstone plugin) to check it.
- A Java player keeps the same derived XUID as with the Endstone plugin, so their saves carry over.
- The server's resource packs are converted for Java players as usual; Delta downloads them from
  each server.
- Beacon restarts Delta if it crashes; Bedrock players never notice. The plugin API is Beacon's
  `docs/plugins.md` (Delta uses version 2, and works with a version 1 Beacon without the parts below).

### Beacon's commands and moderation for Java players

With Beacon's plugin API 2, Java players are Beacon's players like the Bedrock ones:

- They show in `/glist` (as Java, under their server), and staff of either edition can `/kick`,
  `/ban`, `/mute` and `/send` them. A ban or a closed network (`/beacon close`) also refuses them at
  login, with Beacon's message; so do `allowed-xuids` and a server's `allowed` list.
- Beacon's commands work for them: `/server`, `/glist`, and for staff `/kick`, `/ban`, `/unban`,
  `/mute`, `/unmute`, `/banlist`, `/mutelist`, and for admins `/send`, `/beacon`, `/ac`... Delta
  intercepts only those (Beacon tells it which, per player), with tab completion from Beacon; every
  other command goes to the server as typed. Staff are found by XUID: put a Java player's derived
  XUID (Beacon's log shows it at `plugins: player joined`) in `admins` or `moderators` in
  `beacon.toml`. Use `account_mode = "online"` (or hybrid), so nobody can take a staff member's name.
- `/server <name>` and `/send` move a Java player in place: Delta connects to the new server and
  respawns the Java client into its world (as `/jb reconnect` does), with no disconnect. The new
  login is signed for the new server.
- Chat goes past Beacon first: a muted player's chat and `/msg`, `/tell`, `/me`... are refused with
  Beacon's message.
- Beacon's messages for a Java player (a mute notice, anticheat alerts and staff command notes for
  staff) show in their chat.

`plugin.toml` asks for the permissions `players` and `commands` for this; the owner can turn either
off under `[plugins.delta]` (`commands = false`: Beacon's commands go to the servers as typed;
`players = false`: Java players are not Beacon's players, bans are only checked at login).

### Built into Beacon

Beacon can also run Delta inside its own process (`[delta] mode = "builtin"` in beacon.toml, see
Beacon's docs/plugins.md): package `core/builtin` starts the Java listener, and each Java player's
Bedrock side is an in-memory connection (`core/inproc`) that Beacon's relay serves as a Bedrock
player's. Beacon then does the login forwarding, server switches, packs, commands and moderation;
targets are `beacon:<server>`. Route by `host`, `port` or `local` (the local address, for several
Velocity server entries on one port, e.g. `locals = { "127.0.0.2" = "lobby" }`).

Behind Velocity (`velocity_secret_file`), as built in or as a plugin, Delta leaves `/server`, `/send`
and `/glist` to the proxy and skips Beacon's ban and mute checks, which the proxy does (HybridAuth).

## xuidforward

Delta includes [xuidforward](https://github.com/ezchr/xuidforward). If you use it:

- **Replace it:** delete the xuidforward plugin and change nothing else. Delta reads its
  `config.json` (allowed addresses, Beacon forwarding secret, server name).
- **Or keep both:** they work together. Delta loads after xuidforward and uses its hook.

## Known issues

- **Movement corrections:** Java players are sometimes pulled back slightly. Bedrock servers check
  movement differently from Java, and not every case is matched yet:
  - sprint-jumping into block corners, where Bedrock keeps sprinting in the air after Java stopped;
  - walking into end gateways, which are solid on Bedrock but not on Java;
  - a short correction after knockback.

  Normal walking, sprinting, jumping, sneaking and flying match without corrections.
- Bedrock's 3D armour shapes (horns, shoulder pads) show as flat armour on Java.
- Add-on particles are shown as the closest vanilla Java particle (coloured ones as dust), not with their
  own texture; a few Bedrock-only ones are skipped.
- Skin lookups for cracked players' names can hit Mojang's rate limit and fall back to Steve.
- Tested on Endstone 0.11.18 with BDS 1.26.71.1 and on 0.11.17 with BDS 1.26.70.3 (earlier releases
  on 0.11.15 / 1.26.60.6 and 0.11.16 / 1.26.65.1). A new BDS
  build also needs a new profile for the identity hook; until then players join without stable XUIDs.

## Documentation

- [CONFIG.md](docs/CONFIG.md): every setting
- [LOGIN.md](docs/LOGIN.md): accounts and identity
- [PACKS.md](docs/PACKS.md): resource pack conversion
- [NOTES.md](docs/NOTES.md): what BDS and the Java client actually do, learned the hard way
- [ARCHITECTURE.md](docs/ARCHITECTURE.md): how it works and where things are
- [STATUS.md](docs/STATUS.md): what's tested, how to build and test

## Building

Linux x86-64, Go 1.26+, Python 3: `VERSION=<version> ./build.sh` writes
`dist/endstone_delta-<version>-py3-none-linux_x86_64.whl`.

## Credits

- [go-mcjava](https://github.com/ezchr/go-mcjava): the Java protocol.
- [gophertunnel](https://github.com/Sandertv/gophertunnel) and parts of
  [Dragonfly](https://github.com/df-mc/dragonfly) (MIT): the Bedrock side.
- [Geyser](https://github.com/GeyserMC/Geyser)'s mappings (MIT): sounds and particles.
- [jsonui](https://github.com/theperlinproject/jsonui) by Perlin (MIT): the JSON UI layout of drawn
  screens, through the `delta-jsonui` helper ([jsonui-helper](jsonui-helper/README.md)).
- See [THIRD_PARTY.md](docs/THIRD_PARTY.md) and [NOTICE](NOTICE).

## License

MIT
