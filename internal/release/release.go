// Package release finds out whether there is a newer version of the bot. It
// never installs anything.
package release

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync/atomic"
	"time"
)

const (
	latest = "https://api.github.com/repos/albatranomar/dimugo/releases/latest"
	page   = "https://github.com/albatranomar/dimugo/releases/tag/v"
)

// Release is a published version.
type Release struct {
	Version string // such as 1.2.0
	URL     string // page that says what changed
}

// Checker looks for versions newer than the one that is running. Use New to
// make one. It is safe for concurrent use.
type Checker struct {
	current string
	url     string
	log     *slog.Logger
	newer   atomic.Pointer[Release]
}

// New returns a Checker for a bot of the given version.
func New(current string, log *slog.Logger) *Checker {
	return &Checker{current: current, url: latest, log: log}
}

// Newer returns the newer version, or nil if none is known.
func (c *Checker) Newer() *Release { return c.newer.Load() }

// Run checks now and then daily, until ctx is done. It does nothing for a bot
// that was built without a version.
func (c *Checker) Run(ctx context.Context) {
	if _, ok := parse(c.current); !ok {
		return
	}
	for {
		if err := c.check(ctx); err != nil && ctx.Err() == nil {
			c.log.Debug("could not check for a new version", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

func (c *Checker) check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", c.url, res.Status)
	}
	var found struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&found); err != nil {
		return fmt.Errorf("reading the newest release: %w", err)
	}
	newest, ok := parse(found.Tag)
	if !ok {
		return fmt.Errorf("the newest release has the unknown version %q", found.Tag)
	}
	current, _ := parse(c.current)
	if slices.Compare(newest, current) <= 0 {
		c.newer.Store(nil) // a release may have been withdrawn
		return nil
	}
	version := fmt.Sprintf("%d.%d.%d", newest[0], newest[1], newest[2])
	r := &Release{Version: version, URL: page + version}
	if old := c.newer.Swap(r); old == nil || *old != *r {
		c.log.Info("a new version of Dimugo is available", "version", r.Version, "running", c.current, "see", r.URL)
	}
	return nil
}

// Test versions, such as 1.2.0-beta, count as the version they lead up to.
var version = regexp.MustCompile(`^v?(\d{1,9})\.(\d{1,9})\.(\d{1,9})(?:[-+].*)?$`)

func parse(s string) (numbers []int, ok bool) {
	m := version.FindStringSubmatch(s)
	if m == nil {
		return nil, false
	}
	for _, part := range m[1:] {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		numbers = append(numbers, n)
	}
	return numbers, true
}
