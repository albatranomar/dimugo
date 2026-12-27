package discord

import (
	"iter"
	"slices"
	"sync"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
	"github.com/albatranomar/dimugo/internal/store"
)

// actor is the person behind a command, button or menu.
type actor interface {
	GuildID() *snowflake.ID
	User() discord.User
	Member() *discord.ResolvedMember
}

func (b *Bot) settings(guild snowflake.ID) store.Settings { return b.store.Settings(uint64(guild)) }

func isManager(m *discord.ResolvedMember) bool {
	return m != nil && (m.Permissions.Has(discord.PermissionManageGuild) || m.Permissions.Has(discord.PermissionAdministrator))
}

// isDJ reports whether someone may control everyone's music.
func (b *Bot) isDJ(a actor) bool {
	role := snowflake.ID(b.settings(*a.GuildID()).DJRole)
	m := a.Member()
	return isManager(m) || role == *a.GuildID() || m != nil && role != 0 && slices.Contains(m.RoleIDs, role)
}

func (b *Bot) needDJ(guild snowflake.ID) error {
	if role := b.settings(guild).DJRole; role != 0 {
		return userErrorf("Only <@&%d> can do that.", role)
	}
	return userError("Only people who can manage this server can do that. They can let others do it with `/settings`.")
}

// controlled returns the server's session if someone is in its voice channel.
func (b *Bot) controlled(a actor) (*guildSession, error) {
	s := b.session(*a.GuildID())
	if s == nil {
		return nil, player.ErrNothingPlaying
	}
	here := s.conn.ChannelID()
	if at, ok := b.userVoice(s.guild, a.User().ID); here != nil && (!ok || at != *here) {
		return nil, userErrorf("Join <#%d> to control the music.", *here)
	}
	return s, nil
}

// controlledByDJ is controlled for things only a DJ may do.
func (b *Bot) controlledByDJ(a actor) (*guildSession, error) {
	if !b.isDJ(a) {
		return nil, b.needDJ(*a.GuildID())
	}
	return b.controlled(a)
}

// inTextChannel keeps commands in the channel chosen in the settings.
func (b *Bot) inTextChannel(next handler.Handler) handler.Handler {
	return func(e *handler.InteractionEvent) error {
		if e.Type() == discord.InteractionTypeApplicationCommand {
			if only := snowflake.ID(b.settings(*e.GuildID()).TextChannel); only != 0 && only != e.Channel().ID() {
				return userErrorf("Music commands only work in <#%d>.", only)
			}
		}
		return next(e)
	}
}

// playTarget returns the voice channel to play in for a user.
func (b *Bot) playTarget(a actor) (snowflake.ID, error) {
	guild := *a.GuildID()
	only := snowflake.ID(b.settings(guild).VoiceChannel)
	at, ok := b.userVoice(guild, a.User().ID)
	if only != 0 && at != only {
		return 0, userErrorf("Music only plays in <#%d>. Join it first.", only)
	}
	if !ok {
		return 0, userError("Join a voice channel first.")
	}
	if s := b.session(guild); s != nil {
		if here := s.conn.ChannelID(); here != nil && *here != at {
			return 0, userErrorf("I'm already playing in <#%d>.", *here)
		}
	}
	return at, nil
}

// votes are the people who want to skip the current song.
type votes struct {
	mu   sync.Mutex
	song int // Snapshot.Played of the song they are for
	by   map[snowflake.ID]bool
}

type skipResult struct {
	song       source.Track
	skipped    bool
	have, need int // votes, if not skipped
}

// skip skips the current song for a DJ or whoever asked for it, and counts as
// a vote for anyone else.
func (b *Bot) skip(a actor) (skipResult, error) {
	s, err := b.controlled(a)
	if err != nil {
		return skipResult{}, err
	}
	// Holding the lock keeps two last votes from skipping two songs.
	s.votes.mu.Lock()
	defer s.votes.mu.Unlock()
	snap, err := s.player.Snapshot()
	if err != nil {
		return skipResult{}, err
	}
	if snap.State == player.Idle {
		return skipResult{}, player.ErrNothingPlaying
	}
	res := skipResult{song: snap.Current}
	if user := a.User().ID; !b.isDJ(a) && snap.Current.Requester != uint64(user) {
		if s.votes.song != snap.Played || s.votes.by == nil {
			s.votes.song, s.votes.by = snap.Played, map[snowflake.ID]bool{}
		}
		s.votes.by[user] = true
		if res.have, res.need = b.tally(s); res.have < res.need {
			s.markChanged()
			return res, nil
		}
	}
	res.skipped = true
	res.song, err = s.player.Skip()
	return res, err
}

// skipVotes returns the votes to skip a song, or 0 if there are none.
func (b *Bot) skipVotes(s *guildSession, song int) (have, need int) {
	s.votes.mu.Lock()
	defer s.votes.mu.Unlock()
	if s.votes.song != song || len(s.votes.by) == 0 {
		return 0, 0
	}
	return b.tally(s)
}

func (b *Bot) tally(s *guildSession) (have, need int) {
	channel := s.conn.ChannelID()
	if channel == nil {
		return 0, 1
	}
	return tally(b.listeners(s.guild, *channel), s.votes.by, b.settings(s.guild).SkipPercent)
}

// tally counts the votes of people who are still listening. People who can't
// hear the music don't count, unless they voted.
func tally(listeners iter.Seq[discord.VoiceState], by map[snowflake.ID]bool, percent int) (have, need int) {
	people := 0
	for state := range listeners {
		if by[state.UserID] {
			have++
			people++
		} else if !state.SelfDeaf && !state.GuildDeaf {
			people++
		}
	}
	return have, max((people*percent+99)/100, 1)
}
