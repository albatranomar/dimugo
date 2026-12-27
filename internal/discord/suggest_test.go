package discord

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/disgoorg/disgo/discord"

	"github.com/albatranomar/dimugo/internal/source"
)

func TestSongChoices(t *testing.T) {
	long := song(2)
	long.Title, long.Artist = strings.Repeat("ü", 300), strings.Repeat("a", 300)
	tooLong := song(3)
	tooLong.URL += strings.Repeat("x", maxChoice)

	got := songChoices([]source.Track{song(1), long, tooLong, {Title: "Radio", URL: "https://a", Live: true}})
	if len(got) != 3 {
		t.Fatalf("got %d choices, want 3", len(got))
	}
	if want := (discord.AutocompleteChoiceString{Name: "Song 1 · Band · 3:00", Value: "https://yt.example/1"}); got[0].ChoiceName() != want.Name || got[0].(discord.AutocompleteChoiceString).Value != want.Value {
		t.Errorf("got %+v, want %+v", got[0], want)
	}
	if name := got[1].ChoiceName(); utf8.RuneCountInString(name) != maxChoice || !strings.HasSuffix(name, " · 3:00") {
		t.Errorf("long name was cut badly: %q", name)
	}
	if name := got[2].ChoiceName(); name != "Radio · live" {
		t.Errorf("got %q", name)
	}
}

func TestSuggestWithoutSearching(t *testing.T) {
	b := &Bot{} // has no source, so searching would panic
	link := "https://yt.example/x"
	if got := b.suggest(t.Context(), link); len(got) != 1 || got[0].ChoiceName() != link {
		t.Errorf("link: got %v", got)
	}
	for _, input := range []string{"", link + strings.Repeat("x", maxChoice)} {
		if got := b.suggest(t.Context(), input); got == nil || len(got) != 0 {
			t.Errorf("%q: got %v, want an empty list", input, got)
		}
	}
}

func TestTypingReplacesThePreviousSearch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var ty typing
		first, doneFirst := ty.start(1)
		other, doneOther := ty.start(2)
		second, doneSecond := ty.start(1)
		if context.Cause(first) != errTypedMore {
			t.Errorf("first search: %v", context.Cause(first))
		}
		doneFirst() // must not affect the search that replaced it
		third, doneThird := ty.start(1)
		if context.Cause(second) != errTypedMore {
			t.Errorf("second search: %v", context.Cause(second))
		}
		doneSecond()
		if other.Err() != nil || third.Err() != nil {
			t.Error("an unrelated or current search was cancelled")
		}
		time.Sleep(suggestDeadline)
		synctest.Wait()
		if context.Cause(third) != context.DeadlineExceeded {
			t.Errorf("third search: %v", context.Cause(third))
		}
		doneThird()
		doneOther()
		if len(ty.current) != 0 {
			t.Errorf("%d searches left behind", len(ty.current))
		}
	})
}
