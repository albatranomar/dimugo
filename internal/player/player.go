// Package player plays a queue of songs in one Discord server.
//
// All state is owned by a single goroutine. Methods send it work and wait for
// the result, so there are no locks and no partially updated state to observe.
package player

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"github.com/albatranomar/dimugo/internal/audio"
	"github.com/albatranomar/dimugo/internal/source"
)

const (
	// MaxVolume is the highest volume in percent.
	MaxVolume = 150

	maxPast = 50 // songs Previous can go back
	// restartAfter is how far into a song Previous restarts it instead.
	restartAfter = 5 * time.Second
)

var (
	// ErrClosed is returned once the player has been closed.
	ErrClosed = errors.New("player: closed")
	// ErrNothingPlaying is returned when an action needs a current song.
	ErrNothingPlaying = errors.New("player: nothing is playing")
	// ErrNoPrevious is returned when there is no song to go back to.
	ErrNoPrevious = errors.New("player: no previous song")
	// ErrNotSeekable is returned for live streams.
	ErrNotSeekable = errors.New("player: song is not seekable")
	// ErrPosition is returned for a queue or song position that doesn't exist.
	ErrPosition = errors.New("player: no such position")
)

// Repeat is what happens when a song has played to its end.
type Repeat int

// The repeat modes.
const (
	RepeatOff Repeat = iota
	RepeatAll        // the song goes back to the end of the queue
	RepeatOne        // the song plays again
)

// State is what a player is doing.
type State int

// The states of a player.
const (
	Idle State = iota
	Loading
	Playing
	Paused
)

// Snapshot is a consistent copy of a player's state.
type Snapshot struct {
	State    State
	Current  source.Track // zero when Idle
	Position time.Duration
	Volume   int
	Queue    []source.Track
	Repeat   Repeat
	Played   int   // songs started so far, which identifies the current one
	Failure  error // why the previous song could not be played, if it couldn't
	Failed   source.Track
}

// Opener opens the audio of a track.
type Opener interface {
	Open(ctx context.Context, t source.Track, start time.Duration) (source.Track, audio.Source, error)
	Prefetch(context.Context, source.Track)
}

// Options configures a Player.
type Options struct {
	Volume       int
	Repeat       Repeat
	Fair         bool          // take turns between requesters
	IdleTimeout  time.Duration // how long to stay with nothing to play, 0 is forever
	AloneTimeout time.Duration // how long to stay with no listeners, 0 is forever

	// OnChange is called after every change, from the player's goroutine. It
	// must not block or call the player.
	OnChange func()
	// OnPlay is called in its own goroutine when a new song was opened.
	OnPlay func(source.Track)
	// OnLeave is called in its own goroutine when a timeout has passed.
	OnLeave func()
	Log     *slog.Logger
}

// Player plays songs one after another. It implements disgo's
// voice.OpusFrameProvider.
type Player struct {
	opener Opener
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	work   chan func()
	exited chan struct{} // closed when the loop goroutine has returned

	// Shared with the goroutine that sends audio.
	stream atomic.Pointer[audio.Stream]
	paused atomic.Bool
	volume atomic.Int32

	// Owned by the loop goroutine.
	queue      []source.Track
	past       []source.Track // most recent last
	current    source.Track
	repeat     Repeat
	fair       bool
	start      time.Duration // where the current song was started
	loads      int           // identifies the latest attempt to open a song
	stayPaused bool          // the song was paused when it was reopened
	announced  int           // the last value of played given to OnPlay
	state      State
	played     int
	playing    *audio.Stream // like stream, but kept until the song has ended
	stopSong   context.CancelFunc
	prefetched string
	failure    error
	failed     source.Track
	idle       *time.Timer
	alone      *time.Timer
	isAlone    bool
}

