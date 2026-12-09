# waity

A waiting lobby for a Paper Minecraft server. waity listens on the public port, starts the server when a whitelisted player joins, and stops it again when nobody is online.

While the server boots, players wait in a lobby that is part of waity itself: a void parkour course with checkpoints, chat, and note block music. When the server is up they are moved over without reconnecting. On the server, `/lobby` takes a player back to the lobby and `/back` returns them.

The lobby speaks Minecraft 26.3 and is a single Go binary that uses about 20 MB of memory.

## Setup

You need a Paper 26.3 server and Go 1.27.3 or newer.

1. Start the Paper server once by hand, accept the EULA, and whitelist yourself from its console with `whitelist add <name>`. waity only lets whitelisted players in, and it runs the server without a console. Later commands go through RCON, for example with `waity-rcon`.

2. Stop the server, move it off the public port, and let waity speak for it. In `server.properties`:

   ```properties
   server-ip=127.0.0.1
   server-port=25570
   online-mode=true
   white-list=true
   accepts-transfers=true
   function-permission-level=3
   ```

   In `config/paper-global.yml`, set `proxies.proxy-protocol` to `true`. This is required: waity announces each player's real address to Paper, and Paper rejects the connection if it does not expect that.

3. Put an executable `start.sh` in the server directory. It must `exec` java so that waity can stop the server. [deploy/start.sh](deploy/start.sh) is an example.

4. Install waity:

   ```sh
   go install github.com/gigantino/waity/cmd/waity@latest
   ```

5. Run it on the port players connect to. `-public` is the address players type into their game:

   ```sh
   waity -dir /srv/minecraft/server -public play.example.com -name "My Server"
   ```

   `waity -h` lists every flag. [deploy/waity.service](deploy/waity.service) is a systemd unit; it expects the binary in `/usr/local/bin`, while `go install` puts it in `~/go/bin`.

6. To give players `/lobby` instead of `/trigger lobby`, add an alias to Paper's `commands.yml`:

   ```yaml
   aliases:
     lobby:
     - trigger lobby
   ```

waity writes the data pack behind `/lobby` into the world folder each time it starts the server.

## Options

- `-hold <file>`: while the file exists, waity does not start the server and players stay in the lobby. A server that is already running keeps running.
- `-idle 10m`: how long the server may sit empty before waity stops it. A player visiting the lobby counts as online.
- `-tips <file>`: one line per tip. waity posts a random one in the server chat every `-tip-every`, and only while somebody is moving. Needs RCON.
- `-tip-log <file>`: waity adds a line to the file for every tip it shows, and empties it when the server starts. `waity-bot -tip-log` reads it.
- `-players <file>`: waity keeps the file up to date with how many players are on the server and in the lobby. Give the same file to `waity-bot -players` and the bot shows the counts as its Discord status.
- `-lobby-ping <ms>`: the ping shown for every player in the lobby.
- `-denied-hint "..."`: a second line for the kick message that players who are not whitelisted see.

RCON means `enable-rcon=true` and an `rcon.password` in `server.properties`. The port defaults to 25575.

## Discord bot

`waity-bot` lets people whitelist themselves and lets admins edit the tips. It needs RCON to reload the whitelist.

```sh
go install github.com/gigantino/waity/cmd/waity-bot@latest
DISCORD_TOKEN=... waity-bot -dir /srv/minecraft/server -links /srv/minecraft/links.json -address play.example.com -tips /srv/minecraft/tips.txt
```

- `/whitelist username` adds the Minecraft account, one per Discord member, and sets the member's nickname to it. `-links` is the file that remembers who added which account.
- `/protip add|list|remove` manages the tips file. Administrators only, and only registered when `-tips` is set.
- `-chat <channel id>` mirrors the game chat with that Discord channel in both directions, and posts the server's system messages (joins, deaths, advancements) there in code formatting. A message gets a 💤 reaction when nobody was in the game to see it. Give `waity` and `waity-bot` the same `-tip-log <file>` to post the tips there as well. Turn on the Message Content intent for the bot in the Discord developer portal first.
- `-role <role id>` gives that role to every member who whitelists an account, and on start to everyone who already has. Let only that role send messages in the chat channel to keep it to whitelisted players.

Invite the bot with the `bot` and `applications.commands` scopes and the Manage Nicknames permission, plus Manage Roles for `-role` with the bot's own role above that one. Set `DISCORD_GUILD_ID` to register the commands in one server only. [deploy/waity-bot.service](deploy/waity-bot.service) is a systemd unit that reads `DISCORD_TOKEN` from a `bot.env` file.

## Changing the lobby

The lobby world is a recording of what a real server sends a joining player, embedded in the binary from [internal/lobby/world](internal/lobby/world).

1. Edit `generate.py` and run it. It writes the course as a data pack in `datapack/` and the checkpoint zones as `course.json`.
2. Set up a second Paper server to build in. In its `server.properties`:

   ```properties
   online-mode=false
   server-port=25572
   gamemode=adventure
   allow-flight=true
   view-distance=16
   network-compression-threshold=-1
   level-type=minecraft\:flat
   generator-settings={"layers"\:[{"block"\:"minecraft\:air","height"\:1}],"biome"\:"minecraft\:the_void"}
   ```

   Copy `sky/` and `datapack/` into the world's `datapacks` folder and start the server.
3. From its console run `forceload add -32 -32 32 200`, `function lobby:build` and `forceload remove all`. Stop the server, delete the copied `datapack/` so only `sky/` stays, and start it again.
4. Record the result and rebuild waity:

   ```sh
   go run ./cmd/record -addr 127.0.0.1:25572
   ```

The songs are written as note names in [internal/lobby/music.go](internal/lobby/music.go).
