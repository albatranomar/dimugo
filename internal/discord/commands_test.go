package discord

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/disgoorg/disgo/discord"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
)

func TestEveryCommandHasAHandler(t *testing.T) {
	h := newHarness(t, "")
	for _, c := range commands {
		c := c.(discord.SlashCommandCreate)
		if len(c.Description) > 100 {
			t.Errorf("the description of /%s is too long", c.Name)
		}
		var subs []discord.ApplicationCommandOptionSubCommand
		options := c.Options
		for _, o := range c.Options {
			if s, ok := o.(discord.ApplicationCommandOptionSubCommand); ok {
				subs, options = append(subs, s), append(options, s.Options...)
			}
		}
		for _, o := range options {
			b, _ := json.Marshal(o)
			var v struct{ Description string }
			_ = json.Unmarshal(b, &v)
			if len(v.Description) == 0 || len(v.Description) > 100 {
				t.Errorf("/%s %s has a bad description", c.Name, o.OptionName())
			}
		}
		// These fail if nothing answers.
		if len(subs) == 0 {
			h.command(admin, c.Name+str("song", ""))
		}
		for _, s := range subs {
			h.command(admin, c.Name+sub(s.Name, str("name", "x")))
		}
	}
}

func TestExplain(t *testing.T) {
	tests := []struct {
		err      error
		want     string
		expected bool
	}{
		{fmt.Errorf("wrapped: %w", userError("Hi.")), "Hi.", true},
		{&source.Error{Message: "No."}, "No.", true},
		{errors.Join(nil, player.ErrNothingPlaying), "Nothing is playing right now.", true},
		{errors.New("secret detail"), "Something went wrong. The details are in the bot's log.", false},
	}
	for _, tt := range tests {
		if got, expected := explain(tt.err); got != tt.want || expected != tt.expected {
			t.Errorf("explain(%v) = %q, %v", tt.err, got, expected)
		}
	}
}
