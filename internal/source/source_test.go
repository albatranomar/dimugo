package source

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/albatranomar/dimugo/internal/audio"
)

// TestMain lets the test binary stand in for yt-dlp.
func TestMain(m *testing.M) {
	if out := os.Getenv("FAKE_YTDLP"); out != "" {
		if log := os.Getenv("FAKE_YTDLP_LOG"); log != "" {
			f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			fmt.Fprintln(f, strings.Join(os.Args[1:], " "))
			f.Close()
		}
		if msg, ok := strings.CutPrefix(out, "fail:"); ok {
			fmt.Fprintln(os.Stderr, msg)
			os.Exit(1)
		}
		fmt.Println(out)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeTools struct{ ffmpeg string }

func (fakeTools) YTDLP() string     { return os.Args[0] }
func (f fakeTools) FFmpeg() string  { return f.ffmpeg }
func (fakeTools) JSRuntime() string { return "deno:/bin/deno" }

// fake returns a Client whose yt-dlp prints out, and a func listing its runs.
func fake(t *testing.T, out string) (*Client, func() []string) {
	log := t.TempDir() + "/log"
	t.Setenv("FAKE_YTDLP", out)
	t.Setenv("FAKE_YTDLP_LOG", log)
	return New(fakeTools{}, Options{MaxPlaylist: 50}), func() []string {
		b, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
}

const video = `{"_type":"video","id":"x","title":"Song","url":"https://cdn.example/a","webpage_url":"https://yt.example/x",
	"channel":"Band","duration":61.4,"thumbnail":"https://i.example/x.jpg","ext":"webm","acodec":"opus","protocol":"https",
	"filesize":1000,"http_headers":{"User-Agent":"ua"},"available_at":1700000000}`

func TestLookupVideoIsResolvedOnce(t *testing.T) {
	c, runs := fake(t, video)
	res, err := c.Lookup(t.Context(), " https://yt.example/x ")
	if err != nil {
		t.Fatal(err)
	}
	want := Track{URL: "https://yt.example/x", Title: "Song", Artist: "Band", Duration: 61 * time.Second, Thumbnail: "https://i.example/x.jpg"}
	if len(res.Tracks) != 1 || res.Tracks[0] != want || res.Playlist != "" {
		t.Errorf("got %+v", res)
	}
	c.Prefetch(t.Context(), res.Tracks[0])
	_, src, err := c.Open(t.Context(), res.Tracks[0], 0)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if _, ok := src.(*audio.WebM); !ok {
		t.Errorf("source is %T, want *audio.WebM", src)
	}
	if got := runs(); len(got) != 1 {
		t.Errorf("yt-dlp ran %d times, want 1: %v", len(got), got)
	}
}

func TestLookupPlaylist(t *testing.T) {
	c, runs := fake(t, `{"_type":"playlist","title":"Mix","entries":[
		{"title":"A","url":"https://yt.example/a","thumbnails":[{"url":"small"},{"url":"big"}]},
		null, {"title":"[Private video]","url":"https://yt.example/p"}, {"title":"B","url":"https://yt.example/b","live_status":"is_live"}]}`)
	res, err := c.Lookup(t.Context(), "https://yt.example/list")
	if err != nil {
		t.Fatal(err)
	}
	if res.Playlist != "Mix" || len(res.Tracks) != 2 || res.Tracks[0].Thumbnail != "big" || !res.Tracks[1].Live {
		t.Errorf("got %+v", res)
	}
	if run := runs()[0]; !strings.Contains(run, "--playlist-end 50") {
		t.Errorf("no playlist limit in %q", run)
	}
}

func TestInputCannotBecomeAnOption(t *testing.T) {
	c, runs := fake(t, `{"_type":"playlist","entries":[`+video+`]}`)
	if _, err := c.Lookup(t.Context(), "--exec evil"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Search(t.Context(), "--exec evil", 5); err != nil {
		t.Fatal(err)
	}
	for i, prefix := range []string{"ytsearch1:", "ytsearch5:"} {
		if run := runs()[i]; !strings.HasSuffix(run, " -- "+prefix+"--exec evil") || !strings.Contains(run, "-generic") {
			t.Errorf("unsafe command line %q", run)
		}
	}
}

func TestErrorsAreReadable(t *testing.T) {
	tests := []struct{ stderr, want string }{
		{"ERROR: [youtube] abc123: Video unavailable", "I couldn't load that: Video unavailable"},
		{"WARNING: x\nERROR: [youtube] a-b: Sign in to confirm you’re not a bot. Use --cookies", "YouTube is refusing requests from the bot's network right now."},
		{"ERROR: Unsupported URL: http://x", "I can't play links from that site."},
		{"ERROR: [x] y: Broken; please report this issue on GitHub", "I couldn't load that: Broken"},
		{"Traceback", "I couldn't load that."},
	}
	for _, tt := range tests {
		c, _ := fake(t, "fail:"+tt.stderr)
		_, err := c.Lookup(t.Context(), "https://a.example")
		var e *Error
		if !errors.As(err, &e) || e.Message != tt.want {
			t.Errorf("%q: got %v, want %q", tt.stderr, err, tt.want)
		}
	}
}

func TestOpenNeedsFFmpegForOtherFormats(t *testing.T) {
	c, _ := fake(t, strings.Replace(video, `"webm"`, `"m4a"`, 1))
	_, _, err := c.Open(t.Context(), Track{URL: "https://yt.example/x"}, 0)
	var e *Error
	if !errors.As(err, &e) || !strings.Contains(e.Message, "ffmpeg") {
		t.Errorf("err = %v", err)
	}
}

func TestCancelledWhileWaitingForASlot(t *testing.T) {
	c, runs := fake(t, video)
	c.slots <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Lookup(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if slices.ContainsFunc(runs(), func(s string) bool { return s != "" }) {
		t.Error("yt-dlp was started anyway")
	}
}

func TestYouTubeFallsBackToDefaultClients(t *testing.T) {
	c, runs := fake(t, "fail:ERROR: [youtube] x: No formats")
	if _, err := c.Lookup(t.Context(), "https://music.youtube.com/watch?v=x"); err == nil {
		t.Fatal("lookup succeeded")
	}
	got := runs()
	if len(got) != 2 || !strings.Contains(got[0], fastClient) || strings.Contains(got[1], fastClient) {
		t.Errorf("runs = %q", got)
	}
}

func TestSuggest(t *testing.T) {
	c, runs := fake(t, `{"_type":"playlist","entries":[`+video+`]}`)
	c.slots <- struct{}{} // playback being busy must not matter
	for _, query := range []string{"Song", "song"} {
		tracks, err := c.Suggest(t.Context(), query, 10)
		if err != nil || len(tracks) != 1 || tracks[0].Title != "Song" {
			t.Fatalf("got %v, err %v", tracks, err)
		}
	}
	if got := runs(); len(got) != 1 || !strings.HasSuffix(got[0], "-- ytsearch10:Song") {
		t.Errorf("runs = %q, want one search", got)
	}
}

func TestSearchPrefixes(t *testing.T) {
	tests := []struct{ input, site, query string }{
		{"lofi", "ytsearch", "lofi"},
		{"scsearch:lofi", "scsearch", "lofi"},
		{"SCSearch: lofi beats", "scsearch", "lofi beats"},
		{"bilisearch:x", "bilisearch", "x"},
		{"re: scsearch:x", "ytsearch", "re: scsearch:x"},
	}
	for _, tt := range tests {
		if site, query := splitSearch(tt.input); site != tt.site || query != tt.query {
			t.Errorf("%q: got %q %q", tt.input, site, query)
		}
	}
}

func TestPlaylistOf(t *testing.T) {
	tests := []struct{ link, video, list string }{
		{"https://www.youtube.com/watch?v=abc-1&list=PL_2&index=3", "abc-1", "PL_2"},
		{"https://youtu.be/abc?list=RDabc", "abc", "RDabc"},
		{"https://www.youtube.com/watch?v=abc", "", ""},
		{"https://www.youtube.com/playlist?list=PL2", "", ""},
		{"https://www.youtube.com/watch?v=abc&list=a/b", "", ""},
		{"https://other.example/watch?v=abc&list=PL2", "", ""},
	}
	for _, tt := range tests {
		if video, list := playlistOf(tt.link); video != tt.video || list != tt.list {
			t.Errorf("%s: got %q %q", tt.link, video, list)
		}
	}
}

func TestNormalize(t *testing.T) {
	for input, want := range map[string]string{
		" <https://youtu.be/a> ": "https://youtu.be/a",
		"youtube.com/watch?v=a":  "https://youtube.com/watch?v=a",
		"soundcloud.com/a/b":     "https://soundcloud.com/a/b",
		"AC/DC thunderstruck":    "AC/DC thunderstruck",
		"youtu.be":               "youtu.be",
		"<3":                     "<3",
	} {
		if got := Normalize(input); got != want {
			t.Errorf("%q became %q, want %q", input, got, want)
		}
	}
}
