package discord

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"

	"github.com/albatranomar/dimugo/internal/source"
	"github.com/albatranomar/dimugo/internal/store"
)

func TestFavorites(t *testing.T) {
	h := newHarness(t, "")
	h.want(h.command(alice, "favorites"), "no favorites yet")
	h.want(h.command(alice, "favorite"), "Nothing is playing")
	s := h.play(bob, bob, bob)

	answer, _ := h.click(alice, idFavorite)
	h.want(answer, "Saved [Song 1]")
	h.want(answer, `"flags":32832`) // only alice sees it
	h.want(h.command(alice, "favorite"), "already in your")
	if _, err := s.player.Skip(); err != nil {
		t.Fatal(err)
	}
	h.want(h.command(alice, "favorite"), "Saved [Song 2]")
	h.want(h.command(alice, "favorites"), `1. [Song 2](https://yt.example/2) `)
	h.want(h.command(bob, "favorites"), "no favorites yet")

	h.click(alice, "/saved/me/play")
	h.want(h.lastAnswer(), "Added **2 songs** from **Your favorites**")
	snap := h.snap()
	if got := queued(snap); got != "321" || snap.Queue[1].Requester != alice || snap.Queue[0].Requester != bob {
		t.Errorf("queue is %+v", snap.Queue)
	}
	h.choose(alice, discord.ComponentTypeStringSelectMenu, "/saved/me/add", "https://yt.example/1")
	if got := queued(h.snap()); got != "3211" {
		t.Errorf("queue is %s", got)
	}
	if h.bot.store.Favorites(alice)[0].Requester != 0 {
		t.Error("playing changed the saved songs")
	}
	h.want(h.choose(alice, discord.ComponentTypeStringSelectMenu, "/saved/me/remove/0", "https://yt.example/2"), "1. [Song 1]")
	h.want(h.choose(alice, discord.ComponentTypeStringSelectMenu, "/saved/me/remove/0", "https://yt.example/1"), "no favorites yet")
	answer, _ = h.click(alice, "/saved/me/play")
	h.want(answer, "no songs in that list")

	h.bot.cfg.MaxPlaylist = 1
	h.command(bob, "favorite")
	if _, err := s.player.Skip(); err != nil {
		t.Fatal(err)
	}
	h.want(h.command(bob, "favorite"), "which is the most")
}

