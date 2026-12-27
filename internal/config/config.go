// Package config loads the bot's settings from a file and the environment.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config holds all settings. Environment variables override the file.
type Config struct {
	Token           string        `toml:"token"`
	DataDir         string        `toml:"data_dir"`
	LogLevel        slog.Level    `toml:"log_level"`
	GuildID         uint64        `toml:"guild_id"`
	DefaultVolume   int           `toml:"default_volume"`
	MaxPlaylist     int           `toml:"max_playlist"`
	Branding        bool          `toml:"branding"`
	IdleTimeout     time.Duration `toml:"idle_timeout"`
	AloneTimeout    time.Duration `toml:"alone_timeout"`
	YTDLPPath       string        `toml:"ytdlp_path"`
	YTDLPAutoUpdate bool          `toml:"ytdlp_auto_update"`
	FFmpegPath      string        `toml:"ffmpeg_path"`
	UpdateCheck     bool          `toml:"update_check"`
}

// Default returns the settings used when nothing is configured.
func Default() Config {
	return Config{
		DataDir:         "data",
		LogLevel:        slog.LevelInfo,
		DefaultVolume:   100,
		MaxPlaylist:     200,
		Branding:        true,
		IdleTimeout:     5 * time.Minute,
		AloneTimeout:    time.Minute,
		YTDLPAutoUpdate: true,
		UpdateCheck:     true,
	}
}

// Load reads the file at path, which may be missing unless required, and then
// the environment.
func Load(path string, required bool, getenv func(string) string) (Config, error) {
	cfg := Default()
	meta, err := toml.DecodeFile(path, &cfg)
	switch {
	case errors.Is(err, fs.ErrNotExist) && !required:
	case err != nil:
		return cfg, fmt.Errorf("reading %s: %w", path, err)
	default:
		if unknown := meta.Undecoded(); len(unknown) > 0 {
			return cfg, fmt.Errorf("%s: unknown setting %q", path, unknown[0].String())
		}
	}
	if err := cfg.fromEnv(getenv); err != nil {
		return cfg, err
	}
	return cfg, cfg.validate()
}

func (c *Config) fromEnv(getenv func(string) string) error {
	var errs []error
	set := func(name string, parse func(string) error) {
		if v := getenv(name); v != "" {
			if err := parse(v); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
			}
		}
	}
	str := func(dst *string) func(string) error {
		return func(v string) error { *dst = v; return nil }
	}
	num := func(dst *int) func(string) error {
		return func(v string) (err error) { *dst, err = strconv.Atoi(v); return err }
	}
	flag := func(dst *bool) func(string) error {
		return func(v string) (err error) { *dst, err = strconv.ParseBool(v); return err }
	}
	dur := func(dst *time.Duration) func(string) error {
		return func(v string) (err error) { *dst, err = time.ParseDuration(v); return err }
	}

	set("DISCORD_TOKEN_FILE", func(v string) error {
		b, err := os.ReadFile(v)
		c.Token = strings.TrimSpace(string(b))
		return err
	})
	set("DISCORD_TOKEN", str(&c.Token))
	set("DIMUGO_DATA_DIR", str(&c.DataDir))
	set("DIMUGO_LOG_LEVEL", func(v string) error { return c.LogLevel.UnmarshalText([]byte(v)) })
	set("DIMUGO_GUILD_ID", func(v string) (err error) { c.GuildID, err = strconv.ParseUint(v, 10, 64); return err })
	set("DIMUGO_DEFAULT_VOLUME", num(&c.DefaultVolume))
	set("DIMUGO_MAX_PLAYLIST", num(&c.MaxPlaylist))
	set("DIMUGO_BRANDING", flag(&c.Branding))
	set("DIMUGO_IDLE_TIMEOUT", dur(&c.IdleTimeout))
	set("DIMUGO_ALONE_TIMEOUT", dur(&c.AloneTimeout))
	set("DIMUGO_YTDLP_PATH", str(&c.YTDLPPath))
	set("DIMUGO_YTDLP_AUTO_UPDATE", flag(&c.YTDLPAutoUpdate))
	set("DIMUGO_FFMPEG_PATH", str(&c.FFmpegPath))
	set("DIMUGO_UPDATE_CHECK", flag(&c.UpdateCheck))
	return errors.Join(errs...)
}

func (c *Config) validate() error {
	var errs []error
	if c.DefaultVolume < 0 || c.DefaultVolume > 150 {
		errs = append(errs, errors.New("default_volume must be between 0 and 150"))
	}
	if c.MaxPlaylist < 1 {
		errs = append(errs, errors.New("max_playlist must be at least 1"))
	}
	if c.IdleTimeout < 0 || c.AloneTimeout < 0 {
		errs = append(errs, errors.New("idle_timeout and alone_timeout must not be negative"))
	}
	if c.DataDir == "" {
		errs = append(errs, errors.New("data_dir must not be empty"))
	}
	return errors.Join(errs...)
}
