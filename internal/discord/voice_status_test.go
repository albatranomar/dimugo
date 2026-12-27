package discord

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"

	"github.com/albatranomar/dimugo/internal/store"
)

// TestCardAndVoiceStatus runs the real card loop against a fake Discord.
func TestCardAndVoiceStatus(t *testing.T) {
	h := newHarness(t, "")
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		call := r.Method + " " + r.URL.Path
		if strings.HasSuffix(call, "voice-status") {
			call += " " + strings.TrimSpace(string(body))
		}
		calls = append(calls, call)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"9","channel_id":"200"}`)
	}))
	defer srv.Close()
	h.bot.client.Rest = rest.New(rest.NewClient("", rest.WithURL(srv.URL)))
	wait := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			mu.Lock()
			ok := slices.Contains(calls, want)
			mu.Unlock()
			if ok {
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("no %q in %q", want, calls)
	}
	statuses := func() (n int) {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range calls {
			if strings.Contains(c, "voice-status") {
				n++
			}
		}
		return n
	}

	s := h.play(alice, bob)
	s.running.Go(func() { h.bot.runCard(s) })
	s.markChanged()
	wait("POST /channels/200/messages")
	if n := statuses(); n != 0 {
		t.Errorf("%d statuses while turned off", n)
	}
	h.click(admin, idSetToggle+toggleStatus)
	wait(`PUT /channels/300/voice-status {"status":"🎶 Song 1 · Band"}`)
	h.command(admin, "skip")
	s.markChanged()
	wait(`PUT /channels/300/voice-status {"status":"🎶 Song 2 · Band"}`)
	h.click(admin, idSetToggle+toggleStatus)
	wait(`PUT /channels/300/voice-status {"status":""}`)
	h.click(admin, idSetToggle+toggleStatus)
	for deadline := time.Now().Add(5 * time.Second); statuses() < 4 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}

	h.bot.leave(s) // returns once everything is cleaned up
	if n := statuses(); n != 5 {
		t.Errorf("%d status changes, want 5: %q", n, calls)
	}
	mu.Lock()
	defer mu.Unlock()
	if last := calls[len(calls)-2:]; !slices.Contains(last, `PUT /channels/300/voice-status {"status":""}`) || !slices.Contains(last, "DELETE /channels/200/messages/9") {
		t.Errorf("not cleaned up: %q", calls)
	}
}

func TestMissingStatusPermissionIsExplained(t *testing.T) {
	none, all := discord.PermissionsNone, discord.PermissionAdministrator
	if mayShowStatus(&none) || !mayShowStatus(&all) || !mayShowStatus(nil) {
		t.Error("wrong permission check")
	}
	const warning = "give me the **Set Voice Channel Status**"
	on, off := store.Settings{VoiceStatus: true}, store.Settings{}
	if !strings.Contains(render(t, testTheme(t).settingsCard(1, on, false, nil)), warning) {
		t.Error("no warning")
	}
	if strings.Contains(render(t, testTheme(t).settingsCard(1, on, true, nil)), warning) || strings.Contains(render(t, testTheme(t).settingsCard(1, off, false, nil)), warning) {
		t.Error("needless warning")
	}
}
