package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/audio"
	"github.com/albatranomar/dimugo/internal/config"
	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/release"
	"github.com/albatranomar/dimugo/internal/source"
	"github.com/albatranomar/dimugo/internal/store"
)

const (
	guildID   = 100
	textID    = 200
	voiceID   = 300
	otherID   = 301
	djRole    = 400
	admin     = 1
	dj        = 2
	alice     = 3
	bob       = 4
	elsewhere = 5 // in another voice channel
)

// silence is an endless song.
type silence struct{}

func (silence) Read() (audio.Unit, error) { return audio.Unit{Opus: []byte{31 << 3, 0, 0, 0}}, nil }

func (silence) Close() error { return nil }

type fakeOpener struct{}

func (fakeOpener) Open(_ context.Context, t source.Track, _ time.Duration) (source.Track, audio.Source, error) {
	return t, silence{}, nil
}

func (fakeOpener) Prefetch(context.Context, source.Track) {}

type fakeConn struct{ voice.Conn }

func (fakeConn) ChannelID() *snowflake.ID { return new(snowflake.ID(voiceID)) }

func (fakeConn) Close(context.Context) {}

type fakeTools struct{ ytdlp string }

func (f fakeTools) YTDLP() string { return f.ytdlp }

func (fakeTools) FFmpeg() string { return "" }

func (fakeTools) JSRuntime() string { return "" }

// harness drives a bot with the interactions Discord would send, and collects
// its answers.
type harness struct {
	*testing.T
	bot *Bot

	mu      sync.Mutex
	answers []string // updates sent after deferring
}

