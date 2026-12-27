# Working on Dimugo

You need [Go](https://go.dev/dl/), and yt-dlp and ffmpeg to play songs. Set
`guild_id` in `dimugo.toml` to try commands in one server only.

```sh
go run ./cmd/dimugo                         # start the bot
go test ./...                               # offline
go test -tags live -v ./internal/source     # plays real songs
```

## How it works

yt-dlp turns a song into a link, and the bot streams that link itself. YouTube
audio is already in the format Discord uses, so at 100% volume it is passed on
untouched. At any other volume it is decoded, scaled and encoded in Go. Other
formats go through ffmpeg.

| Package | |
|---|---|
| `cmd/dimugo` | Starts the bot |
| `internal/discord` | Commands, buttons, cards and voice |
| `internal/artwork` | Finds a song's picture and its main color |
| `internal/player` | One player per server: queue and playback |
| `internal/source` | Finds and opens songs with yt-dlp |
| `internal/audio` | Downloading, decoding and volume |
| `internal/publicnet` | Keeps links from reaching the network the bot runs in |
| `internal/store` | Settings, history and playlists of each server, and people's favorites |
| `internal/tools` | Installs and updates yt-dlp and Deno |
| `internal/release` | Checks for a new version of the bot |
| `internal/config` | Settings of the whole bot |
| `assets/brand` | Logo, pictures and [how to use them](assets/brand/README.md) |

To find your way around, follow what happens when someone runs `/play`:

1. `internal/discord/play.go` answers the command.
2. `internal/source/ytdlp.go` finds the song.
3. `internal/player/player.go` queues it and plays it.
4. `internal/audio` turns it into sound that Discord accepts.
5. `internal/discord/player_card.go` shows it in the channel.

In `internal/discord`, every topic has one file with its commands, buttons and
cards, such as `queue.go` or `settings.go`. What they share is in `format.go`
(text and lists), `theme.go` (colors and faces), `rules.go` (who may do what)
and `session.go` (joining and leaving voice).