func TestPlaylists(t *testing.T) {
	h := newHarness(t, "")
	playlist := func(user uint64, action string, options ...string) string {
		t.Helper()
		return h.command(user, "playlist"+sub(action, options...))
	}
	rock := str("name", "Rock *n* Roll")
	h.want(playlist(alice, "show"), "no playlists yet")
	h.want(playlist(alice, "save", rock), "Nothing is playing")
	s := h.play(bob, bob, bob, bob)
	h.want(playlist(alice, "save", str("name", "  ")), "Give the playlist a name")
	h.want(playlist(alice, "save", str("name", strings.Repeat("é", 51))), "Give the playlist a name")
	h.want(playlist(alice, "save", rock), `Saved **4 songs** as **Rock \\*n\\* Roll**`)
	h.want(playlist(bob, "save", str("name", "rock *N* roll ")), "already is a playlist")

	// Everyone can see and play it, but only alice and DJs can change it.
	h.want(playlist(bob, "show"), `4 songs · \u003c@3\u003e`)
	shown := playlist(bob, "show", rock)
	h.want(shown, "4. [Song 4]")
	if strings.Contains(shown, "/remove/") {
		t.Error("bob is offered to remove songs")
	}
	h.want(playlist(alice, "show", rock), "/saved/1/remove/0")
	h.want(playlist(admin, "show", rock), "/saved/1/remove/0")
	h.want(h.choose(bob, discord.ComponentTypeStringSelectMenu, idPlaylists, "1"), "1. [Song 1]")
	h.want(h.choose(bob, discord.ComponentTypeStringSelectMenu, "/saved/1/remove/0", "https://yt.example/1"), "Only a DJ or the person who made")
	h.want(playlist(bob, "add", rock), `Only \u003c@3\u003e or a DJ can change`)
	h.want(playlist(bob, "delete", rock), `Only \u003c@3\u003e or a DJ can change`)

	h.want(playlist(alice, "add", rock), "already has that")
	h.want(playlist(bob, "add", str("name", "mine")), "Created **mine** with [Song 1]")
	if _, err := s.player.Skip(); err != nil {
		t.Fatal(err)
	}
	h.want(playlist(bob, "add", str("name", "MINE")), "Added [Song 2](https://yt.example/2) to **mine**")
	h.want(h.choose(alice, discord.ComponentTypeStringSelectMenu, "/saved/1/remove/0", "https://yt.example/1", "https://yt.example/4"), "2 songs")

	playlist(bob, "play", rock)
	h.want(h.lastAnswer(), `Added **2 songs** from **Rock \\*n\\* Roll**`)
	if got := queued(h.snap()); got != "3423" {
		t.Errorf("queue is %s", got)
	}
	h.want(playlist(elsewhere, "play", rock), "already playing in")
	h.want(playlist(bob, "play", str("name", "nope")), "no playlist named **nope**")

	suggest := func(user uint64, action, input string) string {
		t.Helper()
		answer, _ := h.send(user, 4, textID, `{"id":"1","type":1,"name":"playlist","options":[{"type":1,"name":"`+action+`","options":[{"type":3,"name":"name","value":"`+input+`","focused":true}]}]}`)
		return answer
	}
	for _, tt := range []struct {
		user          uint64
		action, input string
		want          int
	}{{bob, "play", "", 2}, {bob, "play", "ROCK", 1}, {bob, "delete", "", 1}, {bob, "add", "", 1}, {admin, "delete", "", 2}} {
		if got := suggest(tt.user, tt.action, tt.input); strings.Count(got, `"value"`) != tt.want {
			t.Errorf("%+v: got %s", tt, got)
		}
	}

	h.bot.cfg.MaxPlaylist = 2
	h.want(playlist(admin, "add", rock), "already has")
	if _, err := s.player.Skip(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.player.Skip(); err != nil {
		t.Fatal(err)
	}
	h.want(playlist(admin, "add", rock), "is full")
	h.want(playlist(dj, "delete", rock), "Only") // no DJ role is set yet
	if _, err := h.bot.store.Update(guildID, func(s *store.Settings) { s.DJRole = djRole }); err != nil {
		t.Fatal(err)
	}
	h.want(playlist(dj, "delete", rock), "Deleted")
	answer, _ := h.click(alice, "/saved/1/play")
	h.want(answer, "no longer exists")
}

func TestAddingASearchToAPlaylist(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	ytdlp := filepath.Join(t.TempDir(), "yt-dlp")
	script := `#!/bin/sh
case "$*" in *nothing*) echo '{"_type":"playlist","entries":[]}' ;;
*) echo '{"_type":"playlist","title":"Mix","entries":[{"title":"A","webpage_url":"https://yt.example/a"},{"title":"B","webpage_url":"https://yt.example/b"}]}' ;; esac`
	if err := os.WriteFile(ytdlp, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, ytdlp)
	add := func(song string) string {
		t.Helper()
		h.want(h.command(alice, "playlist"+sub("add", str("name", "x"), str("song", song))), "Looking for your song")
		return h.lastAnswer()
	}
	h.want(add("nothing"), "couldn't find anything")
	if n := len(h.bot.store.Playlists(guildID)); n != 0 {
		t.Errorf("a failed search made %d playlists", n)
	}
	h.want(add("https://yt.example/mix"), "Created **x** with **2 songs**")
	h.want(add("https://yt.example/mix"), "already has that")
	want := source.Track{URL: "https://yt.example/a", Title: "A"}
	if got := h.bot.store.Playlists(guildID)[0].Songs[0]; got != want {
		t.Errorf("got %+v", got)
	}
}
