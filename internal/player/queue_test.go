package player

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/albatranomar/dimugo/internal/source"
)

func urls(tracks []source.Track) (s string) {
	for _, t := range tracks {
		s += t.URL
	}
	return s
}

// by builds tracks from pairs such as "a1", a song named a from person 1.
func by(songs ...string) (tracks []source.Track) {
	for _, s := range songs {
		tracks = append(tracks, source.Track{URL: s[:1], Requester: uint64(s[1] - '0')})
	}
	return tracks
}

func TestQueueEditing(t *testing.T) {
	run(t, Options{}, func(p *Player, _ *opener, _ *atomic.Int32) {
		_, _ = p.Enqueue(by("x9", "a1", "b2", "c1", "d2", "e3")...)
		check := func(want string) {
			t.Helper()
			if got := urls(snap(t, p).Queue); got != want {
				t.Errorf("queue = %q, want %q", got, want)
			}
		}
		if _, removed, err := p.Remove(1, 2); removed || err != nil {
			t.Errorf("removed someone else's song, err %v", err)
		}
		if got, removed, _ := p.Remove(1, 1); !removed || got.URL != "a" {
			t.Errorf("removed %v %q", removed, got.URL)
		}
		check("bcde")
		if got, _ := p.Move(4, 1); got.URL != "e" {
			t.Errorf("moved %q", got.URL)
		}
		check("ebcd")
		_, _ = p.Move(1, 4)
		check("bcde")
		if n, _ := p.RemoveBy(2); n != 2 {
			t.Errorf("removed %d", n)
		}
		check("ce")
		if pos, _ := p.EnqueueNext(track("n")); pos != 1 {
			t.Errorf("position = %d", pos)
		}
		check("nce")
		if got, _ := p.SkipTo(3); got.URL != "e" || snap(t, p).Current.URL != "e" {
			t.Errorf("skipped to %q", got.URL)
		}
		check("")
		for _, err := range []error{
			func() error { _, _, err := p.Remove(1, 0); return err }(),
			func() error { _, err := p.Move(0, 1); return err }(),
			func() error { _, err := p.SkipTo(1); return err }(),
		} {
			if !errors.Is(err, ErrPosition) {
				t.Errorf("err = %v", err)
			}
		}
	})
}

func TestFairQueue(t *testing.T) {
	run(t, Options{Fair: true}, func(p *Player, _ *opener, _ *atomic.Int32) {
		_, _ = p.Enqueue(by("x9")...)
		_, _ = p.Enqueue(by("a1", "b1", "c1")...)
		if pos, _ := p.Enqueue(by("d2", "e2")...); pos != 2 {
			t.Errorf("position = %d, want 2", pos)
		}
		_, _ = p.Enqueue(by("f3")...)
		if got := urls(snap(t, p).Queue); got != "adfbec" {
			t.Errorf("queue = %q, want adfbec", got)
		}
	})
	if got := urls(fairly(by("a1", "b1", "c1", "d2", "e3"))); got != "adebc" {
		t.Errorf("reordered to %q, want adebc", got)
	}
}

func TestShuffleKeepsOthersInPlace(t *testing.T) {
	changed := false
	for range 50 {
		q := by("a1", "x2", "b1", "y2", "c1", "d1")
		if n := shuffle(q, 1); n != 4 {
			t.Fatalf("shuffled %d", n)
		}
		if q[1].URL != "x" || q[3].URL != "y" {
			t.Fatalf("moved someone else's song: %q", urls(q))
		}
		changed = changed || urls(q) != "axbycd"
	}
	if !changed {
		t.Error("the order never changed")
	}
}
