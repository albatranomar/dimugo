package discord

import (
	"strings"
	"testing"
	"time"

	"github.com/albatranomar/dimugo/internal/artwork"
	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
)

func TestPlayerCard(t *testing.T) {
	s := player.Snapshot{State: player.Paused, Current: song(1), Volume: 0, Position: 90 * time.Second, Queue: []source.Track{song(2)}}
	got := render(t, testTheme(t).playerCard(s, cardOptions{Buttons: defaultLayout, Art: artwork.Art{URL: "https://i.example/big.jpg", Color: 0x123456}}))
	for _, want := range []string{"Paused", iconPrefix + "play", "[Song 1](https://yt.example/1)", "Requested by \\u003c@42\\u003e", "1:30 \\u003c:dimugo1_bar_start_full:", "\\u003e 3:00", "Next: Song 2", "https://i.example/big.jpg", `"accent_color":1193046`} {
		if !strings.Contains(got, want) {
			t.Errorf("card lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(render(t, testTheme(t).playerCard(s, cardOptions{})), "custom_id") {
		t.Error("the read-only card has buttons")
	}
}

func TestProgress(t *testing.T) {
	tests := []struct {
		track source.Track
		at    time.Duration
		want  string
	}{
		{source.Track{Live: true}, time.Minute, "🔴 Live · 1:00"},
		{source.Track{}, time.Minute, "1:00"},
		{source.Track{Duration: time.Minute}, 0, "0:00 🔘" + strings.Repeat("▬", barPieces-1) + " 1:00"},
		{source.Track{Duration: time.Hour}, 2 * time.Hour, "2:00:00 " + strings.Repeat("▬", barPieces-1) + "🔘 1:00:00"},
	}
	for _, tt := range tests {
		if got := progress(player.Snapshot{Current: tt.track, Position: tt.at}, nil); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}
