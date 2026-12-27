package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/albatranomar/dimugo/internal/audio"
	"github.com/albatranomar/dimugo/internal/publicnet"
)

const (
	runTimeout = 45 * time.Second
	suggestTTL = 10 * time.Minute
	linkTTL    = time.Hour // links usually work for about six hours
	// fastClient is a YouTube client whose links work at once and need no
	// JavaScript. Links from yt-dlp's default clients are more reliable, but
	// take about five seconds longer to start.
	fastClient = "youtube:player_client=visionos"
	formats    = "bestaudio[acodec=opus][ext=webm]/bestaudio/best"
)

// Tools provides the paths of external programs. An empty path means missing.
// Paths may change while running, when a tool is updated.
type Tools interface {
	YTDLP() string
	FFmpeg() string
	JSRuntime() string // in yt-dlp's "name:path" form
}

// Error is a failure that can be shown to users as is.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// Options configures a Client.
type Options struct {
	CacheDir    string
	MaxPlaylist int // tracks taken from one playlist
	MaxProcs    int // yt-dlp processes run at once
	// Env is the environment of yt-dlp and ffmpeg, or nil for the current one.
	Env []string
	Log *slog.Logger
}

// Client finds and opens songs. It is safe for concurrent use.
type Client struct {
	tools Tools
	opts  Options
	http  *http.Client
	slots chan struct{}
	// Suggestions have their own limit, so typing never delays playback.
	suggestSlots chan struct{}

	mu          sync.Mutex
	links       map[string]media       // by page URL
	suggestions map[string]suggestions // by query
}

type media struct {
	link   audio.Link
	webm   bool // playable without ffmpeg
	expiry time.Time
}

type suggestions struct {
	tracks []Track
	expiry time.Time
}

// New returns a Client that runs the given tools.
func New(tools Tools, opts Options) *Client {
	opts.MaxProcs = max(opts.MaxProcs, 1)
	opts.MaxPlaylist = max(opts.MaxPlaylist, 1)
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	return &Client{
		tools: tools,
		opts:  opts,
		http:  &http.Client{Transport: publicnet.Transport()},
		slots: make(chan struct{}, opts.MaxProcs),
		links: map[string]media{},

		suggestSlots: make(chan struct{}, opts.MaxProcs),
		suggestions:  map[string]suggestions{},
	}
}

// Search returns up to n results for query, from YouTube unless it starts with
// another site's prefix.
func (c *Client) Search(ctx context.Context, query string, n int) ([]Track, error) {
	info, err := c.run(ctx, searchArgs(query, n)...)
	if err != nil {
		return nil, err
	}
	return info.tracks(), nil
}

// Suggest is Search for a query that is still being typed. It remembers
// recent results.
func (c *Client) Suggest(ctx context.Context, query string, n int) ([]Track, error) {
	key := fmt.Sprint(n, strings.ToLower(query))
	c.mu.Lock()
	known, ok := c.suggestions[key]
	c.mu.Unlock()
	if ok && time.Now().Before(known.expiry) {
		return known.tracks, nil
	}
	info, err := c.runIn(ctx, c.suggestSlots, searchArgs(query, n)...)
	if err != nil {
		return nil, err
	}
	tracks := info.tracks()

	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, old := range c.suggestions {
		if now.After(old.expiry) {
			delete(c.suggestions, k)
		}
	}
	c.suggestions[key] = suggestions{tracks, now.Add(suggestTTL)}
	return tracks, nil
}

func searchArgs(input string, n int) []string {
	site, query := splitSearch(input)
	return []string{"--flat-playlist", "--", fmt.Sprintf("%s%d:%s", site, n, query)}
}

// Prefixes that make Search, Suggest and Lookup use a site, as in "site:query".
const (
	YouTube    = "ytsearch"
	SoundCloud = "scsearch"
	Bilibili   = "bilisearch"
)

// splitSearch separates the site from a search.
func splitSearch(input string) (site, query string) {
	for _, site := range []string{YouTube, SoundCloud, Bilibili} {
		if len(input) > len(site) && strings.EqualFold(input[:len(site)+1], site+":") {
			return site, strings.TrimSpace(input[len(site)+1:])
		}
	}
	return YouTube, input
}

// Lookup finds what input refers to: the songs behind a link, or the best
// search result for anything else.
func (c *Client) Lookup(ctx context.Context, input string) (Result, error) {
	input = Normalize(input)
	if input == "" {
		return Result{}, &Error{"Give me a song name or a link."}
	}
	if !IsURL(input) {
		// Resolving the result now saves a second yt-dlp run when it plays.
		site, query := splitSearch(input)
		run := c.run
		if site == YouTube {
			run = c.runFast
		}
		info, err := run(ctx, "-f", formats, "--", fmt.Sprintf("%s1:%s", site, query))
		if err != nil {
			return Result{}, err
		}
		tracks := info.tracks()
		if len(tracks) == 0 {
			return Result{}, &Error{"I couldn't find anything for that search."}
		}
		c.store(tracks[0].URL, info.Entries[0])
		return Result{Tracks: tracks[:1]}, nil
	}

	run := c.run
	if isYouTube(input) {
		run = c.runFast
	}
	res, err := c.lookupURL(ctx, run, input, "--no-playlist")
	if err == nil && res.Playlist == "" {
		res.VideoID, res.ListID = playlistOf(input)
	}
	return res, err
}

