package discord

import (
	"reflect"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/store"
)

// parse reads a layout such as "pause next / stop".
func parse(s string) (l layout) {
	for row := range strings.SplitSeq(s, "/") {
		l = append(l, strings.Fields(row))
	}
	return l
}

func (l layout) String() string {
	var rows []string
	for _, row := range l {
		rows = append(rows, strings.Join(row, " "))
	}
	return strings.Join(rows, " / ")
}

func TestDefaultLayoutHasEveryButton(t *testing.T) {
	if missing := defaultLayout.missing(); len(missing) != 0 {
		t.Errorf("without %v", missing)
	}
	if got := layoutOf(store.Settings{Buttons: defaultLayout}); !got.equal(defaultLayout) {
		t.Errorf("shown as %v", got)
	}
}

func TestMoveButton(t *testing.T) {
	const full = "previous rewind pause forward next"
	tests := []struct{ from, name, direction, want string }{
		{"pause next stop", "next", left, "next pause stop"},
		{"pause next stop", "next", right, "pause stop next"},
		{"pause next", "pause", left, "pause next"},
		{"pause next", "next", right, "pause next"},
		{"pause next", "next", down, "pause / next"},
		{"pause next", "next", up, "next / pause"},
		{"pause", "pause", down, "pause"},
		{"pause next / stop", "stop", up, "stop pause next"},
		{"pause / next stop", "stop", up, "pause stop / next"},
		{"pause / next / stop seek", "seek", down, "pause / next / stop seek"},
		{full + " / stop seek", "seek", up, "previous seek pause forward next / stop rewind"},
		{"stop seek / " + full, "stop", down, "previous seek / stop rewind pause forward next"},
		{"pause", "stop", left, "pause"},
	}
	for _, tt := range tests {
		from := parse(tt.from)
		if got := from.move(tt.name, tt.direction); got.String() != tt.want {
			t.Errorf("%s: %s %s: got %s, want %s", tt.from, tt.name, tt.direction, got, tt.want)
		}
		if from.String() != tt.from {
			t.Errorf("%s was changed to %s", tt.from, from)
		}
	}
}

func TestAddAndRemoveButtons(t *testing.T) {
	const full = "previous rewind pause forward next"
	tests := []struct{ from, add, remove, want string }{
		{"pause", "stop", "", "pause stop"},
		{"pause", "pause", "", "pause"},
		{full, "stop", "", full + " / stop"},
		{"queue / stop / " + full, "seek", "", "queue seek / stop / " + full},
		{"pause / stop", "", "pause", "stop"},
		{"pause", "", "stop", "pause"},
	}
	for _, tt := range tests {
		from := parse(tt.from)
		got := from
		if tt.add != "" {
			got = from.add(tt.add)
		} else {
			got = from.remove(tt.remove)
		}
		if got.String() != tt.want || from.String() != tt.from {
			t.Errorf("%+v: got %s, and the old one is %s", tt, got, from)
		}
	}
}

