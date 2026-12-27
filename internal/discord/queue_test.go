package discord

import (
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
)

func TestPeopleManageTheirOwnSongs(t *testing.T) {
	h := newHarness(t, "")
	h.play(alice, alice, bob, alice, bob, alice)
	h.want(h.command(alice, "remove"+str("song", "2")), "Only a DJ or")
	h.want(h.command(alice, "remove"+str("song", "9")), "no such position")
	h.want(h.command(alice, "remove"+str("song", "what")), "Pick a song")
	h.want(h.command(alice, "remove"+str("song", "9 https://yt.example/4")), "Removed [Song 4]") // it moved
	h.want(h.command(alice, "remove"+str("song", "3 https://yt.example/4")), "no longer in the queue")
	h.want(h.command(bob, "remove"+` {"type":6,"name":"user","value":"3"}`), "manage this server")
	h.want(h.command(alice, "seek"+str("time", "1:30")), "Jumped to 1:30")
	h.want(h.command(bob, "seek"+str("time", "1:30")), "person who asked for this song")
	h.want(h.command(alice, "seek"+str("time", "3:00")), "which is 3:00 long")
	h.want(h.command(alice, "seek"+str("time", "x")), "don't understand")
	h.want(h.command(alice, "shuffle"), "Shuffled your songs: 2 songs")
	h.want(h.command(admin, "shuffle"), "Shuffled the queue: 4 songs")

	answer, _ := h.send(bob, 4, textID, `{"id":"1","type":1,"name":"remove","options":[{"type":3,"name":"song","value":"","focused":true}]}`)
	if strings.Count(answer, `"name"`) != 3 || !strings.Contains(answer, "All my songs") {
		t.Errorf("suggestions: %s", answer)
	}
	h.want(h.command(admin, "remove"+` {"type":6,"name":"user","value":"3"}`), "2 songs")
	h.want(h.command(bob, "remove"+str("song", "all")), "Removed your songs: 2 songs")
	h.want(h.command(bob, "remove"+str("song", "all")), "none of your songs")
	h.want(h.command(alice, "play"), "Tell me what to play")
}

func TestQueuedChoices(t *testing.T) {
	queue := make([]source.Track, 60)
	for i := range queue {
		queue[i] = song(i + 1)
		queue[i].Title += strings.Repeat("ß", 200)
		queue[i].URL += strings.Repeat("x", i*3)
	}
	choices := queuedChoices(queue, "", 0)
	if len(choices) != maxChoices-1 {
		t.Errorf("%d choices", len(choices))
	}
	for i, c := range choices {
		c := c.(discord.AutocompleteChoiceString)
		if n := len([]rune(c.Name)); n > maxChoice || len(c.Value) > maxChoice {
			t.Errorf("choice %d is too long: %d, %d", i, n, len(c.Value))
		}
		if at, err := findQueued(queue, c.Value); err != nil || at != i+1 {
			t.Errorf("%q is at %d, %v", c.Value, at, err)
		}
	}
	if got := queuedChoices(queue, "song 33", 0); len(got) != 1 {
		t.Errorf("%d matches", len(got))
	}
}

func TestQueuePages(t *testing.T) {
	s := player.Snapshot{}
	for i := range 25 {
		s.Queue = append(s.Queue, song(i+1))
	}
	for page, want := range map[int]string{-1: "Page 1 of 3", 0: "Page 1 of 3", 2: "Page 3 of 3", 99: "Page 3 of 3"} {
		if got := render(t, testTheme(t).queueCard(s, page)); !strings.Contains(got, want) {
			t.Errorf("page %d lacks %q", page, want)
		}
	}
	if got := render(t, testTheme(t).queueCard(s, 2)); !strings.Contains(got, "25. [Song 25]") || strings.Contains(got, "[Song 20]") {
		t.Errorf("wrong songs on the last page: %s", got)
	}
}