// RestOfPlaylist returns the songs of a YouTube playlist except one.
func (c *Client) RestOfPlaylist(ctx context.Context, video, list string) (Result, error) {
	res, err := c.lookupURL(ctx, c.run, PlaylistLink(video, list), "--yes-playlist")
	if err != nil {
		return res, err
	}
	res.Tracks = slices.DeleteFunc(res.Tracks, func(t Track) bool { return strings.HasSuffix(t.URL, "v="+video) })
	if len(res.Tracks) == 0 {
		return res, &Error{"There are no other songs in that playlist."}
	}
	return res, nil
}

type runner func(context.Context, ...string) (*info, error)

func (c *Client) lookupURL(ctx context.Context, run runner, input, mode string) (Result, error) {
	info, err := run(ctx, "--flat-playlist", mode,
		"--playlist-end", strconv.Itoa(c.opts.MaxPlaylist), "-f", formats, "--", input)
	if err != nil {
		return Result{}, err
	}
	res := Result{Tracks: info.tracks()}
	if info.Type == "playlist" {
		res.Playlist = info.Title
	} else if len(res.Tracks) == 1 {
		c.store(res.Tracks[0].URL, info)
	}
	if len(res.Tracks) == 0 {
		return Result{}, &Error{"There is nothing playable behind that link."}
	}
	return res, nil
}

// Prefetch resolves t ahead of time so Open is quick. Errors surface in Open.
func (c *Client) Prefetch(ctx context.Context, t Track) {
	if _, ok := c.cached(t.URL); ok {
		return
	}
	if _, _, err := c.resolve(ctx, t, true); err != nil && ctx.Err() == nil {
		c.opts.Log.Debug("prefetch failed", "url", t.URL, "err", err)
	}
}

// Open starts reading the audio of t, beginning at start. The returned Track has details that may
// have been missing when it was listed in a playlist.
func (c *Client) Open(ctx context.Context, t Track, start time.Duration) (Track, audio.Source, error) {
	m, ok := c.cached(t.URL)
	if !ok {
		var err error
		if t, m, err = c.resolve(ctx, t, true); err != nil {
			return t, nil, err
		}
	}
	if m.webm {
		refresh := func(ctx context.Context, attempt int) (audio.Link, error) {
			c.opts.Log.Debug("renewing link", "url", t.URL, "attempt", attempt)
			_, m, err := c.resolve(ctx, t, attempt == 1)
			return m.link, err
		}
		at := func(offset int64) io.ReadCloser { return audio.NewRanged(c.http, m.link, offset, refresh) }
		return t, audio.NewWebMAt(at(0), start, at), nil
	}
	path := c.tools.FFmpeg()
	if path == "" {
		return t, nil, &Error{"This site needs ffmpeg, which isn't installed on the bot's machine."}
	}
	src, err := audio.NewFFmpeg(path, c.opts.Env, m.link, start)
	if err != nil {
		return t, nil, err
	}
	return t, src, nil
}

func (c *Client) resolve(ctx context.Context, t Track, fast bool) (Track, media, error) {
	run := c.run
	if fast && isYouTube(t.URL) {
		run = c.runFast
	}
	info, err := run(ctx, "--no-playlist", "-f", formats, "--", t.URL)
	if err != nil {
		return t, media{}, err
	}
	if info.Type == "playlist" || info.URL == "" {
		return t, media{}, &Error{"That song has no playable audio."}
	}
	full := info.track()
	full.URL, full.Requester = t.URL, t.Requester
	return full, c.store(t.URL, info), nil
}

func (c *Client) cached(url string) (media, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.links[url]
	return m, ok && time.Now().Before(m.expiry)
}

func (c *Client) store(url string, info *info) media {
	m := info.media()
	now := time.Now()
	m.expiry = now.Add(linkTTL)
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, old := range c.links {
		if now.After(old.expiry) {
			delete(c.links, k)
		}
	}
	c.links[url] = m
	return m
}

// runFast is run with fastClient, falling back to the default clients.
func (c *Client) runFast(ctx context.Context, args ...string) (*info, error) {
	info, err := c.run(ctx, append([]string{"--extractor-args", fastClient}, args...)...)
	if err != nil && ctx.Err() == nil {
		return c.run(ctx, args...)
	}
	return info, err
}

// run executes yt-dlp and decodes its JSON output.
func (c *Client) run(ctx context.Context, args ...string) (*info, error) {
	return c.runIn(ctx, c.slots, args...)
}

