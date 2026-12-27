package discord

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

// testIcons pretends that every icon was uploaded.
func testIcons(t *testing.T) icons {
	t.Helper()
	files, err := iconFiles.ReadDir("icons")
	if err != nil {
		t.Fatal(err)
	}
	all := icons{}
	for i, f := range files {
		name := strings.TrimSuffix(f.Name(), ".png")
		all[name] = discord.Emoji{ID: snowflake.ID(1000000000000000000 + i), Name: iconPrefix + name}
	}
	return all
}

func TestIconsAreUploadedOnce(t *testing.T) {
	h := newHarness(t, "")
	var uploaded []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			items := `{"id":"1","name":"someone_elses"}`
			for _, name := range append(uploaded, iconPrefix+"stop") {
				items += `,{"id":"5","name":"` + name + `"}`
			}
			_, _ = io.WriteString(w, `{"items":[`+items+`]}`)
			return
		}
		var e struct{ Name, Image string }
		_ = json.NewDecoder(r.Body).Decode(&e)
		if !strings.HasPrefix(e.Image, "data:image/png;base64,") {
			t.Errorf("%s has no picture", e.Name)
		}
		uploaded = append(uploaded, e.Name)
		_, _ = io.WriteString(w, `{"id":"7","name":"`+e.Name+`"}`)
	}))
	defer srv.Close()
	h.bot.client.Rest = rest.New(rest.NewClient("", rest.WithURL(srv.URL)))

	want := len(testIcons(t))
	for range 2 {
		if err := h.bot.uploadIcons(); err != nil {
			t.Fatal(err)
		}
		if len(uploaded) != want-1 {
			t.Fatalf("uploaded %d, want %d", len(uploaded), want-1)
		}
	}
	if got := h.bot.currentIcons(); len(got) != want || got["stop"].ID != 5 || got["pause"].ID == 0 {
		t.Errorf("got %v", got)
	}

	// Faces uploaded earlier are not used without branding.
	h.bot.cfg.Branding = false
	if err := h.bot.uploadIcons(); err != nil {
		t.Fatal(err)
	}
	if got := h.bot.currentIcons(); len(got) != want-4 || got["pause"].ID == 0 || got[moodAsleep].ID != 0 {
		t.Errorf("without branding: %v", got)
	}
}

func TestEveryIconExists(t *testing.T) {
	all := testIcons(t)
	names := append(slices.Collect(maps.Keys(plainIcons)), moodAsleep, moodSearching, moodFailed, moodAdded)
	for _, name := range names {
		if _, ok := all[name]; !ok {
			t.Errorf("no picture for %s", name)
		}
	}
	for n := -1; n <= 45; n++ {
		if bar := all.bar(float64(n) / 40); strings.Count(bar, "<:"+iconPrefix+"bar_") != barPieces || strings.Contains(bar, ":0>") {
			t.Errorf("%d/40: %s", n, bar)
		}
	}
}

func TestBar(t *testing.T) {
	short := func(fraction float64) string {
		return strings.NewReplacer("start_full", "(", "start_empty", "[", "end_full", ")", "end_empty", "]", "full", "#", "half", "+", "empty", "-").
			Replace(strings.Join(barNames(testIcons(t).bar(fraction)), ""))
	}
	for fraction, want := range map[float64]string{0: "[--------]", 0.02: "[--------]", 0.05: "(--------]", 0.5: "(####----]", 0.56: "(####+---]", 1: "(########)"} {
		if got := short(fraction); got != want {
			t.Errorf("%v: got %s, want %s", fraction, got, want)
		}
	}
}

func barNames(bar string) (names []string) {
	for _, e := range strings.Split(strings.Trim(bar, "<>"), "><") {
		names = append(names, strings.TrimPrefix(strings.Split(e, ":")[1], iconPrefix+"bar_"))
	}
	return names
}
