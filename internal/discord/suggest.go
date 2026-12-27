package discord

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/source"
)

const (
	maxSuggestions = 10
	maxChoices     = 25  // Discord's limit for a list of choices
	maxChoice      = 100 // Discord's limit for the name and value of a choice

	// Discord drops suggestions that take more than 3 seconds.
	suggestDeadline = 2500 * time.Millisecond
	// Wait this long for the next keystroke before searching.
	suggestPause = 200 * time.Millisecond
)

// onSuggest offers songs while someone types the song option of /play.
func (b *Bot) onSuggest(e *handler.AutocompleteEvent) error {
	ctx, done := b.typing.start(e.User().ID)
	defer done()

	choices := b.suggest(ctx, strings.TrimSpace(e.Data.String("song")))
	if context.Cause(ctx) == errTypedMore {
		return nil // Discord is already waiting for the newer answer
	}
	return b.lateError(e.AutocompleteResult(choices))
}

func (b *Bot) suggest(ctx context.Context, input string) []discord.AutocompleteChoice {
	if input == "" {
		return []discord.AutocompleteChoice{}
	}
	if input = source.Normalize(input); source.IsURL(input) {
		return linkChoice(input)
	}
	select {
	case <-time.After(suggestPause):
	case <-ctx.Done():
		return nil
	}
	tracks, err := b.src.Suggest(ctx, input, maxSuggestions)
	if err != nil && ctx.Err() == nil {
		b.log.Warn("could not suggest songs", "err", err)
	}
	return songChoices(tracks)
}

// onSuggestQueued offers songs from the queue. /remove offers only those the
// user may remove.
func (b *Bot) onSuggestQueued(e *handler.AutocompleteEvent) error {
	choices := []discord.AutocompleteChoice{}
	if snap, err := b.snapshot(*e.GuildID()); err == nil {
		var owner uint64
		removing := e.Data.CommandName == "remove"
		if removing && !b.isDJ(e) {
			owner = uint64(e.User().ID)
		}
		choices = queuedChoices(snap.Queue, strings.TrimSpace(e.Data.String("song")), owner)
		mine := func(t source.Track) bool { return t.Requester == uint64(e.User().ID) }
		if removing && len(choices) < maxChoices && slices.ContainsFunc(snap.Queue, mine) {
			choices = append(choices, discord.AutocompleteChoiceString{Name: "All my songs", Value: allMySongs})
		}
	}
	return b.lateError(e.AutocompleteResult(choices))
}

// queuedChoices offers the songs that match input by position or title, and
// that owner asked for unless owner is 0.
func queuedChoices(queue []source.Track, input string, owner uint64) []discord.AutocompleteChoice {
	choices := []discord.AutocompleteChoice{}
	input = strings.ToLower(input)
	for i, t := range queue {
		position := strconv.Itoa(i + 1)
		if owner != 0 && t.Requester != owner ||
			!strings.HasPrefix(position, input) && !strings.Contains(strings.ToLower(t.Title+" "+t.Artist), input) {
			continue
		}
		details := " · " + length(t)
		choices = append(choices, discord.AutocompleteChoiceString{
			Name:  clip(position+". "+t.Title, maxChoice-len([]rune(details))) + details,
			Value: queuedValue(i+1, t),
		})
		if len(choices) == maxChoices-1 { // leaves room for "All my songs"
			break
		}
	}
	return choices
}

// linkChoice offers a link as it is. Without a choice Discord still accepts it.
func linkChoice(link string) []discord.AutocompleteChoice {
	if len(link) > maxChoice {
		return []discord.AutocompleteChoice{}
	}
	return []discord.AutocompleteChoice{discord.AutocompleteChoiceString{Name: link, Value: link}}
}

func songChoices(tracks []source.Track) []discord.AutocompleteChoice {
	choices := make([]discord.AutocompleteChoice, 0, len(tracks))
	for _, t := range tracks {
		if len(t.URL) > maxChoice {
			continue
		}
		details := " · " + length(t)
		if t.Artist != "" {
			details = " · " + clip(t.Artist, 30) + details
		}
		choices = append(choices, discord.AutocompleteChoiceString{
			Name:  clip(t.Title, maxChoice-len([]rune(details))) + details,
			Value: t.URL,
		})
	}
	return choices
}

// typing tracks one search per person, so each keystroke replaces the search
// for the previous one.
type typing struct {
	mu      sync.Mutex
	current map[snowflake.ID]*search
}

type search struct{ cancel context.CancelCauseFunc }

const errTypedMore = userError("a newer search replaced this one")

// start cancels the user's previous search and returns a context for a new
// one. The caller must call done when finished.
func (t *typing) start(user snowflake.ID) (ctx context.Context, done func()) {
	timeout, stop := context.WithTimeout(context.Background(), suggestDeadline)
	ctx, cancel := context.WithCancelCause(timeout)
	s := &search{cancel}

	t.mu.Lock()
	defer t.mu.Unlock()
	if old := t.current[user]; old != nil {
		old.cancel(errTypedMore)
	}
	if t.current == nil {
		t.current = map[snowflake.ID]*search{}
	}
	t.current[user] = s
	return ctx, func() {
		cancel(nil)
		stop()
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.current[user] == s {
			delete(t.current, user)
		}
	}
}
