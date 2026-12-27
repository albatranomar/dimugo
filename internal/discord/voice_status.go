package discord

import (
	"context"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/player"
)

// voiceStatus is the text shown under a voice channel's name.
type voiceStatus struct {
	channel snowflake.ID
	text    string // "" for none
}

// statusOf returns the status for what is playing.
func (s *guildSession) statusOf(snap player.Snapshot, enabled bool) voiceStatus {
	channel := s.conn.ChannelID()
	if channel == nil || !enabled || snap.State == player.Idle {
		return voiceStatus{}
	}
	title, artist := displayName(snap.Current)
	text := "🎶 " + clip(title, 200)
	if artist != "" {
		text += " · " + clip(artist, 100)
	}
	return voiceStatus{*channel, text}
}

// runVoiceStatus shows each status it receives, and only touches channels
// where it has shown one.
func (b *Bot) runVoiceStatus(wanted <-chan voiceStatus) {
	var shown voiceStatus
	for want := range wanted {
		if want == shown {
			continue
		}
		if shown.text != "" && (want.text == "" || want.channel != shown.channel) {
			b.setVoiceStatus(shown.channel, "")
		}
		if want.text != "" {
			b.setVoiceStatus(want.channel, want.text)
		}
		shown = want
	}
}

func (b *Bot) setVoiceStatus(channel snowflake.ID, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), leaveTimeout)
	defer cancel()
	err := b.client.Rest.SetVoiceChannelStatus(channel, discord.VoiceChannelStatusUpdate{Status: text}, rest.WithCtx(ctx))
	if err != nil {
		b.log.Warn("could not change the voice channel status; I need the Set Voice Channel Status permission",
			"channel", channel, "err", err)
	}
}

// replace puts v in a channel with room for one, dropping an older value. It
// must have a single sender.
func replace[T any](c chan T, v T) {
	select {
	case <-c:
	default:
	}
	c <- v
}
