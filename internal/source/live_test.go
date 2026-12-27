//go:build live

package source

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/albatranomar/dimugo/internal/audio"
	"github.com/albatranomar/dimugo/internal/publicnet"
	"github.com/albatranomar/dimugo/internal/tools"
)

// TestLive plays real songs, faster than real time, with the installed tools.
// Run it with: go test -tags live ./internal/source
func TestLive(t *testing.T) {
	dir, _ := filepath.Abs("../../data/bin")
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	env, err := publicnet.Environment(t.Context(), log)
	if err != nil {
		t.Fatal(err)
	}
	c := New(&tools.Manager{Dir: dir}, Options{MaxPlaylist: 5, MaxProcs: 3, Log: log, Env: env})
	tests := []struct {
		name, input string
		volume      int
		whole       bool
		start       time.Duration
	}{
		{"search", "never gonna give you up", 100, true, 0},
		{"youtube link at half volume", "https://www.youtube.com/watch?v=fJ9rUzIMcZQ", 50, true, 0},
		{"soundcloud", "https://soundcloud.com/forss/flickermood", 100, false, 0},
		{"soundcloud search from the middle", "scsearch:forss flickermood", 100, false, 2 * time.Minute},
		{"youtube from the middle", "https://www.youtube.com/watch?v=rFejpH_tAHM", 100, true, 20 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			res, err := c.Lookup(t.Context(), tt.input)
			if err != nil {
				t.Fatal(err)
			}
			track, src, err := c.Open(t.Context(), res.Tracks[0], tt.start)
			if err != nil {
				t.Fatal(err)
			}
			s := audio.NewStream(src, tt.start)
			defer s.Close()
			var first time.Duration
			for tt.whole || s.Position() < tt.start+20*time.Second {
				_, err := s.NextFrame(tt.volume)
				if errors.Is(err, audio.ErrBuffering) {
					time.Sleep(time.Millisecond)
					continue
				}
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("at %v: %v", s.Position(), err)
				}
				if first == 0 {
					first = time.Since(start)
				}
			}
			t.Logf("%s by %s: %v of %v, first audio after %v, via %T", track.Title, track.Artist, s.Position(), track.Duration, first.Round(time.Millisecond), src)
			if first == 0 {
				t.Error("no audio")
			}
			if diff := (s.Position() - track.Duration).Abs(); tt.whole && diff > 2*time.Second {
				t.Errorf("played %v of %v", s.Position(), track.Duration)
			}
		})
	}
	t.Run("private addresses are refused", func(t *testing.T) {
		if _, err := c.Lookup(t.Context(), "http://127.0.0.1:9/a.mp3"); err == nil {
			t.Error("lookup succeeded")
		} else {
			t.Log(err)
		}
	})
}

// TestLiveLinks downloads several songs in full and logs how often a link had
// to be renewed.
func TestLiveLinks(t *testing.T) {
	c := New(&tools.Manager{}, Options{MaxProcs: 3, Log: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))})
	for _, id := range []string{
		"fJ9rUzIMcZQ", "kJQP7kiw5Fk", "L_jWHffIx5E", "9bZkp7q19f0", "dQw4w9WgXcQ", "hTWKbfoikeg",
		"YkgkThdzX-8", "JGwWNGJdvx8", "OPf0YbXqDm0", "RgKAFK5djSk", "CevxZvSJLk8", "09R8_2nJtjg",
	} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			_, m, err := c.resolve(t.Context(), Track{URL: "https://www.youtube.com/watch?v=" + id}, true)
			if err != nil {
				t.Fatal(err)
			}
			renewed := 0
			r := audio.NewRanged(c.http, m.link, 0, func(ctx context.Context, attempt int) (audio.Link, error) {
				renewed++
				_, m, err := c.resolve(ctx, Track{URL: "https://www.youtube.com/watch?v=" + id}, attempt == 1)
				return m.link, err
			})
			defer r.Close()
			n, err := io.Copy(io.Discard, r)
			if err != nil || n != m.link.Size {
				t.Errorf("got %d of %d bytes: %v", n, m.link.Size, err)
			}
			t.Logf("renewed %d times, took %v", renewed, time.Since(start).Round(time.Millisecond))
		})
	}
}

// TestLiveSuggest checks that suggestions arrive within Discord's 3 seconds.
func TestLiveSuggest(t *testing.T) {
	c := New(&tools.Manager{}, Options{MaxProcs: 3})
	for _, q := range []string{"bohem", "daft punk one", "فيروز", "queen we will"} {
		start := time.Now()
		tracks, err := c.Suggest(t.Context(), q, 10)
		took := time.Since(start)
		if err != nil || len(tracks) == 0 || took > 2300*time.Millisecond {
			t.Errorf("%q: %d songs in %v, err %v", q, len(tracks), took, err)
			continue
		}
		t.Logf("%q: %d songs in %v, first is %q", q, len(tracks), took.Round(time.Millisecond), tracks[0].Title)
	}
}

// TestLivePlaylistsAndSites checks the rest of a playlist and other sites.
func TestLivePlaylistsAndSites(t *testing.T) {
	dir, _ := filepath.Abs("../../data/bin")
	c := New(&tools.Manager{Dir: dir}, Options{MaxPlaylist: 20, MaxProcs: 3})
	t.Run("mix", func(t *testing.T) {
		t.Parallel()
		res, err := c.Lookup(t.Context(), "youtube.com/watch?v=dQw4w9WgXcQ&list=RDdQw4w9WgXcQ")
		if err != nil || len(res.Tracks) != 1 || res.ListID == "" {
			t.Fatalf("%+v, %v", res, err)
		}
		rest, err := c.RestOfPlaylist(t.Context(), res.VideoID, res.ListID)
		if err != nil {
			t.Fatal(err)
		}
		for _, track := range rest.Tracks {
			if track.URL == res.Tracks[0].URL {
				t.Error("the first video is in the rest")
			}
		}
		t.Logf("%s: %d more songs", rest.Playlist, len(rest.Tracks))
	})
	for _, site := range []string{YouTube, SoundCloud, Bilibili} {
		t.Run(site, func(t *testing.T) {
			t.Parallel()
			tracks, err := c.Search(t.Context(), site+":lofi", 5)
			if site == Bilibili && err != nil {
				t.Skip("Bilibili refuses some networks: ", err)
			}
			if err != nil || len(tracks) == 0 {
				t.Fatalf("%d results, %v", len(tracks), err)
			}
			t.Logf("%d results, first %+v", len(tracks), tracks[0])
		})
	}
}

// TestLivePrivateNetwork checks that yt-dlp and ffmpeg can't be used to reach
// the network the bot runs in.
func TestLivePrivateNetwork(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer srv.Close()
	dir, _ := filepath.Abs("../../data/bin")
	manager := &tools.Manager{Dir: dir}
	env, err := publicnet.Environment(t.Context(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	// yt-dlp accepts this path on any host.
	link := srv.URL + "/Mediasite/Play/2db6c271681e4f199af3c60d1f82869b1d"
	_, err = New(manager, Options{Env: env}).Lookup(t.Context(), link)
	if err == nil || err.Error() != "I couldn't reach that site." {
		t.Errorf("yt-dlp: got %v", err)
	}
	src, err := audio.NewFFmpeg(manager.FFmpeg(), env, audio.Link{URL: srv.URL}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if _, err := src.Read(); err == nil {
		t.Error("ffmpeg played something")
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("the private server got %d requests", n)
	}
}
