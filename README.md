![Dimugo, a small robot with a record for each eye](assets/brand/header.png)

# Dimugo

*Say it "dee-MOO-go"*

**A private little robot that plays music in your Discord.**

Your server, your songs, your bot. Inspired by
[JMusicBot](https://github.com/jagrosh/MusicBot).

[Set up](#set-up) · [Commands](#commands) · [Server settings](#server-settings) ·
[Bot settings](#bot-settings) · [Manage the bot](#manage-the-bot) ·
[Fix a problem](#fix-a-problem)

## Set up

You need a Discord account and a computer or server that stays on while the bot
plays.

### 1. Create the bot in Discord

1. Open the [Discord Developer Portal](https://discord.com/developers/applications)
   and select **New Application**. The name you give it is the bot's name.
2. Open **Bot**, select **Reset Token** and copy the token. You need it to start
   the bot. Keep it secret: anyone who has it controls your bot.
3. On the same page, turn off **Public Bot**, so that only you can add the bot to
   servers. If Discord refuses, first set **Install Link** to **None** under
   **Installation**.
4. While you are there, you can upload a picture and a banner. Dimugo's own are
   [avatar.png](assets/brand/avatar.png) and [banner.png](assets/brand/banner.png).

### 2. Add it to your server

Copy the **Application ID** from **General Information**, put it in this link in
place of `APPLICATION_ID`, and open the link:

```
https://discord.com/oauth2/authorize?client_id=APPLICATION_ID&scope=bot+applications.commands&permissions=281474979859456
```

It asks for these permissions: View Channels, Send Messages, Connect, Speak and
Set Voice Channel Status.

### 3. Start it

**With Docker** (recommended, everything is included). Create a folder with a
file named `compose.yml`:

```yaml
services:
  dimugo:
    image: ghcr.io/albatranomar/dimugo:latest
    restart: unless-stopped
    environment:
      DISCORD_TOKEN: ${DISCORD_TOKEN:?put DISCORD_TOKEN=... in a file named .env}
    volumes:
      - data:/data
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]

volumes:
  data:
```

Next to it, create a file named `.env` with your token:

```
DISCORD_TOKEN=your-token
```

Then start the bot from that folder:

```sh
docker compose up -d
```

<details>
<summary><b>Windows, without Docker</b></summary>

1. Download the file ending in `windows_amd64.zip` from the
   [releases](../../releases), right-click it and select **Extract All**.
2. In the new folder, copy `dimugo.example.toml` and name the copy
   `dimugo.toml`. Open it with Notepad, put your token between the quotes after
   `token =`, and save it.
3. Right-click an empty part of the folder, select **Open in Terminal**, and
   download the programs the bot needs. You do this only once:

   ```powershell
   .\dimugo.exe tools install
   ```

4. Double-click `dimugo.exe` to start the bot. It runs until you close its
   window.

If Windows says it protected your PC, select **More info**, then **Run anyway**.
It says so because the program isn't signed.

YouTube mostly works like this. For other sites, also run
`winget install Gyan.FFmpeg`, then restart the bot.

</details>

<details>
<summary><b>Linux or macOS, without Docker</b></summary>

1. Download the archive for your system from the [releases](../../releases) and
   unpack it.
2. Copy `dimugo.example.toml` to `dimugo.toml` and put your token in it. On
   a computer that others use too, run `chmod 600 dimugo.toml` so only you can
   read it.
3. Install [ffmpeg](https://ffmpeg.org/download.html). YouTube mostly works
   without it, but other sites need it.
4. In that folder, download the other programs the bot needs, then start it:

   ```sh
   ./dimugo tools install
   ./dimugo
   ```

The bot runs until you close the window or press Ctrl+C.

</details>

<details>
<summary><b>Build it yourself</b></summary>

With Docker, run this in the source folder, and use `image: dimugo` in
`compose.yml`:

```sh
docker build -t dimugo .
```

Or with [Go](https://go.dev/dl/), then continue from step 2 for your system
above:

```sh
go build ./cmd/dimugo
```

</details>

### 4. Play something

Join a voice channel and type `/play` with the name of a song.

## Commands

**Everyone**

| Command | What it does |
|---|---|
| `/play` | Plays a song, link or playlist, or adds it to the queue. Without a song, it resumes. |
| `/search` | Shows five results to pick from, on YouTube, SoundCloud or Bilibili |
| `/nowplaying` | Shows the current song |
| `/queue` | Shows what is coming up |
| `/history` | Shows the last 100 songs, and adds them again |
| `/favorite` | Saves the current song to your favorites, like the heart on the player |
| `/favorites` | Shows your favorites, to play or remove them. They are the same in every server. |
| `/playlist play`, `/playlist show` | Plays or shows a playlist of the server |
| `/playlist save` | Saves the current song and the queue as a new playlist |
| `/playlist add` | Adds a song, or a whole YouTube or SoundCloud playlist, to a playlist |
| `/playlist delete` | Deletes a playlist you made |
| `/skip` | Skips your own song, or votes to skip someone else's |
| `/seek` | Jumps to a time in your own song, such as `1:30`, or by seconds with `+30` and `-10`. The player has buttons for it too. |
| `/remove` | Takes your songs out of the queue |
| `/shuffle` | Shuffles your songs in the queue |

**DJs**, who can also do all of the above with everyone's songs

| Command | What it does |
|---|---|
| `/pause` | Pauses or resumes |
| `/previous` | Restarts the song, or goes back to the one before |
| `/volume` | Sets the volume, from 0 to 150 |
| `/repeat` | Repeats the song or the whole queue |
| `/stop` | Clears the queue and leaves |
| `/playnext` | Puts a song at the front of the queue |
| `/move`, `/skipto` | Moves a song in the queue, or skips ahead to one |

**People who can manage the server** are always DJs, and can use `/settings`.

## Server settings

`/settings` changes how the bot works in one server. Changes are saved at once.

| Setting | Default |
|---|---|
| **DJ role:** who controls the music | People who can manage the server |
| **Votes needed to skip** | More than half of the listeners |
| **Text channel for commands** | Any |
| **Voice channel to play in** | Any |
| **Everyone is a DJ** | Off |
| **Fair queue:** people take turns | Off |
| **Compact player:** a smaller player, without the cover | Off |
| **Player buttons** | On |
| **Channel status:** shows the song under the voice channel's name | Off |
| **Arrange player buttons:** which buttons the player has, where, and how far back and forward jump | All of them, 10 seconds |

## Bot settings

These apply to every server, and only the person who runs the bot can change
them. With Docker, add them under `environment:` in `compose.yml`, for example
`DIMUGO_ALONE_TIMEOUT: 10m`, and run `docker compose up -d` again. Without
Docker, change them in `dimugo.toml` and restart the bot.

| Docker | `dimugo.toml` | Default | |
|---|---|---|---|
| `DIMUGO_DEFAULT_VOLUME` | `default_volume` | `100` | Volume in new servers, 0 to 150 |
| `DIMUGO_MAX_PLAYLIST` | `max_playlist` | `200` | Most songs in a saved playlist or in favorites, and added from one link |
| `DIMUGO_ALONE_TIMEOUT` | `alone_timeout` | `1m` | How long to stay when everyone has left. `0` is forever. |
| `DIMUGO_IDLE_TIMEOUT` | `idle_timeout` | `5m` | How long to stay when nothing is playing. `0` is forever. |
| `DIMUGO_BRANDING` | `branding` | `true` | Dimugo's faces and colors in messages |
| `DIMUGO_UPDATE_CHECK` | `update_check` | `true` | Look daily for a new version of the bot, and say so |
| `DIMUGO_LOG_LEVEL` | `log_level` | `info` | `debug` shows more, `warn` and `error` less |

[dimugo.example.toml](dimugo.example.toml) lists all of them, including where
the bot keeps its files.

## Manage the bot

Run these in the folder with `compose.yml`:

| To | Run |
|---|---|
| Start it, or apply changed settings | `docker compose up -d` |
| Stop it | `docker compose down` |
| Restart it | `docker compose restart` |
| See what it is doing | `docker compose logs -f` |
| Update it | `docker compose pull`, then `docker compose up -d` |

- **Updates:** the bot updates yt-dlp, the program that finds songs, by itself
  every day. When there is a new version of the bot, the log and `/settings` say
  so, and you choose when to install it. Without Docker, replace the `dimugo`
  program with the one from the newer release.
- **Your data:** each server's settings, volume, history and playlists are
  saved, and so are people's favorites. They survive restarts and updates. The
  queue doesn't. Don't use `docker compose down -v`, as it deletes the data.
- **Backup:** this copies the saved data to a folder named `backup`:

  ```sh
  docker compose cp dimugo:/data ./backup
  ```

  Without Docker, copy the folder `data`.
- **A leaked token:** select **Reset Token** in the Developer Portal, put the new
  one in `.env` or `dimugo.toml`, and start the bot again.

## Fix a problem

| Problem | Try this |
|---|---|
| The commands don't show up | Restart Discord. If they are still missing, open the link from step 2 again. |
| Songs stopped working | Restart the bot. It then gets the newest yt-dlp, as sites change often. |
| "YouTube is refusing requests" | YouTube is limiting your network for now. Try again later, or play from another site. |
| The bot can't join | Give it Connect and Speak in that voice channel. |
| No player appears | Give it View Channels and Send Messages in that text channel. |
| The song isn't shown under the channel's name | Turn on **Channel status** in `/settings`, and give the bot Set Voice Channel Status. |
| The bot doesn't start | Look at the last lines of the log, which say why. Usually the token is missing or wrong. |

## License

[Apache 2.0](LICENSE). The button icons are Google's
[Material Icons](https://github.com/google/material-design-icons), also Apache
2.0. To work on the code, see [CONTRIBUTING.md](CONTRIBUTING.md).
