package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/albatranomar/dimugo/internal/audio"
	"github.com/albatranomar/dimugo/internal/source"
)

// packet is a 20 ms Opus packet, which passes through at full volume.
var packet = []byte{31 << 3, 1, 2, 3}

type song struct {
	left   int
	closed atomic.Bool
}

func (s *song) Read() (audio.Unit, error) {
	if s.left == 0 {
		return audio.Unit{}, io.EOF
	}
	s.left--
	return audio.Unit{Opus: packet}, nil
}

func (s *song) Close() error { s.closed.Store(true); return nil }

// opener makes every track 1 second long and takes a second to open it.
type opener struct {
	mu         sync.Mutex
	opened     []*song
	prefetched []string
}

// Open ignores being cancelled, like a download that finishes just then.
func (o *opener) Open(_ context.Context, t source.Track, start time.Duration) (source.Track, audio.Source, error) {
	time.Sleep(time.Second)
	if t.URL == "bad" {
		return t, nil, errors.New("broken")
	}
	s := &song{left: 50 - int(start/(20*time.Millisecond))}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opened = append(o.opened, s)
	t.Title = "opened " + t.URL
	t.Duration = time.Second
	return t, s, nil
}

func (o *opener) Prefetch(_ context.Context, t source.Track) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.prefetched = append(o.prefetched, t.URL)
}

func (o *opener) songs() []*song {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.opened)
}

func track(url string) source.Track { return source.Track{URL: url} }

// run starts a player with a goroutine that sends audio like Discord does.
func run(t *testing.T, opts Options, test func(*Player, *opener, *atomic.Int32)) {
	synctest.Test(t, func(t *testing.T) {
		o := &opener{}
		if opts.IdleTimeout == 0 {
			opts.IdleTimeout = time.Hour
		}
		if opts.AloneTimeout == 0 {
			opts.AloneTimeout = time.Minute
		}
		opts.Volume = 100
		p := New(o, opts)
		var sent atomic.Int32
		stop := make(chan struct{})
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
				if f, _ := p.ProvideOpusFrame(); f != nil {
					sent.Add(1)
				}
			}
		}()
		test(p, o, &sent)
		p.Close()
		close(stop)
		time.Sleep(2 * time.Second) // until a song that is still being opened is done
		for i, s := range o.songs() {
			if !s.closed.Load() {
				t.Errorf("song %d was never closed", i)
			}
		}
	})
}