// New starts a player.
func New(opener Opener, opts Options) *Player {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	if opts.OnChange == nil {
		opts.OnChange = func() {}
	}
	if opts.OnPlay == nil {
		opts.OnPlay = func(source.Track) {}
	}
	if opts.OnLeave == nil {
		opts.OnLeave = func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Player{
		opener: opener, opts: opts, ctx: ctx, cancel: cancel, repeat: opts.Repeat, fair: opts.Fair,
		work: make(chan func()), exited: make(chan struct{}),
	}
	p.volume.Store(int32(clampVolume(opts.Volume)))
	p.idle, p.alone = time.NewTimer(time.Hour), time.NewTimer(time.Hour)
	p.idle.Stop()
	p.alone.Stop()
	startTimer(p.idle, opts.IdleTimeout)
	go p.loop()
	return p
}

// startTimer starts t, unless the timeout is turned off.
func startTimer(t *time.Timer, timeout time.Duration) {
	if timeout > 0 {
		t.Reset(timeout)
	}
}

func (p *Player) loop() {
	defer func() {
		defer close(p.exited)
		p.endSong()
		p.idle.Stop()
		p.alone.Stop()
	}()
	for {
		select {
		case <-p.ctx.Done():
			return
		case f := <-p.work:
			f()
		case <-p.idle.C:
			go p.opts.OnLeave()
		case <-p.alone.C:
			go p.opts.OnLeave()
		}
	}
}

// do runs f in the loop goroutine and waits for it. If it returns an error, f
// has not run and never will.
func (p *Player) do(f func()) error {
	done := make(chan struct{})
	select {
	case p.work <- func() { defer close(done); f() }:
		<-done
		return nil
	case <-p.exited:
		return ErrClosed
	}
}

// Close stops playback for good. It is safe to call more than once.
func (p *Player) Close() { p.cancel() }

// SetRepeat changes the repeat mode.
func (p *Player) SetRepeat(mode Repeat) error {
	return p.do(func() {
		p.repeat = mode
		p.opts.OnChange()
	})
}

// Skip ends the current song, starts the next one, and returns the skipped song.
func (p *Player) Skip() (skipped source.Track, err error) {
	e := p.do(func() {
		if p.state == Idle {
			err = ErrNothingPlaying
			return
		}
		skipped = p.current
		p.failure = nil
		p.advance()
		p.opts.OnChange()
	})
	return skipped, errors.Join(e, err)
}

// SkipTo drops the songs before a queue position, counted from 1, and plays
// the one there.
func (p *Player) SkipTo(position int) (t source.Track, err error) {
	e := p.do(func() {
		if position < 1 || position > len(p.queue) {
			err = ErrPosition
			return
		}
		t = p.queue[position-1]
		p.queue = slices.Delete(p.queue, 0, position-1)
		p.failure = nil
		p.advance()
		p.opts.OnChange()
	})
	return t, errors.Join(e, err)
}

// Previous restarts the current song if it has been playing for a while, and
// otherwise goes back to the song before it.
func (p *Player) Previous() (t source.Track, restarted bool, err error) {
	e := p.do(func() {
		if p.state != Idle && !p.current.Live && p.position() > restartAfter {
			t, restarted = p.current, true
			p.load(0)
		} else {
			if len(p.past) == 0 {
				err = ErrNoPrevious
				return
			}
			if p.state != Idle {
				p.queue = slices.Insert(p.queue, 0, p.current)
			}
			t = p.past[len(p.past)-1]
			p.past = p.past[:len(p.past)-1]
			p.play(t)
		}
		p.failure = nil
		p.opts.OnChange()
	})
	return t, restarted, errors.Join(e, err)
}

// Seek jumps within the current song. relative counts from the current
// position. It returns the new position.
func (p *Player) Seek(to time.Duration, relative bool) (at time.Duration, err error) {
	e := p.do(func() {
		switch {
		case p.state == Idle:
			err = ErrNothingPlaying
			return
		case p.current.Live || p.current.Duration <= 0:
			err = ErrNotSeekable
			return
		}
		if at = to; relative {
			at = max(p.position()+to, 0)
		}
		if at < 0 || at >= p.current.Duration {
			err = ErrPosition
			return
		}
		paused := p.state == Paused || p.stayPaused
		p.load(at)
		p.stayPaused = paused
		p.opts.OnChange()
	})
	return at, errors.Join(e, err)
}

func (p *Player) position() time.Duration {
	if p.playing != nil {
		return p.playing.Position()
	}
	return p.start
}

// TogglePause pauses or resumes and reports whether the player is now paused.
func (p *Player) TogglePause() (paused bool, err error) {
	e := p.do(func() {
		switch p.state {
		case Playing:
			p.state = Paused
		case Paused:
			p.state = Playing
		default:
			err = ErrNothingPlaying
			return
		}
		paused = p.state == Paused
		p.paused.Store(paused)
		p.opts.OnChange()
	})
	return paused, errors.Join(e, err)
}

// SetVolume sets the volume in percent, limited to 0 through MaxVolume, and
// returns the new value.
func (p *Player) SetVolume(volume int) (int, error) {
	volume = clampVolume(volume)
	return volume, p.do(func() {
		p.volume.Store(int32(volume))
		p.opts.OnChange()
	})
}

// AddVolume changes the volume by delta percent and returns the new value.
func (p *Player) AddVolume(delta int) (volume int, err error) {
	err = p.do(func() {
		volume = clampVolume(int(p.volume.Load()) + delta)
		p.volume.Store(int32(volume))
		p.opts.OnChange()
	})
	return volume, err
}

func clampVolume(v int) int { return min(max(v, 0), MaxVolume) }

// SetAlone tells the player whether anyone is listening.
func (p *Player) SetAlone(alone bool) {
	_ = p.do(func() {
		if alone == p.isAlone {
			return
		}
		p.isAlone = alone
		if alone {
			startTimer(p.alone, p.opts.AloneTimeout)
		} else {
			p.alone.Stop()
		}
	})
}

// Snapshot returns the current state.
func (p *Player) Snapshot() (s Snapshot, err error) {
	err = p.do(func() {
		s = Snapshot{
			State:   p.state,
			Current: p.current,
			Volume:  int(p.volume.Load()),
			Queue:   slices.Clone(p.queue),
			Repeat:  p.repeat,
			Played:  p.played,
			Failure: p.failure,
			Failed:  p.failed,
		}
		if p.state != Idle {
			s.Position = p.position()
		}
	})
	return s, err
}

// advance ends the current song and starts the next one, if any.
func (p *Player) advance() {
	if p.state != Idle {
		if len(p.past) == maxPast {
			p.past = slices.Delete(p.past, 0, 1)
		}
		p.past = append(p.past, p.current)
	}
	if len(p.queue) == 0 {
		p.endSong()
		p.current, p.state = source.Track{}, Idle
		startTimer(p.idle, p.opts.IdleTimeout)
		return
	}
	next := p.queue[0]
	p.queue = slices.Delete(p.queue, 0, 1)
	p.play(next)
}

// play makes t the current song.
func (p *Player) play(t source.Track) {
	p.idle.Stop()
	p.current = t
	p.played++
	p.load(0)
}

// load opens the current song at a position, replacing what is playing.
func (p *Player) load(start time.Duration) {
	p.endSong()
	p.state, p.start, p.stayPaused = Loading, start, false
	p.loads++

	ctx, cancel := context.WithCancel(p.ctx)
	p.stopSong = cancel
	load, track := p.loads, p.current
	go func() {
		track, src, err := p.opener.Open(ctx, track, start)
		if p.do(func() { p.opened(load, track, src, err) }) != nil && src != nil {
			src.Close()
		}
	}()
}

func (p *Player) opened(load int, track source.Track, src audio.Source, err error) {
	if load != p.loads || p.state != Loading {
		if src != nil {
			src.Close() // skipped while loading
		}
		return
	}
	if err != nil {
		p.ended(err)
		return
	}
	p.current = track
	p.state = Playing
	if p.stayPaused {
		p.state, p.stayPaused = Paused, false
		p.paused.Store(true)
	}
	if p.announced != p.played {
		p.announced = p.played
		go p.opts.OnPlay(track)
	}
	p.playing = audio.NewStream(src, p.start)
	p.stream.Store(p.playing)
	p.prefetch()
	p.opts.OnChange()
}

// ended is called when the current song is over. err is nil if it played to
// the end.
func (p *Player) ended(err error) {
	// A song without any sound must not be repeated, or it would loop at once.
	finished := err == nil && p.position() > p.start
	p.failure, p.failed = err, source.Track{}
	if err != nil {
		p.failed = p.current
		p.opts.Log.Warn("song failed", "url", p.current.URL, "err", err)
	}
	switch {
	case finished && p.repeat == RepeatOne:
		p.load(0)
		p.opts.OnChange()
		return
	case finished && p.repeat == RepeatAll:
		p.add([]source.Track{p.current})
	}
	p.advance()
	p.opts.OnChange()
}

func (p *Player) endSong() {
	if p.stopSong != nil {
		p.stopSong()
		p.stopSong = nil
	}
	p.stream.Store(nil)
	p.paused.Store(false)
	if p.playing != nil {
		p.playing.Close()
		p.playing = nil
	}
}

// prefetch resolves the next song in the background, once.
func (p *Player) prefetch() {
	if len(p.queue) == 0 || p.queue[0].URL == p.prefetched {
		return
	}
	next := p.queue[0]
	p.prefetched = next.URL
	go p.opener.Prefetch(p.ctx, next)
}

// ProvideOpusFrame returns the next 20 ms of audio, or nothing if there is
// none to send right now. It is called by one goroutine, every 20 ms.
func (p *Player) ProvideOpusFrame() ([]byte, error) {
	s := p.stream.Load()
	if s == nil || p.paused.Load() {
		return nil, nil
	}
	frame, err := s.NextFrame(int(p.volume.Load()))
	if err == nil {
		return frame, nil
	}
	if errors.Is(err, audio.ErrBuffering) {
		return nil, nil
	}
	// Report the end only once, and only if the song wasn't replaced meanwhile.
	if p.stream.CompareAndSwap(s, nil) {
		if errors.Is(err, io.EOF) {
			err = nil
		}
		go func() {
			_ = p.do(func() {
				if p.playing == s {
					p.ended(err)
				}
			})
		}()
	}
	return nil, nil
}
