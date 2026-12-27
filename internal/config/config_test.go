package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestLoad(t *testing.T) {
	file := write(t, "token = \"file\"\ndefault_volume = 80\nidle_timeout = \"90s\"\nlog_level = \"debug\"\n")
	cfg, err := Load(file, true, env(map[string]string{"DISCORD_TOKEN": "env", "DIMUGO_ALONE_TIMEOUT": "2m", "DIMUGO_BRANDING": "false"}))
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.Token, want.DefaultVolume, want.IdleTimeout, want.AloneTimeout, want.LogLevel = "env", 80, 90*time.Second, 2*time.Minute, slog.LevelDebug
	want.Branding = false
	if cfg != want {
		t.Errorf("got  %+v\nwant %+v", cfg, want)
	}
}

func TestTokenFile(t *testing.T) {
	cfg, err := Load("missing.toml", false, env(map[string]string{"DISCORD_TOKEN_FILE": write(t, "secret\n")}))
	if err != nil || cfg.Token != "secret" {
		t.Errorf("token %q, err %v", cfg.Token, err)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name, file, want string
		env              map[string]string
	}{
		{"typo", "tokn = \"x\"", "unknown setting", nil},
		{"syntax", "token =", "reading", nil},
		{"volume", "default_volume = 151", "between 0 and 150", nil},
		{"bad variable", "", "DIMUGO_IDLE_TIMEOUT", map[string]string{"DIMUGO_IDLE_TIMEOUT": "soon"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Load(write(t, tt.file), true, env(tt.env)); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
	if _, err := Load("missing.toml", true, env(nil)); err == nil {
		t.Error("a missing required file was accepted")
	}
}

func TestExampleIsValid(t *testing.T) {
	cfg, err := Load("../../dimugo.example.toml", true, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Token = ""
	if cfg != Default() {
		t.Errorf("the example differs from the defaults: %+v", cfg)
	}
}