func newHarness(t *testing.T, ytdlp string) *harness {
	h := &harness{T: t}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		defer h.mu.Unlock()
		h.answers = append(h.answers, string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"9","channel_id":"200"}`)
	}))
	t.Cleanup(srv.Close)
	data, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	src := source.New(fakeTools{ytdlp}, source.Options{CacheDir: t.TempDir(), MaxPlaylist: 50})
	h.bot, err = New(config.Config{Token: "MQ.x.y", DefaultVolume: 100, MaxPlaylist: 50, Branding: true}, src, data, release.New("dev", log), log)
	if err != nil {
		t.Fatal(err)
	}
	h.bot.client.Rest = rest.New(rest.NewClient("", rest.WithURL(srv.URL)))
	for user, channel := range map[snowflake.ID]snowflake.ID{admin: voiceID, dj: voiceID, alice: voiceID, bob: voiceID, elsewhere: otherID} {
		h.bot.client.Caches.AddVoiceState(discord.VoiceState{GuildID: guildID, ChannelID: &channel, UserID: user})
	}
	return h
}

// play starts a session with a song from each of the given people.
func (h *harness) play(requesters ...uint64) *guildSession {
	h.Helper()
	s := &guildSession{guild: guildID, text: textID, conn: fakeConn{}, changed: make(chan struct{}, 1), done: make(chan struct{})}
	s.player = player.New(fakeOpener{}, player.Options{Volume: 100})
	h.bot.sessions[guildID] = s
	h.Cleanup(func() { h.bot.leave(s) })
	for i, r := range requesters {
		t := song(i + 1)
		t.Requester = r
		if _, err := s.player.Enqueue(t); err != nil {
			h.Fatal(err)
		}
	}
	for len(requesters) > 0 && h.snap().State == player.Loading {
		time.Sleep(time.Millisecond)
	}
	return s
}

func (h *harness) snap() player.Snapshot {
	h.Helper()
	s, err := h.bot.snapshot(guildID)
	if err != nil {
		h.Fatal(err)
	}
	return s
}

func (h *harness) send(user uint64, kind int, channel uint64, data string) (string, discord.InteractionResponseType) {
	h.Helper()
	permissions, roles := "0", "[]"
	switch user {
	case admin:
		permissions = fmt.Sprint(int64(discord.PermissionManageGuild))
	case dj:
		roles = fmt.Sprintf(`["%d"]`, djRole)
	}
	i, err := discord.UnmarshalInteraction(fmt.Appendf(nil, `{"id":"1","application_id":"1","type":%d,"token":"t","version":1,
		"guild_id":"%d","channel":{"id":"%d","type":0},"message":{"id":"9","channel_id":"200"},"locale":"en-US",
		"member":{"user":{"id":"%d","username":"u"},"permissions":"%s","roles":%s},"data":%s}`,
		kind, guildID, channel, user, permissions, roles, data))
	if err != nil {
		h.Fatal(err)
	}
	var answer string
	var how discord.InteractionResponseType
	h.bot.routes().OnEvent(&events.InteractionCreate{
		GenericEvent: events.NewGenericEvent(h.bot.client, 0, 0), Interaction: i,
		Respond: func(t discord.InteractionResponseType, data discord.InteractionResponseData, _ ...rest.RequestOpt) error {
			if how != 0 {
				h.Error("answered twice")
			}
			b, err := json.Marshal(data)
			answer, how = string(b), t
			return err
		},
	})
	if how == 0 {
		h.Errorf("no answer to %s", data)
	}
	return answer, how
}

// command runs a slash command, given with options such as song="x" or level=5.
func (h *harness) command(user uint64, line string) string {
	h.Helper()
	return h.commandIn(textID, user, line)
}

func (h *harness) commandIn(channel, user uint64, line string) string {
	h.Helper()
	name, options, _ := strings.Cut(line, " ")
	answer, _ := h.send(user, 2, channel, fmt.Sprintf(`{"id":"1","type":1,"name":%q,"options":[%s],"resolved":{"users":{"3":{"id":"3","username":"alice"}}}}`, name, options))
	return answer
}

func str(name, value string) string {
	return fmt.Sprintf(` {"type":3,"name":%q,"value":%q}`, name, value)
}

// sub is a subcommand with its options.
func sub(name string, options ...string) string {
	return fmt.Sprintf(` {"type":1,"name":%q,"options":[%s]}`, name, strings.Join(options, ","))
}

func num(name string, value int) string {
	return fmt.Sprintf(` {"type":4,"name":%q,"value":%d}`, name, value)
}

func (h *harness) click(user uint64, id string) (string, discord.InteractionResponseType) {
	h.Helper()
	return h.send(user, 3, textID, fmt.Sprintf(`{"component_type":2,"custom_id":%q}`, id))
}

func (h *harness) choose(user uint64, kind discord.ComponentType, id string, values ...string) string {
	h.Helper()
	list, _ := json.Marshal(append([]string{}, values...))
	answer, _ := h.send(user, 3, textID, fmt.Sprintf(`{"component_type":%d,"custom_id":%q,"values":%s,"resolved":{}}`, kind, id, list))
	return answer
}

// submit sends the window with the given ID and the text in its field.
func (h *harness) submit(user uint64, id, field, text string) (string, discord.InteractionResponseType) {
	h.Helper()
	return h.send(user, 5, textID, fmt.Sprintf(`{"custom_id":%q,"components":[{"type":18,"id":1,"component":{"type":4,"id":2,"custom_id":%q,"value":%q}}]}`, id, field, text))
}

func (h *harness) want(answer, text string) {
	h.Helper()
	if !strings.Contains(answer, text) {
		h.Errorf("got  %s\nwant %q", answer, text)
	}
}

func (h *harness) lastAnswer() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.answers) == 0 {
		return ""
	}
	return h.answers[len(h.answers)-1]
}

func queued(s player.Snapshot) (list string) {
	for _, t := range s.Queue {
		list += strings.TrimPrefix(t.Title, "Song ")
	}
	return list
}

func song(n int) source.Track {
	return source.Track{
		URL: fmt.Sprintf("https://yt.example/%d", n), Title: fmt.Sprintf("Song %d", n), Artist: "Band",
		Duration: 3 * time.Minute, Thumbnail: "https://i.example/a.jpg", Requester: 42,
	}
}
