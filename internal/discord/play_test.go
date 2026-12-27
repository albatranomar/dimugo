package discord

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/disgoorg/disgo/discord"
)

func TestHistoryAndPlaylistOffer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	script := filepath.Join(t.TempDir(), "yt-dlp")
	if err := os.WriteFile(script, []byte(`#!/bin/sh
case "$*" in
*--yes-playlist*) echo '{"_type":"playlist","title":"Mix","entries":[
	{"title":"V","url":"https://www.youtube.com/watch?v=vid"},{"title":"W","url":"https://www.youtube.com/watch?v=w"}]}';;
*) echo '{"title":"V","webpage_url":"https://www.youtube.com/watch?v=vid","url":"https://cdn.example/v","ext":"webm","acodec":"opus"}';;
esac
`), 0o700); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, script)
	h.play(alice)
	h.command(alice, "play"+str("song", "youtube.com/watch?v=vid&list=PL1"))
	h.want(h.lastAnswer(), `"custom_id":"/playlist/PL1/vid"`)
	h.click(bob, idPlaylist+"PL1/vid")
	h.want(h.lastAnswer(), "Added **1 song** from **Mix**")
	if s := h.snap(); len(s.Queue) != 2 || s.Queue[1].Title != "W" || s.Queue[1].Requester != bob {
		t.Errorf("queue: %+v", s.Queue)
	}
	h.command(admin, "playnext"+str("song", "https://www.youtube.com/watch?v=vid"))
	h.want(h.lastAnswer(), "at position 1")

	h.want(h.command(alice, "history"), "Nothing has been played")
	for i := range 12 {
		_ = h.bot.store.AddHistory(guildID, song(i+1))
	}
	h.want(h.command(alice, "history"), "1. [Song 12]")
	answer, _ := h.click(alice, idHistoryPage+"1")
	h.want(answer, "12. [Song 1]")
	h.choose(alice, discord.ComponentTypeStringSelectMenu, idHistoryAdd, "https://yt.example/1", "https://yt.example/2")
	h.want(h.lastAnswer(), "Added **2 songs**")
	if s := h.snap(); len(s.Queue) != 5 || s.Queue[4].Requester != alice {
		t.Errorf("queue: %+v", s.Queue)
	}
	h.want(h.choose(alice, discord.ComponentTypeStringSelectMenu, idHistoryAdd, "https://gone"), "no longer in the list")
}
