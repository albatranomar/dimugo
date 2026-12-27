// Package source finds songs and opens their audio, using yt-dlp.
package source

import (
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Track is a song that can be queued. It holds no short-lived data.
type Track struct {
	URL       string // web page of the song
	Title     string
	Artist    string
	Duration  time.Duration // 0 if unknown
	Thumbnail string
	Live      bool
	Requester uint64 // Discord user ID
}

// Result is what a lookup found.
type Result struct {
	Tracks   []Track
	Playlist string // title, if the lookup was for a playlist

	// VideoID and ListID are set if the lookup was for a YouTube video that
	// was opened from a playlist. PlaylistLink makes a link from them.
	VideoID, ListID string
}

// Normalize fixes links that were pasted as <link> or without https://.
func Normalize(input string) string {
	input = strings.TrimSpace(input)
	if len(input) > 2 && input[0] == '<' && input[len(input)-1] == '>' {
		input = input[1 : len(input)-1]
	}
	host, _, isPath := strings.Cut(input, "/")
	if isPath && (isYouTubeHost(host) || strings.EqualFold(host, "soundcloud.com")) {
		return "https://" + input
	}
	return input
}

// IsURL reports whether s should be opened as a link instead of searched for.
func IsURL(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// playlistOf returns the video and playlist IDs of a YouTube link that names
// both, or "" if it doesn't.
func playlistOf(link string) (video, list string) {
	u, err := url.Parse(link)
	if err != nil || !isYouTube(link) {
		return "", ""
	}
	video, list = u.Query().Get("v"), u.Query().Get("list")
	if u.Hostname() == "youtu.be" {
		video = strings.Trim(u.Path, "/")
	}
	if !plainID.MatchString(video) || !plainID.MatchString(list) {
		return "", ""
	}
	return video, list
}

// PlaylistLink links to a video as part of a playlist.
func PlaylistLink(video, list string) string {
	return "https://www.youtube.com/watch?v=" + video + "&list=" + list
}

var plainID = regexp.MustCompile(`^[\w-]{1,64}$`)

func isYouTube(link string) bool {
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	return isYouTubeHost(u.Hostname())
}

func isYouTubeHost(host string) bool {
	host = strings.ToLower(host)
	return host == "youtu.be" || host == "youtube.com" || strings.HasSuffix(host, ".youtube.com")
}
