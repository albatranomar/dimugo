package discord

import (
	"context"
	"fmt"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/artwork"
	"github.com/albatranomar/dimugo/internal/player"
)

const (
	cardRefresh = 15 * time.Second // how often the progress bar moves
	cardSpacing = time.Second      // between edits, to stay under Discord's limits
)

// runCard keeps the now-playing card current until the session ends. A new
// song gets a new message, so the card stays near the bottom of the channel.
func (b *Bot) runCard(s *guildSession) {
	var (
		card snowflake.ID // 0 if there is none
		song int
		last player.State

		thumbnail string // the artwork is for this one
		found     = make(chan foundArt)
		statuses  = make(chan voiceStatus, 1)
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.running.Go(func() { b.runVoiceStatus(statuses) })
	defer close(statuses)
	tick := time.NewTicker(cardRefresh)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			replace(statuses, voiceStatus{})
			if card != 0 {
				b.remove(s, card)
			}
			return
		case <-tick.C:
			if last != player.Playing {
				continue
			}
		case f := <-found:
			if f.thumbnail != thumbnail {
				continue // for an earlier song
			}
			s.art.Store(&f.art)
		case <-s.changed:
		}

		snap, err := s.player.Snapshot()
		if err != nil {
			continue // closing, so done is next
		}
		last = snap.State
		settings := b.settings(s.guild)
		replace(statuses, s.statusOf(snap, settings.VoiceStatus))
		if snap.Played != song {
			s.art.Store(nil)
		}
		if t := snap.Current.Thumbnail; t != thumbnail || snap.Played != song && t != "" {
			thumbnail = t
			go b.findArt(ctx, t, found)
		}
		options := cardOptions{Buttons: !settings.HideButtons, Compact: settings.CompactCard, Art: s.artwork()}
		options.Votes, options.Needed = b.skipVotes(s, snap.Played)
		msg := b.theme().playerCard(snap, options)
		if card != 0 && snap.Played != song && snap.State != player.Idle {
			b.remove(s, card)
			card = 0
		}
		song = snap.Played
		if card != 0 {
			_, err = b.client.Rest.UpdateMessage(s.text, card, edit(msg))
			if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownMessage) {
				card = 0 // someone deleted it
			}
		}
		if card == 0 {
			var sent *discord.Message
			if sent, err = b.client.Rest.CreateMessage(s.text, msg); err == nil {
				card = sent.ID
			}
		}
		if err != nil {
			b.log.Warn("could not show the now-playing card; I need View Channel and Send Messages",
				"channel", s.text, "err", err)
		}

		select {
		case <-time.After(cardSpacing):
		case <-s.done:
		}
	}
}

type foundArt struct {
	thumbnail string
	art       artwork.Art
}

func (b *Bot) findArt(ctx context.Context, thumbnail string, found chan<- foundArt) {
	art, err := artwork.Find(ctx, thumbnail)
	if err != nil {
		b.log.Debug("no artwork", "thumbnail", thumbnail, "err", err)
	}
	select {
	case found <- foundArt{thumbnail, art}:
	case <-ctx.Done():
	}
}

// artwork returns the picture of the current song, or none if it isn't known.
func (s *guildSession) artwork() artwork.Art {
	if art := s.art.Load(); art != nil {
		return *art
	}
	return artwork.Art{}
}

func (b *Bot) remove(s *guildSession, card snowflake.ID) {
	if err := b.client.Rest.DeleteMessage(s.text, card); err != nil &&
		!rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownMessage) {
		b.log.Warn("could not delete the old now-playing card", "err", err)
	}
}

type cardOptions struct {
	Buttons       bool
	Compact       bool
	Art           artwork.Art
	Votes, Needed int // to skip the song
}

