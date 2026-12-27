package discord

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
)

// commands are all slash commands. Each file defines its own, together with
// their routes.
var commands = slices.Concat(playCommands, playbackCommands, queueCommands, historyCommands,
	favoriteCommands, playlistCommands, settingsCommands)

func (b *Bot) routes() *handler.Mux {
	r := handler.New()
	r.Error(b.onError)
	r.Group(func(r handler.Router) {
		r.Use(b.inTextChannel)
		b.playRoutes(r)
		b.playbackRoutes(r)
		b.queueRoutes(r)
		b.historyRoutes(r)
		b.savedRoutes(r)
		b.playlistRoutes(r)
	})
	b.settingsRoutes(r) // from any channel, to undo a mistake
	return r
}

func command(name, description string, options ...discord.ApplicationCommandOption) discord.SlashCommandCreate {
	return discord.SlashCommandCreate{
		Name: name, Description: description, Options: options,
		Contexts: []discord.InteractionContextType{discord.InteractionContextTypeGuild},
	}
}

func pageVar(e *handler.ComponentEvent) (int, error) {
	page, err := strconv.Atoi(e.Vars["page"])
	if err != nil {
		return 0, fmt.Errorf("page number: %w", err)
	}
	return page, nil
}

// onError answers with an explanation only the user can see.
func (b *Bot) onError(e *handler.InteractionEvent, err error) {
	text, expected := explain(err)
	msg := b.theme().notice(text)
	if !expected {
		b.log.Error("interaction failed", "err", err)
		msg = b.theme().failedCard(text)
	}
	if err := e.CreateMessage(msg.AddFlags(discord.MessageFlagEphemeral)); err != nil {
		b.log.Warn("could not report an error to the user", "err", err)
	}
}

// lateError logs an error that happened after the interaction was answered,
// when onError can no longer answer it.
func (b *Bot) lateError(err error) error {
	if err != nil {
		b.log.Warn("could not update a response", "err", err)
	}
	return nil
}

// failure is the answer when finding or playing a song didn't work.
func (b *Bot) failure(err error) discord.MessageCreate {
	msg, expected := explain(err)
	if !expected {
		b.log.Error("command failed", "err", err)
	}
	return b.theme().failedCard(msg)
}

// userError is a message for the person who used a command.
type userError string

func (e userError) Error() string { return string(e) }

func userErrorf(format string, args ...any) error { return userError(fmt.Sprintf(format, args...)) }

// explain returns what to tell the user about err, and whether it is expected.
func explain(err error) (message string, expected bool) {
	var ue userError
	var se *source.Error
	switch {
	case errors.As(err, &ue):
		return string(ue), true
	case errors.As(err, &se):
		return se.Message, true
	case errors.Is(err, player.ErrNothingPlaying), errors.Is(err, player.ErrClosed):
		return "Nothing is playing right now.", true
	case errors.Is(err, player.ErrNoPrevious):
		return "There is no earlier song to go back to.", true
	case errors.Is(err, player.ErrNotSeekable):
		return "You can't jump around in this one.", true
	case errors.Is(err, player.ErrPosition):
		return "The queue has no such position.", true
	default:
		return "Something went wrong. The details are in the bot's log.", false
	}
}
