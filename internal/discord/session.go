package discord

import (
	"context"
	"errors"
	"iter"
	"sync"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/artwork"
	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
)

const (
	joinTimeout  = 15 * time.Second
	leaveTimeout = 5 * time.Second
)

// guildSession is one server's player and voice connection. It lasts from
// joining a voice channel until leaving it.
type guildSession struct {
	guild  snowflake.ID
	text   snowflake.ID // channel for the now-playing card
	player *player.Player
	conn   voice.Conn
	votes  votes
	art    atomic.Pointer[artwork.Art] // of the current song, nil until found

	changed chan struct{} // the card is out of date
	done    chan struct{}
	end     sync.Once
	running sync.WaitGroup // what must finish before disconnecting
}

func (b *Bot) session(guild snowflake.ID) *guildSession {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sessions[guild]
}

func (b *Bot) snapshot(guild snowflake.ID) (player.Snapshot, error) {
	s := b.session(guild)
	if s == nil {
		return player.Snapshot{}, player.ErrNothingPlaying
	}
	return s.player.Snapshot()
}

// join returns the server's session, connecting to the voice channel if there
// is none yet.
func (b *Bot) join(ctx context.Context, guild, voiceChannel, textChannel snowflake.ID) (s *guildSession, created bool, err error) {
	defer b.joining.lock(guild)()
	if s := b.session(guild); s != nil {
		return s, false, nil
	}

	settings := b.settings(guild)
	if settings.TextChannel != 0 {
		textChannel = snowflake.ID(settings.TextChannel)
	}
	s = &guildSession{
		guild:   guild,
		text:    textChannel,
		conn:    b.client.VoiceManager.CreateConn(guild),
		changed: make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	ctx, cancel := context.WithTimeout(ctx, joinTimeout)
	defer cancel()
	if err := s.conn.Open(ctx, voiceChannel, false, true); err != nil {
		closing, cancel := context.WithTimeout(context.Background(), leaveTimeout)
		defer cancel()
		s.conn.Close(closing)
		b.log.Warn("could not join voice channel", "guild", guild, "channel", voiceChannel, "err", err)
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, false, userErrorf("I couldn't join <#%d>. Check that I have the Connect and Speak permissions there.", voiceChannel)
		}
		return nil, false, err
	}

	s.player = player.New(b.src, player.Options{
		Volume:       b.volume(guild),
		Repeat:       settings.Repeat,
		Fair:         settings.FairQueue,
		IdleTimeout:  b.cfg.IdleTimeout,
		AloneTimeout: b.cfg.AloneTimeout,
		OnChange:     s.markChanged,
		OnPlay: func(t source.Track) {
			if err := b.store.AddHistory(uint64(guild), t); err != nil {
				b.log.Error("could not save the history", "guild", guild, "err", err)
			}
		},
		OnLeave: func() { b.leave(s) },
		Log:     b.log.With("guild", guild),
	})
	b.mu.Lock()
	b.sessions[guild] = s
	b.mu.Unlock()
	s.conn.SetOpusFrameProvider(frames{s.player, func() { b.leave(s) }})
	s.running.Go(func() { b.runCard(s) })
	b.checkListeners(s) // someone may have left while we were joining
	return s, true, nil
}

// leave ends a session and disconnects. It is safe to call more than once.
func (b *Bot) leave(s *guildSession) {
	s.end.Do(func() {
		// A join must not start until this connection is gone, or closing it
		// would disconnect the new one.
		defer b.joining.lock(s.guild)()
		b.mu.Lock()
		if b.sessions[s.guild] == s {
			delete(b.sessions, s.guild)
		}
		b.mu.Unlock()
		s.player.Close()
		close(s.done)
		// The voice status can only be cleared while still connected.
		finished := make(chan struct{})
		go func() { s.running.Wait(); close(finished) }()
		select {
		case <-finished:
		case <-time.After(leaveTimeout):
		}
		ctx, cancel := context.WithTimeout(context.Background(), leaveTimeout)
		defer cancel()
		s.conn.Close(ctx)
	})
}

func (s *guildSession) markChanged() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// frames feeds a player's audio to a voice connection and notices when the
// connection is closed, for example because someone disconnected the bot.
type frames struct {
	*player.Player
	onClose func()
}

// Close is called with the connection's lock held, so it must not wait.
func (f frames) Close() { go f.onClose() }

func (b *Bot) onVoiceState(e *events.GuildVoiceStateUpdate) {
	if s := b.session(e.VoiceState.GuildID); s != nil {
		b.checkListeners(s)
	}
}

func (b *Bot) checkListeners(s *guildSession) {
	if channel := s.conn.ChannelID(); channel != nil {
		alone := true
		for range b.listeners(s.guild, *channel) {
			alone = false
			break
		}
		s.player.SetAlone(alone)
	}
}

// listeners returns the people in a voice channel, without bots.
func (b *Bot) listeners(guild, channel snowflake.ID) iter.Seq[discord.VoiceState] {
	return func(yield func(discord.VoiceState) bool) {
		for state := range b.client.Caches.VoiceStates(guild) {
			if state.ChannelID == nil || *state.ChannelID != channel || state.UserID == b.client.ID() {
				continue
			}
			if m, ok := b.client.Caches.Member(guild, state.UserID); ok && m.User.Bot {
				continue
			}
			if !yield(state) {
				return
			}
		}
	}
}

// userVoice returns the voice channel a user is in.
func (b *Bot) userVoice(guild, user snowflake.ID) (snowflake.ID, bool) {
	state, ok := b.client.Caches.VoiceState(guild, user)
	if !ok || state.ChannelID == nil {
		return 0, false
	}
	return *state.ChannelID, true
}

// keyedMutex is a set of mutexes, one per server.
type keyedMutex struct{ m sync.Map }

func (k *keyedMutex) lock(id snowflake.ID) (unlock func()) {
	v, _ := k.m.LoadOrStore(id, new(sync.Mutex))
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
