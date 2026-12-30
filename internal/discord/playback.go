package discord

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/store"
)

const volumeStep = 10

// Paths of buttons and menus, used as their custom IDs.
const (
	idPrevious   = "/player/previous"
	idPause      = "/player/pause"
	idSkip       = "/player/skip"
	idStop       = "/player/stop"
	idVolumeDown = "/player/volume/down"
	idVolumeUp   = "/player/volume/up"
	idRepeat     = "/player/repeat"
	idRewind     = "/player/rewind"
	idForward    = "/player/forward"
	idSeek       = "/player/seek"
	idSeekTo     = "/player/seek/" // followed by Snapshot.Played of the song it is for
	idSeekTime   = "time"          // the text field in that window
)

var playbackCommands = []discord.ApplicationCommandCreate{
	command("nowplaying", "Show the current song"),
	command("pause", "Pause or resume"),
	command("skip", "Skip the current song, or vote to skip it"),
	command("previous", "Restart the song, or go back to the one before"),
	command("seek", "Jump to another part of the song", discord.ApplicationCommandOptionString{
		Name: "time", Description: "For example 1:30, or +30 and -10 to jump by seconds", Required: true,
	}),
	command("repeat", "Repeat the queue or the song", discord.ApplicationCommandOptionString{
		Name: "mode", Description: "What to repeat", Required: true,
		Choices: []discord.ApplicationCommandOptionChoiceString{
			{Name: "Off", Value: "off"}, {Name: "Whole queue", Value: "all"}, {Name: "This song", Value: "one"},
		},
	}),
	command("volume", "Show or change the volume", discord.ApplicationCommandOptionInt{
		Name: "level", Description: "Percent, 100 is normal", MinValue: new(0), MaxValue: new(player.MaxVolume),
	}),
	command("stop", "Clear the queue and leave the voice channel"),
}

func (b *Bot) playbackRoutes(r handler.Router) {
	r.SlashCommand("/nowplaying", b.onNowPlaying)
	r.SlashCommand("/pause", b.onPause)
	r.SlashCommand("/skip", b.onSkip)
	r.SlashCommand("/previous", b.onPrevious)
	r.SlashCommand("/seek", b.onSeek)
	r.SlashCommand("/repeat", b.onRepeat)
	r.SlashCommand("/volume", b.onVolume)
	r.SlashCommand("/stop", b.onStop)

	r.ButtonComponent(idPrevious, b.djButton(func(s *guildSession) error { _, _, err := s.player.Previous(); return err }))
	r.ButtonComponent(idPause, b.djButton(func(s *guildSession) error { _, err := s.player.TogglePause(); return err }))
	r.ButtonComponent(idSkip, b.onSkipButton)
	r.ButtonComponent(idStop, b.djButton(func(s *guildSession) error { go b.leave(s); return nil }))
	r.ButtonComponent(idVolumeDown, b.djButton(func(s *guildSession) error { return b.addVolume(s, -volumeStep) }))
	r.ButtonComponent(idVolumeUp, b.djButton(func(s *guildSession) error { return b.addVolume(s, volumeStep) }))
	r.ButtonComponent(idRepeat, b.djButton(b.cycleRepeat))
	r.ButtonComponent(idRewind, b.seekButton(-1))
	r.ButtonComponent(idForward, b.seekButton(1))
	r.ButtonComponent(idSeek, b.onSeekButton)
	r.Modal(idSeekTo+"{song}", b.onSeekTo)
}

// djButton makes a button for DJs. The card shows what it did.
func (b *Bot) djButton(act func(*guildSession) error) handler.ButtonComponentHandler {
	return func(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
		s, err := b.controlledByDJ(e)
		if err != nil {
			return err
		}
		if err := act(s); err != nil {
			return err
		}
		return e.DeferUpdateMessage()
	}
}

func (b *Bot) onNowPlaying(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	snap, err := b.snapshot(*e.GuildID())
	if err != nil {
		return err
	}
	if snap.State == player.Idle {
		return player.ErrNothingPlaying
	}
	o := cardOptions{}
	if s := b.session(*e.GuildID()); s != nil {
		o.Art = s.artwork()
	}
	return e.CreateMessage(b.theme().playerCard(snap, o).AddFlags(discord.MessageFlagEphemeral))
}

