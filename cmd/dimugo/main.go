// Command dimugo is a self-hosted Discord music bot.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/albatranomar/dimugo/internal/config"
	"github.com/albatranomar/dimugo/internal/discord"
	"github.com/albatranomar/dimugo/internal/publicnet"
	"github.com/albatranomar/dimugo/internal/release"
	"github.com/albatranomar/dimugo/internal/source"
	"github.com/albatranomar/dimugo/internal/store"
	"github.com/albatranomar/dimugo/internal/tools"
)

// version is set by the release build.
var version = "dev"

const usage = `Usage: dimugo [-config file] [command]

Commands:
  run            connect to Discord and play music (default)
  tools install  download the latest yt-dlp and Deno into the data folder
  version        print the version
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dimugo:", err)
		keepWindowOpen()
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("dimugo", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(flags.Output(), usage) }
	path := flags.String("config", "", "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	command := fmt.Sprint(flags.Args())
	if command == "[version]" {
		fmt.Println(version)
		return nil
	}

	required := *path != ""
	if !required {
		*path = "dimugo.toml"
	}
	cfg, err := config.Load(*path, required, os.Getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	manager := &tools.Manager{
		Dir:        filepath.Join(cfg.DataDir, "bin"),
		YTDLPPath:  cfg.YTDLPPath,
		FFmpegPath: cfg.FFmpegPath,
		Log:        log,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch command {
	case "[]", "[run]":
		return serve(ctx, cfg, manager, log)
	case "[tools install]":
		fmt.Println("Downloading yt-dlp and Deno to", manager.Dir)
		return manager.Install(ctx)
	default:
		flags.Usage()
		return fmt.Errorf("unknown command %s", command)
	}
}

func serve(ctx context.Context, cfg config.Config, manager *tools.Manager, log *slog.Logger) error {
	if cfg.Token == "" {
		return errors.New("no Discord token: set token in dimugo.toml or the DISCORD_TOKEN variable")
	}
	if manager.YTDLP() == "" {
		return errors.New("yt-dlp is not installed: run \"dimugo tools install\" to download it")
	}
	if manager.JSRuntime() == "" {
		log.Warn("neither deno nor node is installed, so some YouTube songs may not play; run \"dimugo tools install\"")
	}
	if manager.FFmpeg() == "" {
		log.Warn("ffmpeg is not installed, so sites other than YouTube may not play")
	}
	log.Info("starting", "version", version, "yt-dlp", manager.YTDLP(), "ffmpeg", manager.FFmpeg(), "js", manager.JSRuntime())

	// yt-dlp and ffmpeg run on links from other people, so they get neither the
	// token nor access to the private network.
	os.Unsetenv("DISCORD_TOKEN")
	env, err := publicnet.Environment(ctx, log)
	if err != nil {
		return err
	}
	src := source.New(manager, source.Options{
		CacheDir:    filepath.Join(cfg.DataDir, "cache"),
		MaxPlaylist: cfg.MaxPlaylist,
		MaxProcs:    3,
		Env:         env,
		Log:         log,
	})
	data, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	updates := release.New(version, log)
	bot, err := discord.New(cfg, src, data, updates, log)
	if err != nil {
		return err
	}
	if cfg.YTDLPAutoUpdate && cfg.YTDLPPath == "" {
		go manager.KeepUpdated(ctx)
	}
	if cfg.UpdateCheck {
		go updates.Run(ctx)
	}
	return bot.Run(ctx)
}
