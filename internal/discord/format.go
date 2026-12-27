package discord

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"

	"github.com/albatranomar/dimugo/internal/source"
)

const (
	pageSize = 10
	// Longer links are left out, or a page of songs could be more than the 4000
	// characters that Discord allows.
	maxLink = 150
)

type replyFunc func(discord.MessageCreate, ...rest.RequestOpt) error

// message builds a Components V2 message that never pings anyone.
func message(c discord.ContainerComponent) discord.MessageCreate {
	m := discord.NewMessageCreateV2(c)
	m.AllowedMentions = &discord.AllowedMentions{}
	return m
}

// edit turns a new message into an update of an existing one.
func edit(m discord.MessageCreate) discord.MessageUpdate {
	u := discord.NewMessageUpdateV2(m.Components...)
	u.AllowedMentions = m.AllowedMentions
	return u
}

// songKey identifies a song in a menu, where Discord allows 100 characters.
func songKey(t source.Track) string {
	if len(t.URL) <= 100 {
		return t.URL
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(t.URL)))
}

// songOptions lists songs in a menu, with their songKey as values.
func songOptions(tracks []source.Track) []discord.StringSelectMenuOption {
	options := make([]discord.StringSelectMenuOption, 0, len(tracks))
	for _, t := range tracks {
		options = append(options, discord.NewStringSelectMenuOption(clip(t.Title, 100), songKey(t)).
			WithDescription(clip(strings.Trim(length(t)+" · "+t.Artist, " ·"), 100)))
	}
	return options
}

// pageOf returns the range of items on a page, which is limited to those that
// exist, and the number of pages.
func pageOf(items, page int) (start, end, actual, pages int) {
	pages = (items + pageSize - 1) / pageSize
	page = min(max(page, 0), pages-1)
	return page * pageSize, min((page+1)*pageSize, items), page, pages
}

func pageButtons(id string, page, pages int) discord.ActionRowComponent {
	return discord.NewActionRow(
		discord.NewSecondaryButton("Previous", fmt.Sprint(id, page-1)).WithDisabled(page == 0),
		discord.NewSecondaryButton("Next", fmt.Sprint(id, page+1)).WithDisabled(page == pages-1),
	)
}

// songList numbers songs, continuing after the given number.
func songList(tracks []source.Track, after int) string {
	var list strings.Builder
	for i, t := range tracks {
		fmt.Fprintf(&list, "%d. %s `%s`\n", after+i+1, link(t), length(t))
	}
	return list.String()
}

func link(t source.Track) string { return linkTo(t.Title, t.URL) }

func linkTo(title, url string) string {
	// Parentheses and spaces would end the link early.
	url = strings.NewReplacer("(", "%28", ")", "%29", " ", "%20", "<", "%3C", ">", "%3E").Replace(url)
	if len(url) > maxLink {
		return escape(clip(title, 100))
	}
	return fmt.Sprintf("[%s](%s)", escape(clip(title, 100)), url)
}

func length(t source.Track) string {
	switch {
	case t.Live:
		return "live"
	case t.Duration <= 0:
		return "?"
	default:
		return clock(t.Duration)
	}
}

func clock(d time.Duration) string {
	s := int(d.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func clip(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}

var markdown = strings.NewReplacer(
	`\`, `\\`, `*`, `\*`, `_`, `\_`, `~`, `\~`, "`", "\\`", `|`, `\|`, `>`, `\>`,
	`[`, `\[`, `]`, `\]`, `<`, `\<`, `#`, `\#`, "\n", " ",
)

// escape makes s show literally instead of as Discord markdown.
func escape(s string) string { return markdown.Replace(s) }
