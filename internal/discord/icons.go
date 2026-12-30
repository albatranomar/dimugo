package discord

import (
	"embed"
	"fmt"
	"path"
	"strings"

	"github.com/disgoorg/disgo/discord"
)

// The icons are Google's Material Icons (Apache 2.0) in white, pieces of a
// progress bar, and Dimugo's faces from assets/brand. Discord wants 128x128
// pixels.
//
//go:embed icons/*.png
var iconFiles embed.FS

// iconPrefix marks our emojis in the Discord app. Change the number after
// changing a picture, so that it is uploaded again.
const iconPrefix = "dimugo1_"

// icons are the emojis uploaded to the bot's Discord app, by name. Until they
// are, a nil icons falls back to normal emojis.
type icons map[string]discord.Emoji

var plainIcons = map[string]string{
	"previous": "⏮️", "pause": "⏸️", "play": "▶️", "next": "⏭️", "stop": "⏹️",
	"rewind_5": "⏪", "rewind_10": "⏪", "rewind_15": "⏪", "rewind_30": "⏪", "rewind_60": "⏪",
	"forward_5": "⏩", "forward_10": "⏩", "forward_15": "⏩", "forward_30": "⏩", "forward_60": "⏩",
	"seek": "🕒", "shuffle": "🔀", "repeat": "🔁", "repeat_one": "🔂",
	"quieter": "🔉", "louder": "🔊", "queue": "📜", "favorite": "🤍",
}

func (i icons) button(name string) discord.ComponentEmoji {
	if e, ok := i[name]; ok {
		return discord.ComponentEmoji{ID: e.ID, Name: e.Name}
	}
	return discord.NewComponentEmoji(plainIcons[name])
}

const barPieces = 10

// bar draws a progress bar for a fraction from 0 to 1.
func (i icons) bar(fraction float64) string {
	if i == nil {
		at := min(max(int(fraction*barPieces), 0), barPieces-1)
		return strings.Repeat("▬", at) + "🔘" + strings.Repeat("▬", barPieces-1-at)
	}
	halves := min(max(int(fraction*barPieces*2), 0), barPieces*2)
	var b strings.Builder
	for n := range barPieces {
		piece := "empty"
		if halves >= 2*n+2 {
			piece = "full"
		} else if halves == 2*n+1 {
			piece = "half"
		}
		// The rounded ends have no half.
		if n == 0 {
			piece = "start_" + strings.Replace(piece, "half", "full", 1)
		} else if n == barPieces-1 {
			piece = "end_" + strings.Replace(piece, "half", "empty", 1)
		}
		e := i["bar_"+piece]
		fmt.Fprintf(&b, "<:%s:%d>", e.Name, e.ID)
	}
	return b.String()
}

// uploadIcons adds missing icons to the bot's Discord app, once, and starts
// using them.
func (b *Bot) uploadIcons() error {
	existing, err := b.client.Rest.GetApplicationEmojis(b.client.ApplicationID)
	if err != nil {
		return err
	}
	uploaded := icons{}
	for _, e := range existing {
		if name, ours := strings.CutPrefix(e.Name, iconPrefix); ours {
			uploaded[name] = e
		}
	}
	files, err := iconFiles.ReadDir("icons")
	if err != nil {
		return err
	}
	found := icons{}
	for _, f := range files {
		name := strings.TrimSuffix(f.Name(), ".png")
		if !b.cfg.Branding && strings.HasPrefix(name, moodPrefix) {
			continue
		}
		if e, ok := uploaded[name]; ok {
			found[name] = e
			continue
		}
		data, err := iconFiles.ReadFile(path.Join("icons", f.Name()))
		if err != nil {
			return err
		}
		e, err := b.client.Rest.CreateApplicationEmoji(b.client.ApplicationID, discord.EmojiCreate{
			Name: iconPrefix + name, Image: *discord.NewIconRaw(discord.IconTypePNG, data),
		})
		if err != nil {
			return fmt.Errorf("uploading %s: %w", f.Name(), err)
		}
		found[name] = *e
	}
	b.icons.Store(&found)
	return nil
}

// currentIcons returns the uploaded icons, or nil if there are none yet.
func (b *Bot) currentIcons() icons {
	if i := b.icons.Load(); i != nil {
		return *i
	}
	return nil
}
