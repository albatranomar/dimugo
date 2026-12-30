package discord

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/disgoorg/disgo/discord"

	"github.com/albatranomar/dimugo/internal/artwork"
	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/release"
	"github.com/albatranomar/dimugo/internal/source"
	"github.com/albatranomar/dimugo/internal/store"
)

func render(t *testing.T, m discord.MessageCreate) string {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// checkLimits enforces Discord's rules, which would otherwise only show up as
// rejected messages.
func checkLimits(t *testing.T, m discord.MessageCreate) {
	t.Helper()
	if !m.Flags.Has(discord.MessageFlagIsComponentsV2) || m.Content != "" {
		t.Error("not a Components V2 message")
	}
	if a := m.AllowedMentions; a == nil || len(a.Parse)+len(a.Users)+len(a.Roles) != 0 {
		t.Error("the message could ping people")
	}
	components, text, ids := 0, 0, map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			if kind, ok := v["type"].(float64); ok {
				components++
				if content, ok := v["content"].(string); ok {
					text += utf8.RuneCountInString(content)
					if content == "" {
						t.Error("empty text")
					}
				}
				if id, ok := v["custom_id"].(string); ok {
					if ids[id] || len(id) > 100 {
						t.Errorf("custom ID %q is repeated or too long", id)
					}
					ids[id] = true
				}
				if options, ok := v["options"].([]any); ok {
					values := map[any]bool{}
					for _, o := range options {
						values[o.(map[string]any)["value"]] = true
					}
					if len(values) != len(options) || len(options) == 0 || len(options) > 25 {
						t.Errorf("a menu has %d options and %d different values", len(options), len(values))
					}
				}
				if kind == 1 && len(v["components"].([]any)) > 5 {
					t.Error("more than 5 buttons in a row")
				}
			}
			for _, x := range v {
				walk(x)
			}
		}
	}
	var tree any
	if err := json.Unmarshal([]byte(render(t, m)), &tree); err != nil {
		t.Fatal(err)
	}
	walk(tree.(map[string]any)["components"])
	if components > 40 || text > 4000 {
		t.Errorf("%d components and %d characters, limits are 40 and 4000", components, text)
	}
}

func TestCardsStayWithinDiscordLimits(t *testing.T) {
	long := song(1)
	long.Title, long.Artist = strings.Repeat("*", 500), strings.Repeat("_", 500)
	queue := make([]source.Track, 95)
	for i := range queue {
		queue[i] = long
	}
	full := player.Snapshot{
		State: player.Playing, Current: long, Queue: queue, Volume: 100, Position: time.Hour,
		Failure: &source.Error{Message: strings.Repeat("x", 220)}, Failed: long,
	}
	tracks := queue[:searchResults]
	for i := range tracks {
		tracks[i].URL = fmt.Sprintf("https://yt.example/%d", i)
	}
	distinct := make([]source.Track, 95)
	for i := range distinct {
		distinct[i] = long
		distinct[i].URL = fmt.Sprintf("https://yt.example/%0*d", 100+i*2, i)
	}
	lists := make([]store.Playlist, store.MaxPlaylists)
	for i := range lists {
		lists[i] = store.Playlist{ID: i, Name: strings.Repeat("_", maxPlaylistName), Owner: 1 << 62, Songs: distinct}
	}
	art := artwork.Art{URL: "https://i.example/a.jpg", Color: 0x123456}
	cards := map[string]discord.MessageCreate{
		"player":         testTheme(t).playerCard(full, cardOptions{Buttons: defaultLayout, Votes: 1, Needed: 2, Art: art}),
		"player plain":   theme{}.playerCard(full, cardOptions{Buttons: defaultLayout}),
		"player idle":    testTheme(t).playerCard(player.Snapshot{}, cardOptions{Buttons: defaultLayout}),
		"bare song":      testTheme(t).playerCard(player.Snapshot{State: player.Loading, Current: source.Track{Title: "x", URL: "https://a"}}, cardOptions{Buttons: defaultLayout}),
		"queue":          testTheme(t).queueCard(full, 3),
		"queue empty":    testTheme(t).queueCard(player.Snapshot{}, 0),
		"search":         testTheme(t).searchCard(strings.Repeat("q", 6000), tracks),
		"added":          testTheme(t).addedCard(source.Result{Tracks: tracks[:1]}, 3),
		"added list":     testTheme(t).addedCard(source.Result{Tracks: tracks, Playlist: strings.Repeat("p", 5000)}, 0),
		"player compact": testTheme(t).playerCard(full, cardOptions{Buttons: defaultLayout, Compact: true, Votes: 1, Needed: 2}),
		"history":        testTheme(t).historyCard(distinct, 9),
		"favorites":      testTheme(t).savedCard(savedList{favoritesID, "Your favorites", distinct, true}, 1),
		"favorites none": testTheme(t).savedCard(savedList{id: favoritesID}, 0),
		"playlist":       testTheme(t).savedCard(savedList{"12", strings.Repeat("*", maxPlaylistName), distinct, true}, 9),
		"playlist short": testTheme(t).savedCard(savedList{"12", "x", distinct[:1], false}, 0),
		"playlist empty": testTheme(t).savedCard(savedList{id: "12", name: "x"}, 0),
		"playlists":      testTheme(t).playlistsCard(lists),
		"playlists none": testTheme(t).playlistsCard(nil),
		"history empty":  testTheme(t).historyCard(nil, 0),
		"search nothing": testTheme(t).searchCard("x", []source.Track{{URL: "https://" + strings.Repeat("x", 100)}}),
		"offer":          testTheme(t).addedCard(source.Result{Tracks: tracks[:1], ListID: strings.Repeat("l", 41), VideoID: "dQw4w9WgXcQ"}, 1),
		"offer too long": testTheme(t).addedCard(source.Result{Tracks: tracks[:1], ListID: strings.Repeat("l", 64), VideoID: strings.Repeat("v", 64)}, 1),
		"settings":       testTheme(t).settingsCard(1, store.Settings{DJRole: 2, TextChannel: 3, VoiceChannel: 4, SkipPercent: 55, VoiceStatus: true}, false, &release.Release{Version: "1.10.0", URL: "https://github.example/v1.10.0"}),
		"buttons":        testTheme(t).layoutCard(store.Settings{HideButtons: true, Buttons: parse("previous rewind pause forward next / shuffle repeat seek queue favorite / quieter louder")}, "seek"),
		"buttons few":    testTheme(t).layoutCard(store.Settings{Buttons: [][]string{{"pause"}, {"stop"}, {"seek"}}}, "stop"),
		"error message":  testTheme(t).failedCard(strings.Repeat("e", 300)),
		"searching":      testTheme(t).searchingCard(lookingFor(strings.Repeat("*", 6000))),
		"idle, failed":   testTheme(t).playerCard(player.Snapshot{Failure: full.Failure, Failed: long}, cardOptions{}),
	}
	for name, card := range cards {
		t.Run(name, func(t *testing.T) { checkLimits(t, card) })
	}
}

func TestTitlesCannotInjectMarkdown(t *testing.T) {
	got := link(source.Track{Title: "**x** [y](z) <@1>\n# `c`", URL: "https://a/b) c(d"})
	want := "[\\*\\*x\\*\\* \\[y\\](z) \\<@1\\> \\# \\`c\\`](https://a/b%29%20c%28d)"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
