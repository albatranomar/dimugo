package discord

import (
	"fmt"
	"strings"

	"github.com/disgoorg/disgo/discord"
)

// Dimugo's faces, uploaded together with the other icons.
const (
	moodPrefix    = "mood_"
	moodAsleep    = moodPrefix + "asleep"
	moodSearching = moodPrefix + "searching"
	moodFailed    = moodPrefix + "failed"
	moodAdded     = moodPrefix + "added"
)

// theme is how messages look.
type theme struct {
	accent, failed int   // colors
	icons          icons // without faces, if the bot shows no branding
}

// theme returns Dimugo's look, or a neutral one if branding is turned off.
func (b *Bot) theme() theme {
	if b.cfg.Branding {
		return theme{accent: 0x009C98, failed: 0xFF6A45, icons: b.currentIcons()} // see assets/brand
	}
	return theme{accent: 0x5865F2, failed: 0xED4245, icons: b.currentIcons()}
}

// inline returns a small face to put before text, or other if there are no
// faces.
func (th theme) inline(mood, other string) string {
	if e, ok := th.icons[mood]; ok {
		return e.Mention() + " "
	}
	return other
}

// withFace shows text with a large face next to it, or only the text if there
// are no faces.
func (th theme) withFace(text, mood string) discord.ContainerSubComponent {
	e, ok := th.icons[mood]
	if !ok {
		return discord.NewTextDisplay(text)
	}
	face := discord.NewThumbnail(e.URL()).WithDescription("Dimugo, " + strings.TrimPrefix(mood, moodPrefix))
	return discord.NewSection(discord.NewTextDisplay(text)).WithAccessory(face)
}

func (th theme) notice(text string) discord.MessageCreate {
	return message(discord.NewContainer(discord.NewTextDisplay(text)).WithAccentColor(th.accent))
}

func (th theme) searchingCard(text string) discord.MessageCreate {
	return message(discord.NewContainer(th.withFace(text, moodSearching)).WithAccentColor(th.accent))
}

func (th theme) failedCard(text string) discord.MessageCreate {
	return message(discord.NewContainer(th.withFace(text, moodFailed)).WithAccentColor(th.failed))
}

// lookingFor is the text of a searchingCard. Links are left out, as they are
// long and say little.
func lookingFor(input string) string {
	if strings.Contains(input, "://") {
		return "### Looking for your song"
	}
	return fmt.Sprintf("### Looking for your song\n-# %s", escape(clip(input, 100)))
}
