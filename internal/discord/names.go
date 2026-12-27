package discord

import (
	"regexp"
	"strings"

	"github.com/albatranomar/dimugo/internal/source"
)

var (
	// Words that YouTube titles add in brackets, such as "(Official Video)".
	videoWords = regexp.MustCompile(`(?i)\s*[(\[](?:\s*(?:official|music|lyrics?|video|audio|visuali[sz]er|clip|hd|hq|4k|mv|m/v|remaster(?:ed)?)\b)+\s*[)\]]`)
	// Endings that YouTube adds to the names of artists' channels.
	channelWords = regexp.MustCompile(`(?i)(?:\s+-\s+topic|\s+official|\s*vevo)$`)
	dash         = regexp.MustCompile(`^\s*[-–—:|]\s*`)
)

// displayName returns a song's title and artist without what video sites add.
func displayName(t source.Track) (title, artist string) {
	artist = strings.TrimSpace(channelWords.ReplaceAllString(t.Artist, ""))
	if artist == "" {
		artist = t.Artist
	}
	title = strings.TrimSpace(videoWords.ReplaceAllString(t.Title, ""))
	// "Artist - Song" repeats the artist.
	if len(title) > len(artist) && artist != "" && strings.EqualFold(title[:len(artist)], artist) {
		if rest := title[len(artist):]; dash.MatchString(rest) {
			title = dash.ReplaceAllString(rest, "")
		}
	}
	if title == "" {
		title = t.Title
	}
	return title, artist
}
