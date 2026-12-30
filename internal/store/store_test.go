package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/albatranomar/dimugo/internal/source"
)

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// write puts data in the file of server 5.
func write(t *testing.T, dir, data string) {
	t.Helper()
	dir = filepath.Join(dir, "servers")
	if err := errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "5.json"), []byte(data), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsSurviveARestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := open(t, dir)
	if got := s.Settings(1); !reflect.DeepEqual(got, Default()) {
		t.Errorf("new server has %+v", got)
	}
	want, err := s.Update(1, func(s *Settings) {
		s.DJRole, s.FairQueue, s.Volume, s.Buttons = 7, true, new(0), [][]string{{"pause"}, {"stop"}}
	})
	if err != nil {
		t.Fatal(err)
	}
	s = open(t, dir)
	got := s.Settings(1)
	if got.Volume == nil || *got.Volume != 0 {
		t.Errorf("volume = %v, want 0", got.Volume)
	}
	got.Volume = want.Volume
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(s.Settings(2), Default()) {
		t.Error("another server was changed")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*", "*.tmp")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestMissingSettingsUseDefaults(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, `{"settings":{"fair_queue":true}}`)
	if got := open(t, dir).Settings(5); !got.FairQueue || got.SkipPercent != Default().SkipPercent {
		t.Errorf("got %+v", got)
	}
}

func TestDamagedFileIsNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, `{"sett`)
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "5.json") {
		t.Errorf("err = %v, want one that names the file", err)
	}
}

func TestHistory(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	for i := range MaxHistory + 5 {
		if err := s.AddHistory(1, source.Track{URL: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	before := s.History(1)
	_ = s.AddHistory(1, source.Track{URL: "50", Title: "again"})
	if before[0].URL != fmt.Sprint(MaxHistory+4) {
		t.Error("an earlier result changed")
	}
	got := open(t, dir).History(1)
	if len(got) != MaxHistory || got[0].Title != "again" {
		t.Errorf("%d songs, first %+v", len(got), got[0])
	}
	for _, old := range got[1:] {
		if old.URL == "50" {
			t.Error("a repeated song is listed twice")
		}
	}
}

func TestConcurrentUse(t *testing.T) {
	s := open(t, t.TempDir())
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			_, _ = s.Update(1, func(s *Settings) { s.SkipPercent++ })
			_ = s.AddHistory(1, source.Track{URL: fmt.Sprint(i)})
			_ = s.History(1)
		})
	}
	wg.Wait()
	if got := s.Settings(1).SkipPercent; got != Default().SkipPercent+20 {
		t.Errorf("lost updates: %d", got)
	}
	if n := len(s.History(1)); n != 20 {
		t.Errorf("%d songs", n)
	}
}
