package discord

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
)

const (
	searchResults = 5
	lookupTimeout = time.Minute
)

// Paths of buttons and menus, used as their custom IDs.
const (
	idSearch   = "/search/pick"
	idPlaylist = "/playlist/" // followed by the playlist and the video
)

var playCommands = []discord.ApplicationCommandCreate{
	command("play", "Play a song, or add it to the queue", discord.ApplicationCommandOptionString{
		Name: "song", Description: "A song name or a link. Leave it out to resume.", Autocomplete: true,
	}),
	command("playnext", "Put a song at the front of the queue", discord.ApplicationCommandOptionString{
		Name: "song", Description: "A song name or a link", Required: true, Autocomplete: true,
	}),
	command("search", "Search and pick a result", discord.ApplicationCommandOptionString{
		Name: "query", Description: "What to search for", Required: true,
	}, discord.ApplicationCommandOptionString{
		Name: "site", Description: "Where to search, YouTube if left out",
		Choices: []discord.ApplicationCommandOptionChoiceString{
			{Name: "YouTube", Value: source.YouTube},
			{Name: "SoundCloud", Value: source.SoundCloud},
			{Name: "Bilibili", Value: source.Bilibili},
		},
	}),
}

func (b *Bot) playRoutes(r handler.Router) {
	r.SlashCommand("/play", b.onPlay)
	r.SlashCommand("/playnext", b.onPlayNext)
	r.SlashCommand("/search", b.onSearch)

	r.Autocomplete("/play", b.onSuggest)
	r.Autocomplete("/playnext", b.onSuggest)
	r.SelectMenuComponent(idSearch, b.onSearchPick)
	r.ButtonComponent(idPlaylist+"{list}/{video}", b.onPlaylist)
}

func (b *Bot) onPlay(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	if data.String("song") == "" {
		return b.resume(e)
	}
	return b.answerPlay(e, data.String("song"), false)
}

func (b *Bot) onPlayNext(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	if !b.isDJ(e) {
		return b.needDJ(*e.GuildID())
	}
	return b.answerPlay(e, data.String("song"), true)
}

// resume handles /play without a song.
func (b *Bot) resume(e *handler.CommandEvent) error {
	snap, err := b.snapshot(*e.GuildID())
	if err != nil || snap.State != player.Paused {
		return userError("Tell me what to play, like `/play song: never gonna give you up`.")
	}
	s, err := b.controlledByDJ(e)
	if err != nil {
		return err
	}
	if _, err := s.player.TogglePause(); err != nil {
		return err
	}
	return e.CreateMessage(b.theme().notice("Resumed " + link(snap.Current) + "."))
}

func (b *Bot) answerPlay(e *handler.CommandEvent, input string, next bool) error {
	voice, err := b.playTarget(e)
	if err != nil {
		return err
	}
	if err := e.CreateMessage(b.theme().searchingCard(lookingFor(input))); err != nil {
		return err
	}
	msg := b.play(request{*e.GuildID(), voice, e.Channel().ID(), e.User().ID, next}, b.lookup(input))
	_, err = e.UpdateInteractionResponse(edit(msg))
	return b.lateError(err)
}

func (b *Bot) onSearch(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	if _, err := b.playTarget(e); err != nil {
		return err
	}
	query := data.String("query")
	busy := b.theme().searchingCard(lookingFor(query))
	if err := e.CreateMessage(busy.AddFlags(discord.MessageFlagEphemeral)); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	input := query
	if site := data.String("site"); site != "" {
		input = site + ":" + query
	}
	tracks, err := b.src.Search(ctx, input, searchResults)
	var msg discord.MessageCreate
	if err != nil {
		msg = b.failure(err)
	} else {
		msg = b.theme().searchCard(query, tracks)
	}
	_, err = e.UpdateInteractionResponse(edit(msg))
	return b.lateError(err)
}

func (th theme) searchCard(query string, tracks []source.Track) discord.MessageCreate {
	// The menu's values must be links, as they are looked up again.
	tracks = slices.DeleteFunc(slices.Clone(tracks), func(t source.Track) bool { return songKey(t) != t.URL })
	options := songOptions(tracks)
	if len(options) == 0 {
		return th.failedCard("I couldn't find anything for that search.")
	}
	return message(discord.NewContainer(
		discord.NewTextDisplayf("Results for **%s**", escape(clip(query, 100))),
		discord.NewActionRow(discord.NewStringSelectMenu(idSearch, "Pick a song", options...)),
	).WithAccentColor(th.accent))
}