func (b *Bot) onPause(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	s, err := b.controlledByDJ(e)
	if err != nil {
		return err
	}
	paused, err := s.player.TogglePause()
	if err != nil {
		return err
	}
	if paused {
		return e.CreateMessage(b.theme().notice("Paused. Use `/pause` again to resume."))
	}
	return e.CreateMessage(b.theme().notice("Resumed."))
}

func (b *Bot) onStop(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	s, err := b.controlledByDJ(e)
	if err != nil {
		return err
	}
	go b.leave(s)
	return e.CreateMessage(b.theme().notice("Stopped and cleared the queue."))
}

func (b *Bot) onSkip(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	res, err := b.skip(e)
	if err != nil {
		return err
	}
	if res.skipped {
		return e.CreateMessage(b.theme().notice("Skipped " + link(res.song) + "."))
	}
	return e.CreateMessage(b.theme().voteNotice(res))
}

func (b *Bot) onSkipButton(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	res, err := b.skip(e)
	if err != nil {
		return err
	}
	if res.skipped {
		return e.DeferUpdateMessage()
	}
	return e.CreateMessage(b.theme().voteNotice(res).AddFlags(discord.MessageFlagEphemeral))
}

func (th theme) voteNotice(res skipResult) discord.MessageCreate {
	return th.notice(fmt.Sprintf("Voted to skip %s: %d of %s.", link(res.song), res.have, plural(res.need, "vote")))
}

func (b *Bot) onPrevious(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	s, err := b.controlledByDJ(e)
	if err != nil {
		return err
	}
	t, restarted, err := s.player.Previous()
	if err != nil {
		return err
	}
	if restarted {
		return e.CreateMessage(b.theme().notice("Restarted " + link(t) + "."))
	}
	return e.CreateMessage(b.theme().notice("Went back to " + link(t) + "."))
}

func (b *Bot) onSeek(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	to, relative, err := parseSeek(data.String("time"))
	if err != nil {
		return err
	}
	s, snap, err := b.seekable(e)
	if err != nil {
		return err
	}
	at, err := seek(s, snap, to, relative)
	if err != nil {
		return err
	}
	return e.CreateMessage(b.theme().notice("Jumped to " + clock(at) + "."))
}

// seekable returns the session and song that someone may jump around in.
func (b *Bot) seekable(a actor) (*guildSession, player.Snapshot, error) {
	s, err := b.controlled(a)
	if err != nil {
		return nil, player.Snapshot{}, err
	}
	snap, err := s.player.Snapshot()
	switch {
	case err != nil:
		return nil, snap, err
	case snap.State == player.Idle:
		return nil, snap, player.ErrNothingPlaying
	case snap.Current.Requester != uint64(a.User().ID) && !b.isDJ(a):
		return nil, snap, userError("Only a DJ or the person who asked for this song can do that.")
	case snap.Current.Live || snap.Current.Duration <= 0:
		return nil, snap, player.ErrNotSeekable
	}
	return s, snap, nil
}

func seek(s *guildSession, snap player.Snapshot, to time.Duration, relative bool) (at time.Duration, err error) {
	at, err = s.player.Seek(to, relative)
	if errors.Is(err, player.ErrPosition) {
		return 0, userErrorf("That is past the end of the song, which is %s long.", length(snap.Current))
	}
	return at, err
}

// seekButton makes a button that jumps ahead, or back if direction is -1.
func (b *Bot) seekButton(direction time.Duration) handler.ButtonComponentHandler {
	return func(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
		s, snap, err := b.seekable(e)
		if err != nil {
			return err
		}
		by := time.Duration(seekSeconds(b.settings(s.guild))) * time.Second
		if _, err := seek(s, snap, direction*by, true); err != nil {
			return err
		}
		return e.DeferUpdateMessage()
	}
}

// onSeekButton opens a window that asks for a time.
func (b *Bot) onSeekButton(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	_, snap, err := b.seekable(e)
	if err != nil {
		return err
	}
	return e.Modal(discord.ModalCreate{
		CustomID: idSeekTo + strconv.Itoa(snap.Played),
		Title:    "Jump to a time",
		Components: []discord.LayoutComponent{
			discord.NewLabel("Time", discord.NewShortTextInput(idSeekTime).WithPlaceholder(clock(snap.Position)).WithRequired(true).WithMaxLength(20)).
				WithDescription(fmt.Sprintf("Up to %s. Use +30 or -10 to jump by seconds.", length(snap.Current))),
		},
	})
}

