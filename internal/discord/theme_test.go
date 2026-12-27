package discord

import (
	"errors"
	"strings"
	"testing"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
)

// testTheme is the brand's look with every face uploaded.
func testTheme(t *testing.T) theme {
	return theme{accent: 1, failed: 2, icons: testIcons(t)}
}

func TestMoods(t *testing.T) {
	all := testIcons(t)
	failed := &source.Error{Message: "This video is private."}
	playing := player.Snapshot{State: player.Playing, Current: song(1), Failure: failed, Failed: song(2)}
	tests := map[string]struct {
		got   string
		large string // the face next to the text
		small string // the face within the text
	}{
		"nothing playing": {got: render(t, testTheme(t).playerCard(player.Snapshot{}, cardOptions{})), large: moodAsleep},
		"last one failed": {got: render(t, testTheme(t).playerCard(player.Snapshot{Failure: failed, Failed: song(1)}, cardOptions{})), large: moodFailed},
		"next one plays":  {got: render(t, testTheme(t).playerCard(playing, cardOptions{})), small: moodFailed},
		"added":           {got: render(t, testTheme(t).addedCard(source.Result{Tracks: []source.Track{song(1)}}, 1)), small: moodAdded},
		"searching":       {got: render(t, testTheme(t).searchingCard("x")), large: moodSearching},
		"found nothing":   {got: render(t, testTheme(t).searchCard("x", nil)), large: moodFailed},
	}
	for name, tt := range tests {
		for _, mood := range []string{moodAsleep, moodSearching, moodFailed, moodAdded} {
			if has := strings.Contains(tt.got, all[mood].URL()); has != (mood == tt.large) {
				t.Errorf("%s: large %s: %v\n%s", name, mood, has, tt.got)
			}
			if has := strings.Contains(tt.got, ":"+iconPrefix+mood+":"); has != (mood == tt.small) {
				t.Errorf("%s: small %s: %v\n%s", name, mood, has, tt.got)
			}
		}
	}
	if got := render(t, (theme{}).playerCard(player.Snapshot{}, cardOptions{})); strings.Contains(got, "media") || !strings.Contains(got, "Nothing is playing") {
		t.Errorf("without uploaded faces: %s", got)
	}
}

func TestLookingFor(t *testing.T) {
	if got := lookingFor("a *song*"); !strings.HasSuffix(got, `-# a \*song\*`) {
		t.Error(got)
	}
	if got := lookingFor("https://youtu.be/x"); strings.Contains(got, "youtu.be") {
		t.Error(got)
	}
}

// TestFacesInAnswers checks that commands use the uploaded faces.
func TestFacesInAnswers(t *testing.T) {
	h := newHarness(t, "/does/not/exist")
	all := testIcons(t)
	h.bot.icons.Store(&all)
	h.play(alice)
	for _, command := range []string{"play" + str("song", "havana"), "search" + str("query", "havana")} {
		answer := h.command(alice, command)
		h.want(answer, "Looking for your song")
		h.want(answer, all[moodSearching].URL())
		h.want(h.lastAnswer(), all[moodFailed].URL())
	}
	h.want(render(t, h.bot.failure(errors.New("x"))), all[moodFailed].URL())
	if answer := h.command(alice, "remove"+str("song", "99")); strings.Contains(answer, "emojis") {
		t.Errorf("a face on a small reply: %s", answer)
	}
}

func TestBrandingCanBeTurnedOff(t *testing.T) {
	h := newHarness(t, "")
	answer := h.command(alice, "volume")
	h.want(answer, `"accent_color":40088`) // Lagoon

	h.bot.cfg.Branding = false
	if answer := h.command(alice, "volume"); strings.Contains(answer, `"accent_color":40088`) {
		t.Errorf("still in the brand's color: %s", answer)
	}
}