func (b *Bot) onSearchPick(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	menu, ok := data.(discord.StringSelectMenuInteractionData)
	if !ok || len(menu.Values) != 1 {
		return errors.New("unexpected search menu data")
	}
	return b.replaceWithPlay(e, "Adding…", b.lookup(menu.Values[0]))
}

// onPlaylist adds the rest of a playlist after a video from it was added.
func (b *Bot) onPlaylist(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	return b.replaceWithPlay(e, "Adding the playlist…", func(ctx context.Context) (source.Result, error) {
		return b.src.RestOfPlaylist(ctx, e.Vars["video"], e.Vars["list"])
	})
}

// replaceWithPlay turns the message with the button or menu into the answer.
func (b *Bot) replaceWithPlay(e *handler.ComponentEvent, busy string, find finder) error {
	voice, err := b.playTarget(e)
	if err != nil {
		return err
	}
	if err := e.UpdateMessage(edit(b.theme().searchingCard(busy))); err != nil {
		return err
	}
	msg := b.play(request{*e.GuildID(), voice, e.Channel().ID(), e.User().ID, false}, find)
	_, err = e.UpdateInteractionResponse(edit(msg))
	return b.lateError(err)
}

// request says where to play something, and for whom.
type request struct {
	guild, voice, text, user snowflake.ID
	next                     bool // at the front of the queue
}

// finder finds the songs to play.
type finder func(context.Context) (source.Result, error)

func (b *Bot) lookup(input string) finder {
	return func(ctx context.Context) (source.Result, error) { return b.src.Lookup(ctx, input) }
}

// known is a finder for songs that need no lookup.
func known(res source.Result) finder {
	return func(context.Context) (source.Result, error) { return res, nil }
}

// play finds songs while joining the voice channel, queues them, and returns
// the message to answer with.
func (b *Bot) play(r request, find finder) discord.MessageCreate {
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()

	type found struct {
		res source.Result
		err error
	}
	lookup := make(chan found, 1)
	go func() {
		res, err := find(ctx)
		lookup <- found{res, err}
	}()

	s, created, err := b.join(ctx, r.guild, r.voice, r.text)
	if err != nil {
		return b.failure(err)
	}
	f := <-lookup
	if f.err != nil {
		if snap, err := s.player.Snapshot(); created && err == nil && snap.State == player.Idle {
			b.leave(s)
		}
		return b.failure(f.err)
	}
	for i := range f.res.Tracks {
		f.res.Tracks[i].Requester = uint64(r.user)
	}
	enqueue := s.player.Enqueue
	if r.next {
		enqueue = s.player.EnqueueNext
	}
	position, err := enqueue(f.res.Tracks...)
	if err != nil {
		return b.failure(err)
	}
	return b.theme().addedCard(f.res, position)
}

func (th theme) addedCard(res source.Result, position int) discord.MessageCreate {
	face := th.inline(moodAdded, "")
	if res.Playlist != "" {
		return th.notice(face + fmt.Sprintf("Added **%s** from **%s**.", plural(len(res.Tracks), "song"), escape(clip(res.Playlist, 100))))
	}
	if n := len(res.Tracks); n > 1 {
		return th.notice(face + fmt.Sprintf("Added **%d songs**.", n))
	}
	text := "Playing " + link(res.Tracks[0]) + "."
	if position > 0 {
		text = fmt.Sprintf("Added %s at position %d in the queue.", link(res.Tracks[0]), position)
	}
	id := idPlaylist + res.ListID + "/" + res.VideoID
	if res.ListID == "" || len(id) > 100 {
		return th.notice(face + text)
	}
	return message(discord.NewContainer(
		discord.NewTextDisplay(face+text+"\n-# This link is also part of a playlist."),
		discord.NewActionRow(discord.NewPrimaryButton("Add the rest of the playlist", id)),
	).WithAccentColor(th.accent))
}
