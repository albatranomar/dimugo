package discord

import (
	"errors"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
)

func TestVolumeIsKeptForNextTime(t *testing.T) {
	h := newHarness(t, "")
	h.want(h.command(alice, "volume"+num("level", 5)), "manage this server")
	h.want(h.command(admin, "volume"+num("level", 0)), "0%")
	h.want(h.command(admin, "repeat"+str("mode", "one")), "Repeating one song")
	h.want(h.command(alice, "volume"), "The volume is 0%")
	if h.bot.volume(guildID) != 0 || h.bot.volume(guildID+1) != 100 {
		t.Error("wrong volume")
	}
}

func TestParseSeek(t *testing.T) {
	tests := []struct {
		in       string
		want     time.Duration
		relative bool
	}{
		{"1:30", 90 * time.Second, false}, {"90", 90 * time.Second, false}, {"1m30s", 90 * time.Second, false},
		{"1:02:03", time.Hour + 2*time.Minute + 3*time.Second, false}, {"0", 0, false},
		{"+30", 30 * time.Second, true}, {"-1:00", -time.Minute, true}, {"- 90s", -90 * time.Second, true},
	}
	for _, tt := range tests {
		if got, relative, err := parseSeek(tt.in); err != nil || got != tt.want || relative != tt.relative {
			t.Errorf("%q: got %v, %v, %v", tt.in, got, relative, err)
		}
	}
	for _, in := range []string{"", "+", "x", "1:99", "1:2:3:4", "--5", "+-5", "+-5s", "++5s", "1:", ":30", "99999999999", "9999h", "NaN", "1:-5"} {
		var ue userError
		if got, _, err := parseSeek(in); !errors.As(err, &ue) {
			t.Errorf("%q: got %v, %v", in, got, err)
		}
	}
}

func TestSeekButtons(t *testing.T) {
	h := newHarness(t, "")
	answer, _ := h.click(alice, idForward)
	h.want(answer, "Nothing is playing")
	h.play(alice, bob)
	near := func(want time.Duration) {
		t.Helper()
		if got := h.snap().Position; got < want || got > want+5*time.Second {
			t.Errorf("at %v, want %v", got, want)
		}
	}

	for _, id := range []string{idForward, idForward, idForward, idRewind} {
		if answer, how := h.click(alice, id); how != discord.InteractionResponseTypeDeferredUpdateMessage {
			t.Errorf("%s: got %v, %s", id, how, answer)
		}
	}
	near(20 * time.Second)

	answer = h.choose(admin, discord.ComponentTypeStringSelectMenu, idLayoutSeek, "30")
	h.want(answer, `"value":"30","description":"With the back and forward buttons","default":true`)
	h.click(alice, idForward)
	near(50 * time.Second)
	h.want(h.choose(admin, discord.ComponentTypeStringSelectMenu, idLayoutSeek, "31"), "Something went wrong")
	h.want(h.choose(alice, discord.ComponentTypeStringSelectMenu, idLayoutSeek, "5"), "Only people who can manage")

	answer, how := h.click(alice, idSeek)
	if how != discord.InteractionResponseTypeModal {
		t.Errorf("answered with %v", how)
	}
	h.want(answer, "Up to 3:00")
	h.want(answer, idSeekTo+"1")
	if answer, how := h.submit(alice, idSeekTo+"1", idSeekTime, "1:30"); how != discord.InteractionResponseTypeDeferredUpdateMessage {
		t.Errorf("got %v, %s", how, answer)
	}
	near(90 * time.Second)
	h.submit(alice, idSeekTo+"1", idSeekTime, "-30")
	near(60 * time.Second)

	for text, want := range map[string]string{"x": "I don't understand", "4:00": "past the end"} {
		answer, _ := h.submit(alice, idSeekTo+"1", idSeekTime, text)
		h.want(answer, want)
	}
	answer, _ = h.submit(alice, idSeekTo+"9", idSeekTime, "1:00")
	h.want(answer, "already over")
	for _, id := range []string{idRewind, idSeek} {
		answer, _ := h.click(bob, id)
		h.want(answer, "Only a DJ or the person")
	}
	answer, _ = h.submit(bob, idSeekTo+"1", idSeekTime, "0")
	h.want(answer, "Only a DJ or the person")
	answer, _ = h.click(elsewhere, idForward)
	h.want(answer, "Join")
	near(60 * time.Second)
}