// onSeekTo jumps to the time given in that window.
func (b *Bot) onSeekTo(e *handler.ModalEvent) error {
	to, relative, err := parseSeek(e.Data.Text(idSeekTime))
	if err != nil {
		return err
	}
	s, snap, err := b.seekable(e)
	if err != nil {
		return err
	}
	if e.Vars["song"] != strconv.Itoa(snap.Played) {
		return userError("That song is already over.")
	}
	if _, err := seek(s, snap, to, relative); err != nil {
		return err
	}
	return e.DeferUpdateMessage()
}

// parseSeek reads times such as 1:30, 90 and 1m30s. A sign makes them relative.
func parseSeek(s string) (d time.Duration, relative bool, err error) {
	bad := userErrorf("I don't understand that time. Use something like `1:30`, `+30` or `-10`.")
	s = strings.ReplaceAll(s, " ", "")
	sign := time.Duration(1)
	if s != "" && (s[0] == '+' || s[0] == '-') {
		relative = true
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	const limit = 100 * time.Hour
	if d, err := time.ParseDuration(s); err == nil && d >= 0 && d < limit && s[0] != '+' {
		return sign * d, relative, nil
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0, false, bad
	}
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 20)
		if err != nil || i > 0 && n > 59 {
			return 0, false, bad
		}
		d = d*60 + time.Duration(n)*time.Second
	}
	if d >= limit {
		return 0, false, bad
	}
	return sign * d, relative, nil
}

func (b *Bot) onRepeat(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	mode, ok := map[string]player.Repeat{
		"off": player.RepeatOff, "all": player.RepeatAll, "one": player.RepeatOne,
	}[data.String("mode")]
	if !ok {
		return errors.New("unknown repeat mode")
	}
	s, err := b.controlledByDJ(e)
	if err == nil {
		err = b.setRepeat(s, mode)
	} else if errors.Is(err, player.ErrNothingPlaying) {
		_, err = b.store.Update(uint64(*e.GuildID()), func(v *store.Settings) { v.Repeat = mode })
	}
	if err != nil {
		return err
	}
	return e.CreateMessage(b.theme().notice(map[player.Repeat]string{
		player.RepeatOff: "Repeat is off.",
		player.RepeatAll: "Repeating the whole queue.",
		player.RepeatOne: "Repeating one song.",
	}[mode]))
}

func (b *Bot) cycleRepeat(s *guildSession) error {
	snap, err := s.player.Snapshot()
	if err != nil {
		return err
	}
	return b.setRepeat(s, (snap.Repeat+1)%3)
}

func (b *Bot) setRepeat(s *guildSession, mode player.Repeat) error {
	if err := s.player.SetRepeat(mode); err != nil {
		return err
	}
	b.remember(s.guild, func(v *store.Settings) { v.Repeat = mode })
	return nil
}

func (b *Bot) onVolume(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	guild := *e.GuildID()
	level, ok := data.OptInt("level")
	if !ok {
		return e.CreateMessage(b.theme().notice(fmt.Sprintf("The volume is %d%%.", b.volume(guild))).AddFlags(discord.MessageFlagEphemeral))
	}
	s, err := b.controlledByDJ(e)
	if err == nil {
		level, err = s.player.SetVolume(level)
	} else if errors.Is(err, player.ErrNothingPlaying) {
		err = nil // for next time
	}
	if err != nil {
		return err
	}
	if _, err := b.store.Update(uint64(guild), func(v *store.Settings) { v.Volume = &level }); err != nil {
		return err
	}
	return e.CreateMessage(b.theme().notice(fmt.Sprintf("Volume set to %d%%.", level)))
}

func (b *Bot) addVolume(s *guildSession, delta int) error {
	level, err := s.player.AddVolume(delta)
	if err != nil {
		return err
	}
	b.remember(s.guild, func(v *store.Settings) { v.Volume = &level })
	return nil
}

// volume returns the volume a server starts with.
func (b *Bot) volume(guild snowflake.ID) int {
	if v := b.settings(guild).Volume; v != nil {
		return *v
	}
	return b.cfg.DefaultVolume
}