// runIn is run, limited by the given slots.
func (c *Client) runIn(ctx context.Context, slots chan struct{}, args ...string) (*info, error) {
	path := c.tools.YTDLP()
	if path == "" {
		return nil, &Error{"yt-dlp isn't installed on the bot's machine."}
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	base := []string{
		"--ignore-config", "--quiet", "--no-warnings", "--dump-single-json",
		"--socket-timeout", "4",
		// The generic extractor would fetch any URL a user types.
		"--use-extractors", "default,-generic",
	}
	if c.opts.CacheDir != "" {
		base = append(base, "--cache-dir", c.opts.CacheDir)
	}
	if js := c.tools.JSRuntime(); js != "" {
		base = append(base, "--js-runtimes", js)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, append(base, args...)...)
	cmd.Env = c.opts.Env
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 2 * time.Second

	start := time.Now()
	err := cmd.Run()
	c.opts.Log.Debug("ran yt-dlp", "args", args, "took", time.Since(start).Round(time.Millisecond), "err", err)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, &Error{"That took too long to look up. Try again."}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c.opts.Log.Warn("yt-dlp failed", "err", err, "stderr", strings.TrimSpace(stderr.String()))
		return nil, &Error{describe(stderr.String())}
	}
	var out info
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return nil, fmt.Errorf("reading yt-dlp output: %w", err)
	}
	return &out, nil
}

var errorLine = regexp.MustCompile(`(?m)^ERROR: (?:\[[^\]]+\] )?(?:[\w-]+: )?(.+)$`)

// describe turns yt-dlp's stderr into one short sentence for users.
func describe(stderr string) string {
	m := errorLine.FindStringSubmatch(stderr)
	if m == nil {
		return "I couldn't load that."
	}
	switch msg := m[1]; {
	case strings.Contains(msg, "Unsupported URL"), strings.Contains(msg, "No suitable extractor"):
		return "I can't play links from that site."
	case strings.Contains(msg, "Unable to connect to proxy"), strings.Contains(msg, "HTTP Error 502"):
		return "I couldn't reach that site."
	case strings.Contains(msg, "confirm you’re not a bot"), strings.Contains(msg, "confirm you're not a bot"):
		return "YouTube is refusing requests from the bot's network right now."
	case strings.Contains(msg, "confirm your age"):
		return "That video is age-restricted, so I can't play it."
	default:
		msg, _, _ = strings.Cut(msg, "; please report")
		msg, _, _ = strings.Cut(msg, ". Use --")
		msg, _, _ = strings.Cut(msg, ". You might want to")
		if r := []rune(msg); len(r) > 200 {
			msg = string(r[:200]) + "…"
		}
		return "I couldn't load that: " + msg
	}
}

// info is the part of yt-dlp's JSON output that is used.
type info struct {
	Type        string            `json:"_type"`
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	URL         string            `json:"url"`
	WebpageURL  string            `json:"webpage_url"`
	Track       string            `json:"track"`
	Artist      string            `json:"artist"`
	Channel     string            `json:"channel"`
	Uploader    string            `json:"uploader"`
	Duration    float64           `json:"duration"`
	Thumbnail   string            `json:"thumbnail"`
	Thumbnails  []thumbnail       `json:"thumbnails"`
	IsLive      bool              `json:"is_live"`
	LiveStatus  string            `json:"live_status"`
	Ext         string            `json:"ext"`
	ACodec      string            `json:"acodec"`
	Protocol    string            `json:"protocol"`
	Filesize    int64             `json:"filesize"`
	Headers     map[string]string `json:"http_headers"`
	AvailableAt int64             `json:"available_at"`
	Entries     []*info           `json:"entries"`
}

type thumbnail struct {
	URL string `json:"url"`
}

func (i *info) tracks() []Track {
	if i.Type != "playlist" {
		return []Track{i.track()}
	}
	tracks := make([]Track, 0, len(i.Entries))
	for _, e := range i.Entries {
		if e == nil || e.Title == "[Private video]" || e.Title == "[Deleted video]" {
			continue
		}
		if t := e.track(); IsURL(t.URL) {
			tracks = append(tracks, t)
		}
	}
	return tracks
}

func (i *info) track() Track {
	t := Track{
		URL:       first(i.WebpageURL, i.URL),
		Title:     first(i.Title, i.Track, i.WebpageURL, i.URL),
		Artist:    first(i.Artist, i.Channel, i.Uploader),
		Duration:  time.Duration(i.Duration * float64(time.Second)).Round(time.Second),
		Thumbnail: i.Thumbnail,
		Live:      i.IsLive || i.LiveStatus == "is_live",
	}
	if n := len(i.Thumbnails); t.Thumbnail == "" && n > 0 {
		t.Thumbnail = i.Thumbnails[n-1].URL // sorted from worst to best
	}
	return t
}

func (i *info) media() media {
	m := media{link: audio.Link{URL: i.URL, Headers: i.Headers, Size: i.Filesize}}
	m.link.Segmented = strings.HasPrefix(i.Protocol, "m3u8") || strings.Contains(i.Protocol, "dash")
	if i.AvailableAt > 0 {
		m.link.AvailableAt = time.Unix(i.AvailableAt, 0)
	}
	m.webm = i.Ext == "webm" && i.ACodec == "opus" && i.Filesize > 0 &&
		(i.Protocol == "https" || i.Protocol == "http")
	return m
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
