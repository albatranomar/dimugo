// Package discord connects players to Discord: commands, buttons, the
// now-playing card and voice.
package discord

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/disgoorg/disgo"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	"github.com/thomas-vilte/dave-go/session"

	"github.com/albatranomar/dimugo/internal/config"
	"github.com/albatranomar/dimugo/internal/release"
	"github.com/albatranomar/dimugo/internal/source"
	"github.com/albatranomar/dimugo/internal/store"
)

// Bot is the Discord side of the music bot.
type Bot struct {
	cfg     config.Config
	src     *source.Client
	store   *store.Store
	updates *release.Checker
	log     *slog.Logger
	client  *bot.Client

	typing  typing // searches for people using /play
	icons   atomic.Pointer[icons]
	joining keyedMutex // serialises joining and leaving per server

	mu       sync.Mutex
	sessions map[snowflake.ID]*guildSession
}

// New prepares a bot. Call Run to connect.
func New(cfg config.Config, src *source.Client, data *store.Store, updates *release.Checker, log *slog.Logger) (*Bot, error) {
	b := &Bot{cfg: cfg, src: src, store: data, updates: updates, log: log, sessions: map[snowflake.ID]*guildSession{}}
	client, err := disgo.New(cfg.Token,
		bot.WithLogger(log),
		bot.WithGatewayConfigOpts(
			gateway.WithIntents(gateway.IntentGuilds, gateway.IntentGuildVoiceStates),
			gateway.WithPresenceOpts(gateway.WithListeningActivity("/play")),
		),
		bot.WithCacheConfigOpts(cache.WithCaches(cache.FlagGuilds, cache.FlagMembers, cache.FlagVoiceStates)),
		// Handlers wait for voice events, so they must not block the gateway.
		bot.WithEventManagerConfigOpts(bot.WithAsyncEventsEnabled()),
		bot.WithEventListeners(b.routes()),
		bot.WithEventListenerFunc(b.onVoiceState),
		bot.WithEventListenerFunc(b.onRoleDelete),
		bot.WithEventListenerFunc(b.onChannelDelete),
		bot.WithEventListenerFunc(func(e *events.Ready) {
			log.Info("connected to Discord", "user", e.User.Username, "servers", len(e.Guilds))
		}),
		bot.WithVoiceManagerConfigOpts(
			voice.WithDaveSessionCreateFunc(session.CreateFunc()),
			voice.WithDaveSessionLogger(log),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("creating Discord client: %w", err)
	}
	b.client = client
	return b, nil
}

// Run registers the commands, connects, and blocks until ctx is done.
func (b *Bot) Run(ctx context.Context) error {
	var guilds []snowflake.ID
	if b.cfg.GuildID != 0 {
		guilds = append(guilds, snowflake.ID(b.cfg.GuildID))
	}
	if err := handler.SyncCommands(b.client, commands, guilds); err != nil {
		return fmt.Errorf("registering commands: %w", err)
	}
	go func() {
		if err := b.uploadIcons(); err != nil {
			b.log.Warn("could not upload the button icons, so the player uses plain emojis", "err", err)
		}
	}()
	if err := b.client.OpenGateway(ctx); err != nil {
		return fmt.Errorf("connecting to Discord: %w", err)
	}
	<-ctx.Done()

	b.log.Info("shutting down")
	b.mu.Lock()
	open := make([]*guildSession, 0, len(b.sessions))
	for _, s := range b.sessions {
		open = append(open, s)
	}
	b.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range open {
		wg.Go(func() { b.leave(s) })
	}
	wg.Wait()
	closing, cancel := context.WithTimeout(context.Background(), leaveTimeout)
	defer cancel()
	b.client.Close(closing)
	return nil
}