// playerCard shows the current song.
func (th theme) playerCard(s player.Snapshot, o cardOptions) discord.MessageCreate {
	c := discord.NewContainer().WithAccentColor(th.accent)
	if o.Art.Color != 0 && s.State != player.Idle {
		c = c.WithAccentColor(o.Art.Color)
	}
	var skipped string
	if s.Failure != nil {
		why, _ := explain(s.Failure)
		skipped = fmt.Sprintf("Skipped %s. %s", link(s.Failed), escape(why))
		c = c.WithAccentColor(th.failed)
	}
	if s.State == player.Idle {
		text, mood := "### Nothing is playing\nAdd a song with `/play`.", moodAsleep
		if skipped != "" {
			text, mood = skipped+"\n-# Nothing else is in the queue. Add a song with `/play`.", moodFailed
		}
		return message(c.AddComponents(th.withFace(text, mood)))
	}
	if skipped != "" {
		c = c.AddComponents(discord.NewTextDisplay(th.inline(moodFailed, "⚠️ ")+skipped), discord.NewSmallSeparator())
	}

	heading := map[player.State]string{
		player.Loading: "Loading", player.Playing: "Now playing", player.Paused: "Paused",
	}[s.State]
	title, artist := displayName(s.Current)
	name := linkTo(title, s.Current.URL)
	if o.Compact {
		c = c.AddComponents(discord.NewTextDisplayf("-# %s\n**%s**\n%s", heading, name, progress(s, th.icons)+voteLine(o)))
	} else {
		song := fmt.Sprintf("-# %s\n### %s", heading, name)
		if artist != "" {
			song += "\n" + escape(clip(artist, 100))
		}
		if o.Art.URL != "" {
			// Thumbnails are square, which cuts black bars off album covers.
			cover := discord.NewThumbnail(o.Art.URL).WithDescription("Artwork of " + clip(title, 200))
			c = c.AddComponents(discord.NewSection(discord.NewTextDisplay(song)).WithAccessory(cover))
		} else {
			c = c.AddComponents(discord.NewTextDisplay(song))
		}
		status := fmt.Sprintf("-# Volume %d%% · Requested by <@%d>", s.Volume, s.Current.Requester)
		if len(s.Queue) > 0 {
			next, _ := displayName(s.Queue[0])
			status += "\n-# Next: " + escape(clip(next, 80))
			if more := len(s.Queue) - 1; more > 0 {
				status += fmt.Sprintf(" · %d more in the queue", more)
			}
		}
		c = c.AddComponents(discord.NewTextDisplay(progress(s, th.icons) + "\n" + status + voteLine(o)))
	}
	if o.Buttons {
		c = c.AddComponents(playerButtons(s, th.icons)...)
	}
	return message(c)
}

func voteLine(o cardOptions) string {
	if o.Votes == 0 {
		return ""
	}
	return fmt.Sprintf("\n-# %d of %s to skip", o.Votes, plural(o.Needed, "vote"))
}

func playerButtons(s player.Snapshot, i icons) []discord.ContainerSubComponent {
	button := func(icon, id string) discord.ButtonComponent {
		return discord.NewSecondaryButton("", id).WithEmoji(i.button(icon))
	}
	pause := button("pause", idPause)
	if s.State == player.Paused {
		pause = button("play", idPause).WithStyle(discord.ButtonStylePrimary)
	}
	repeat := button("repeat", idRepeat)
	switch s.Repeat {
	case player.RepeatAll:
		repeat = repeat.WithStyle(discord.ButtonStylePrimary)
	case player.RepeatOne:
		repeat = button("repeat_one", idRepeat).WithStyle(discord.ButtonStylePrimary)
	}
	return []discord.ContainerSubComponent{
		discord.NewActionRow(
			button("shuffle", idShuffle).WithDisabled(len(s.Queue) < 2),
			button("previous", idPrevious),
			pause.WithDisabled(s.State == player.Loading),
			button("next", idSkip),
			repeat,
		),
		discord.NewActionRow(
			button("quieter", idVolumeDown).WithDisabled(s.Volume == 0),
			button("louder", idVolumeUp).WithDisabled(s.Volume == player.MaxVolume),
			button("queue", idShowQueue),
			button("favorite", idFavorite),
			button("stop", idStop),
		),
	}
}

func progress(s player.Snapshot, i icons) string {
	if s.Current.Live {
		return "🔴 Live · " + clock(s.Position)
	}
	if s.Current.Duration <= 0 {
		return clock(s.Position)
	}
	bar := i.bar(float64(s.Position) / float64(s.Current.Duration))
	return fmt.Sprintf("%s %s %s", clock(s.Position), bar, clock(s.Current.Duration))
}
