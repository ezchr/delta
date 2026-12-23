bedbridge
=========

Play a Bedrock server from Minecraft Java (26.2, 26.3 or 26.4), as your own Xbox account.

Start
  1. Run start.bat and type the server's address (address or address:port; port 19132 if left
     out). Or: start.bat address:port
  2. The first time, it shows a link and a code: open the link and log in with the Microsoft
     account you play Bedrock with. Later starts use the saved login.
  3. When it says Ready, join localhost:25565 in Minecraft Java.
  Ctrl+C or closing the window stops it.

Good to know
  - Only this PC can join. Whoever joins plays as your Xbox account.
  - The server sees your Xbox name and XUID. The skin is the one of your Java name.
  - The server's resource packs are downloaded and converted; the first join can take a while.
  - Realms and friends' worlds do not work, only servers with an address.
  - /jb status and /jb reconnect work in game.

Settings (after the address, for example: start.bat address -port 25566)
  -port 25565       the port Java joins
  -token token.json the saved login. The token.json of the earlier bedbridge works too: put it
                    beside bedbridge.exe, or give its path here
  -data data        converted packs and skins
  -view 16          most chunks of view distance
  -offline          no Xbox login, for a server that takes offline players
  -debug            log more

token.json is your login: keep it private. Delete it to log in again or with another account.