func snap(t *testing.T, p *Player) Snapshot {
	t.Helper()
	s, err := p.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPlaysQueueInOrder(t *testing.T) {
	run(t, Options{}, func(p *Player, o *opener, sent *atomic.Int32) {
		if pos, _ := p.Enqueue(track("a")); pos != 0 {
			t.Errorf("position = %d, want 0", pos)
		}
		if pos, _ := p.Enqueue(track("b"), track("c")); pos != 1 {
			t.Errorf("position = %d, want 1", pos)
		}
		if s := snap(t, p); s.State != Loading || s.Current.URL != "a" {
			t.Errorf("state %v, current %q", s.State, s.Current.URL)
		}
		time.Sleep(1500 * time.Millisecond)
		s := snap(t, p)
		if s.State != Playing || s.Current.Title != "opened a" || len(s.Queue) != 2 {
			t.Errorf("unexpected %+v", s)
		}
		if s.Position < 400*time.Millisecond || s.Position > 600*time.Millisecond {
			t.Errorf("position = %v", s.Position)
		}
		o.mu.Lock()
		if !slices.Equal(o.prefetched, []string{"b"}) {
			t.Errorf("prefetched %v, want [b]", o.prefetched)
		}
		o.mu.Unlock()
		time.Sleep(10 * time.Second)
		if s := snap(t, p); s.State != Idle || s.Played != 3 || sent.Load() != 150 {
			t.Errorf("state %v, played %d, sent %d frames", s.State, s.Played, sent.Load())
		}
	})
}

func TestSkipWhileLoading(t *testing.T) {
	run(t, Options{}, func(p *Player, o *opener, _ *atomic.Int32) {
		_, _ = p.Enqueue(track("a"), track("b"))
		time.Sleep(500 * time.Millisecond)
		if s, err := p.Skip(); err != nil || s.URL != "a" {
			t.Errorf("skipped %q, err %v", s.URL, err)
		}
		time.Sleep(1200 * time.Millisecond)
		if s := snap(t, p); s.State != Playing || s.Current.URL != "b" {
			t.Errorf("state %v, current %q", s.State, s.Current.URL)
		}
		if !o.songs()[0].closed.Load() {
			t.Error("the skipped song is still open")
		}
	})
}

func TestPause(t *testing.T) {
	run(t, Options{}, func(p *Player, _ *opener, sent *atomic.Int32) {
		if _, err := p.TogglePause(); !errors.Is(err, ErrNothingPlaying) {
			t.Errorf("err = %v", err)
		}
		_, _ = p.Enqueue(track("a"))
		time.Sleep(1500 * time.Millisecond)
		if paused, err := p.TogglePause(); !paused || err != nil {
			t.Errorf("paused %v, err %v", paused, err)
		}
		synctest.Wait()
		before := sent.Load()
		time.Sleep(time.Minute)
		if got := sent.Load(); got != before {
			t.Errorf("sent %d frames while paused", got-before)
		}
		_, _ = p.TogglePause()
		time.Sleep(2 * time.Second)
		if s := snap(t, p); s.State != Idle || sent.Load() != 50 {
			t.Errorf("state %v, sent %d", s.State, sent.Load())
		}
	})
}

func TestFailedSongIsReportedAndSkipped(t *testing.T) {
	run(t, Options{}, func(p *Player, _ *opener, _ *atomic.Int32) {
		_, _ = p.Enqueue(track("bad"), track("b"))
		time.Sleep(2500 * time.Millisecond)
		if s := snap(t, p); s.Current.URL != "b" || s.Failure == nil || s.Failed.URL != "bad" {
			t.Errorf("unexpected %+v", s)
		}
		time.Sleep(2 * time.Second)
		if s := snap(t, p); s.Failure != nil {
			t.Errorf("failure is still shown after a good song: %v", s.Failure)
		}
	})
}

func TestVolumeIsLimited(t *testing.T) {
	run(t, Options{}, func(p *Player, _ *opener, _ *atomic.Int32) {
		if v, _ := p.SetVolume(900); v != MaxVolume {
			t.Errorf("volume = %d", v)
		}
		if v, _ := p.AddVolume(-400); v != 0 {
			t.Errorf("volume = %d", v)
		}
	})
}

func TestLeavesWhenIdleOrAlone(t *testing.T) {
	var left atomic.Int32
	opts := Options{IdleTimeout: 5 * time.Minute, OnLeave: func() { left.Add(1) }}
	check := func(t *testing.T, want int32, when string) {
		t.Helper()
		synctest.Wait()
		if got := left.Swap(0); got != want {
			t.Errorf("%s: left %d times, want %d", when, got, want)
		}
	}
	run(t, opts, func(p *Player, _ *opener, _ *atomic.Int32) {
		time.Sleep(4 * time.Minute)
		_, _ = p.Enqueue(track("a"))
		time.Sleep(4 * time.Minute)
		check(t, 0, "song played before the timeout")
		time.Sleep(2 * time.Minute)
		check(t, 1, "idle")
	})
	run(t, opts, func(p *Player, _ *opener, _ *atomic.Int32) {
		p.SetAlone(true)
		time.Sleep(40 * time.Second)
		p.SetAlone(true) // must not start the wait again
		time.Sleep(30 * time.Second)
		check(t, 1, "alone")
		p.SetAlone(false)
		p.SetAlone(true)
		time.Sleep(30 * time.Second)
		p.SetAlone(false)
		time.Sleep(time.Minute)
		check(t, 0, "someone came back")
	})
}

func TestClosed(t *testing.T) {
	run(t, Options{}, func(p *Player, _ *opener, _ *atomic.Int32) {
		_, _ = p.Enqueue(track("a"))
		p.Close() // while loading: run checks that the song gets closed
		synctest.Wait()
		if _, err := p.Enqueue(track("b")); !errors.Is(err, ErrClosed) {
			t.Errorf("err = %v", err)
		}
		if _, err := p.Skip(); !errors.Is(err, ErrClosed) {
			t.Errorf("err = %v", err)
		}
		time.Sleep(2 * time.Second)
	})
}

func TestRepeat(t *testing.T) {
	// Each song takes 1 second to open and 1 to play.
	run(t, Options{Repeat: RepeatAll}, func(p *Player, _ *opener, _ *atomic.Int32) {
		_, _ = p.Enqueue(track("a"), track("bad"), track("b"))
		time.Sleep(3500 * time.Millisecond)
		if s := snap(t, p); s.Current.URL != "b" || urls(s.Queue) != "a" {
			t.Errorf("current %q, queue %q, want b and a without the broken song", s.Current.URL, urls(s.Queue))
		}
		_, _ = p.Skip() // a skipped song must not come back
		if s := snap(t, p); s.Current.URL != "a" || len(s.Queue) != 0 {
			t.Errorf("current %q, queue %q", s.Current.URL, urls(s.Queue))
		}
	})
	run(t, Options{}, func(p *Player, o *opener, _ *atomic.Int32) {
		_, _ = p.Enqueue(track("a"), track("b"))
		_ = p.SetRepeat(RepeatOne)
		time.Sleep(5 * time.Second)
		s := snap(t, p)
		if s.Current.URL != "a" || s.Played != 1 || len(o.songs()) < 2 {
			t.Errorf("current %q, played %d, opened %d times", s.Current.URL, s.Played, len(o.songs()))
		}
		_, _ = p.Skip()
		if s := snap(t, p); s.Current.URL != "b" {
			t.Errorf("skip stayed on %q", s.Current.URL)
		}
	})
}

func TestPrevious(t *testing.T) {
	run(t, Options{}, func(p *Player, _ *opener, _ *atomic.Int32) {
		if _, _, err := p.Previous(); !errors.Is(err, ErrNoPrevious) {
			t.Errorf("err = %v", err)
		}
		_, _ = p.Enqueue(track("a"), track("b"), track("c"))
		_, _ = p.Skip()
		if got, restarted, err := p.Previous(); got.URL != "a" || restarted || err != nil {
			t.Errorf("went to %q, restarted %v, err %v", got.URL, restarted, err)
		}
		if s := snap(t, p); s.Current.URL != "a" || urls(s.Queue) != "bc" {
			t.Errorf("unexpected %+v", s)
		}
		time.Sleep(20 * time.Second) // everything has played
		if got, _, _ := p.Previous(); got.URL != "c" {
			t.Errorf("went to %q after the queue ended", got.URL)
		}
	})
}

func TestSeek(t *testing.T) {
	run(t, Options{}, func(p *Player, _ *opener, sent *atomic.Int32) {
		if _, err := p.Seek(0, false); !errors.Is(err, ErrNothingPlaying) {
			t.Errorf("err = %v", err)
		}
		_, _ = p.Enqueue(track("a"))
		time.Sleep(1200 * time.Millisecond)
		if at, err := p.Seek(600*time.Millisecond, false); at != 600*time.Millisecond || err != nil {
			t.Errorf("at %v, err %v", at, err)
		}
		if s := snap(t, p); s.State != Loading || s.Position != 600*time.Millisecond || s.Played != 1 {
			t.Errorf("unexpected %+v", s)
		}
		if at, _ := p.Seek(-time.Hour, true); at != 0 {
			t.Errorf("seeking far back went to %v", at)
		}
		if at, _ := p.Seek(200*time.Millisecond, true); at != 200*time.Millisecond {
			t.Errorf("relative seek went to %v", at)
		}
		if _, err := p.Seek(time.Second, false); !errors.Is(err, ErrPosition) {
			t.Errorf("err = %v", err)
		}
		before := sent.Load()
		time.Sleep(5 * time.Second)
		if s := snap(t, p); s.State != Idle || sent.Load()-before != 40 {
			t.Errorf("state %v, sent %d frames after seeking, want 40", s.State, sent.Load()-before)
		}
		_, _ = p.Enqueue(source.Track{URL: "bad", Live: true})
		if _, err := p.Seek(0, false); !errors.Is(err, ErrNotSeekable) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestTimeoutsCanBeOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := New(&opener{}, Options{OnLeave: func() { t.Error("left") }})
		p.SetAlone(true)
		time.Sleep(1000 * time.Hour)
		p.Close()
	})
}

func TestSeekKeepsThePause(t *testing.T) {
	run(t, Options{}, func(p *Player, _ *opener, sent *atomic.Int32) {
		_, _ = p.Enqueue(track("a"))
		time.Sleep(1200 * time.Millisecond)
		_, _ = p.TogglePause()
		_, _ = p.Seek(500*time.Millisecond, false)
		_, _ = p.Seek(600*time.Millisecond, false) // while still loading
		before := sent.Load()
		time.Sleep(5 * time.Second)
		if s := snap(t, p); s.State != Paused || s.Position != 600*time.Millisecond || sent.Load() != before {
			t.Errorf("state %v at %v, sent %d frames", s.State, s.Position, sent.Load()-before)
		}
		_, _ = p.TogglePause()
		time.Sleep(5 * time.Second)
		if n := sent.Load() - before; n != 20 {
			t.Errorf("sent %d frames after resuming, want 20", n)
		}
	})
}

func TestOnPlay(t *testing.T) {
	var mu sync.Mutex
	var played []string
	opts := Options{OnPlay: func(t source.Track) {
		mu.Lock()
		defer mu.Unlock()
		played = append(played, t.Title)
	}}
	run(t, opts, func(p *Player, _ *opener, _ *atomic.Int32) {
		_, _ = p.Enqueue(track("bad"), track("a"), track("b"))
		time.Sleep(2500 * time.Millisecond)
		_, _ = p.Seek(0, false) // the same song, so not played again
		time.Sleep(20 * time.Second)
	})
	if got := fmt.Sprint(played); got != "[opened a opened b]" {
		t.Errorf("played %s", got)
	}
}
