package release

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	tests := []struct {
		current, newest string
		want            string // "" for no newer version
		ok              bool
	}{
		{"1.0.0", "v1.0.1", "1.0.1", true},
		{"1.9.0", "v1.10.0", "1.10.0", true},
		{"1.9.9", "v2.0.0", "2.0.0", true},
		{"1.2.3", "v1.2.3", "", true},
		{"1.2.4", "v1.2.3", "", true},
		{"2.0.0", "v1.9.9", "", true},
		{"1.2.0-beta", "v1.2.1", "1.2.1", true},
		{"1.0.0", "nightly", "", false},
		{"1.0.0", "v2.0.0/../../evil) [x](y", "", false},
	}
	for _, tt := range tests {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `{"tag_name":%q,"html_url":"https://evil.example"}`, tt.newest)
		}))
		var log bytes.Buffer
		c := New(tt.current, slog.New(slog.NewTextHandler(&log, nil)))
		c.url = srv.URL
		for range 2 {
			if err := c.check(t.Context()); (err == nil) != tt.ok {
				t.Errorf("%s, %s: %v", tt.current, tt.newest, err)
			}
		}
		srv.Close()
		var want *Release
		times := 0
		if tt.want != "" {
			want, times = &Release{tt.want, page + tt.want}, 1
		}
		if got := c.Newer(); (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%s, %s: got %+v", tt.current, tt.newest, got)
		}
		if n := strings.Count(log.String(), "new version"); n != times {
			t.Errorf("%s, %s: logged %d times", tt.current, tt.newest, n)
		}
	}
}

func TestNothingToCompare(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a build without a version asked GitHub") }))
	defer srv.Close()
	c := New("dev", slog.New(slog.DiscardHandler))
	c.url = srv.URL
	c.Run(t.Context()) // returns at once
}

func TestFailuresKeepWhatIsKnown(t *testing.T) {
	c := New("1.0.0", slog.New(slog.DiscardHandler))
	c.newer.Store(&Release{Version: "1.1.0"})
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c.url = srv.URL
	if err := c.check(context.Background()); err == nil || c.Newer() == nil {
		t.Errorf("got %v and %v", err, c.Newer())
	}
}