// A file may be from another version, or edited by hand.
func TestStrangeSavedLayouts(t *testing.T) {
	for in, want := range map[string]string{
		"pause lyrics pause / / stop pause":       "pause / stop",
		"previous rewind pause forward next stop": "previous rewind pause forward next",
		"pause / next / stop / seek":              "pause / next / stop",
		"lyrics":                                  defaultLayout.String(),
	} {
		if got := layoutOf(store.Settings{Buttons: parse(in)}); got.String() != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func TestLayoutEditor(t *testing.T) {
	h := newHarness(t, "")
	h.play(alice)
	saved := func() string { return layout(h.bot.settings(guildID).Buttons).String() }

	for _, id := range []string{idLayout, idSettings, idLayoutPick + "stop", idLayoutMove + "stop/up", idLayoutRemove + "stop", idLayoutReset} {
		answer, _ := h.click(alice, id)
		h.want(answer, "Only people who can manage")
	}
	h.want(h.choose(alice, discord.ComponentTypeStringSelectMenu, idLayoutAdd, "stop"), "Only people who can manage")
	h.want(h.command(admin, "settings"), idLayout)

	answer, how := h.click(admin, idLayout)
	h.want(answer, idLayoutPick+"seek")
	if how != discord.InteractionResponseTypeUpdateMessage || strings.Contains(answer, idLayoutMove) || strings.Contains(answer, idLayoutAdd) {
		t.Errorf("opened with %v: %s", how, answer)
	}
	answer, _ = h.click(admin, idLayoutPick+"stop")
	h.want(answer, "**Stop**")
	h.want(answer, idLayoutMove+"stop/left")

	answer, _ = h.click(admin, idLayoutMove+"stop/left")
	h.want(answer, "**Stop**") // still selected
	if want := "previous rewind pause forward next / shuffle repeat seek queue favorite / quieter stop louder"; saved() != want {
		t.Errorf("saved %s", saved())
	}
	h.click(admin, idLayoutMove+"stop/right")
	if h.bot.settings(guildID).Buttons != nil {
		t.Error("the default was saved, so it could never change")
	}

	answer, _ = h.click(admin, idLayoutRemove+"stop")
	h.want(answer, idLayoutAdd)
	h.want(h.choose(admin, discord.ComponentTypeStringSelectMenu, idLayoutAdd, "stop"), "**Stop**")
	h.want(h.choose(admin, discord.ComponentTypeStringSelectMenu, idLayoutAdd, "lyrics"), "Something went wrong")

	for _, b := range cardButtons {
		h.click(admin, idLayoutRemove+b.name)
	}
	if saved() != "stop" {
		t.Errorf("removing everything left %s", saved())
	}
	if got := render(t, h.bot.theme().playerCard(h.snap(), cardOptions{Buttons: layoutOf(h.bot.settings(guildID))})); strings.Count(got, "custom_id") != 1 {
		t.Errorf("the player has other buttons: %s", got)
	}
	h.click(admin, idLayoutReset)
	if h.bot.settings(guildID).Buttons != nil {
		t.Error("not reset")
	}
	answer, _ = h.click(admin, idSettings)
	h.want(answer, "### Settings")
}

func TestSeekIconsShowTheSeconds(t *testing.T) {
	for saved, want := range map[int]string{0: "_10", 60: "_60", 7: "_10"} {
		s := store.Settings{SeekSeconds: saved}
		o := cardOptions{Buttons: layoutOf(s), SeekSeconds: seekSeconds(s)}
		got := render(t, testTheme(t).playerCard(player.Snapshot{State: player.Playing, Current: song(1)}, o))
		for _, name := range []string{"rewind", "forward"} {
			if icon := `"name":"` + iconPrefix + name + want + `"`; !strings.Contains(got, icon) {
				t.Errorf("%d seconds: no %s in %s", saved, icon, got)
			}
		}
	}
	for _, n := range seekChoices {
		for _, name := range []string{"rewind", "forward"} {
			b, _ := findButton(name)
			if plainIcons[b.icon(n)] == "" {
				t.Errorf("no icon for %s", b.icon(n))
			}
		}
	}
}

func TestButtonsFollowTheSong(t *testing.T) {
	disabled := func(s player.Snapshot) (names []string) {
		for _, b := range cardButtons {
			c := discord.NewSecondaryButton("", b.id)
			if b.adapt != nil {
				c = b.adapt(c, s, nil)
			}
			if c.Disabled {
				names = append(names, b.name)
			}
		}
		return names
	}
	live := song(1)
	live.Live, live.Duration = true, 0
	if got := disabled(player.Snapshot{State: player.Playing, Current: live, Volume: 100}); !reflect.DeepEqual(got, []string{"rewind", "forward", "shuffle", "seek"}) {
		t.Errorf("live: %v", got)
	}
	if got := disabled(player.Snapshot{State: player.Loading, Current: song(1), Volume: player.MaxVolume}); !reflect.DeepEqual(got, []string{"pause", "shuffle", "louder"}) {
		t.Errorf("loading: %v", got)
	}
}
