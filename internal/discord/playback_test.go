package discord

import (
	"errors"
	"testing"
	"time"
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
