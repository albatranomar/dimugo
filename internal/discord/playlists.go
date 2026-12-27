package discord

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
	"github.com/albatranomar/dimugo/internal/store"
)

const (
	idPlaylists     = "/playlists" // the menu to open one
	maxPlaylistName = 50
)

const errPlaylistGone = userError("That playlist no longer exists.")

var playlistCommands = []discord.ApplicationCommandCreate{
	command("playlist", "Playlists that this server saved",
		discord.ApplicationCommandOptionSubCommand{Name: "play", Description: "Add a playlist to the queue",
			Options: []discord.ApplicationCommandOption{playlistOption("Which playlist", true)}},
		discord.ApplicationCommandOptionSubCommand{Name: "show", Description: "Show the playlists, or the songs in one",
			Options: []discord.ApplicationCommandOption{playlistOption("Which playlist. Leave it out to see them all.", false)}},
		discord.ApplicationCommandOptionSubCommand{Name: "save", Description: "Save the current song and the queue as a new playlist",
			Options: []discord.ApplicationCommandOption{discord.ApplicationCommandOptionString{
				Name: "name", Description: "What to call it", Required: true, MaxLength: new(maxPlaylistName),
			}}},
		discord.ApplicationCommandOptionSubCommand{Name: "add", Description: "Add songs to a playlist",
			Options: []discord.ApplicationCommandOption{
				playlistOption("One of your playlists, or the name of a new one", true),
				discord.ApplicationCommandOptionString{
					Name: "song", Description: "A song name, or a link to a song or playlist. Leave it out for the current song.", Autocomplete: true,
				},
			}},
		discord.ApplicationCommandOptionSubCommand{Name: "delete", Description: "Delete a playlist you made, or any if you are a DJ",
			Options: []discord.ApplicationCommandOption{playlistOption("Which playlist", true)}},
	),
}

func playlistOption(description string, required bool) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionString{
		Name: "name", Description: description, Required: required, Autocomplete: true, MaxLength: new(maxPlaylistName),
	}
}

func (b *Bot) playlistRoutes(r handler.Router) {
	r.SlashCommand("/playlist/play", b.onPlaylistPlay)
	r.SlashCommand("/playlist/show", b.onPlaylistShow)
	r.SlashCommand("/playlist/save", b.onPlaylistSave)
	r.SlashCommand("/playlist/add", b.onPlaylistAdd)
	r.SlashCommand("/playlist/delete", b.onPlaylistDelete)
	for _, name := range []string{"play", "show", "add", "delete"} {
		r.Autocomplete("/playlist/"+name, b.onSuggestPlaylist)
	}
	r.SelectMenuComponent(idPlaylists, b.onPlaylistOpen)
}

// playlistFor returns a playlist as one person sees it.
func (b *Bot) playlistFor(a actor, p store.Playlist) savedList {
	return savedList{strconv.Itoa(p.ID), p.Name, p.Songs, p.Owner == uint64(a.User().ID) || b.isDJ(a)}
}

func (b *Bot) findPlaylist(a actor, name string) (p store.Playlist, ok bool) {
	all := b.store.Playlists(uint64(*a.GuildID()))
	i := slices.IndexFunc(all, func(p store.Playlist) bool { return strings.EqualFold(p.Name, strings.TrimSpace(name)) })
	if i < 0 {
		return store.Playlist{}, false
	}
	return all[i], true
}

func noPlaylist(name string) error {
	return userErrorf("There is no playlist named **%s**. See them all with `/playlist show`.", escape(clip(name, maxPlaylistName)))
}

// needOwner explains who may change a playlist.
func needOwner(p store.Playlist) error {
	return userErrorf("Only <@%d> or a DJ can change **%s**.", p.Owner, escape(p.Name))
}

func (b *Bot) onPlaylistPlay(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	p, ok := b.findPlaylist(e, data.String("name"))
	if !ok {
		return noPlaylist(data.String("name"))
	}
	return b.playSaved(e, b.playlistFor(e, p))
}

func (b *Bot) onPlaylistShow(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	name, card := data.String("name"), discord.MessageCreate{}
	if name == "" {
		card = b.theme().playlistsCard(b.store.Playlists(uint64(*e.GuildID())))
	} else if p, ok := b.findPlaylist(e, name); ok {
		card = b.theme().savedCard(b.playlistFor(e, p), 0)
	} else {
		return noPlaylist(name)
	}
	return e.CreateMessage(card.AddFlags(discord.MessageFlagEphemeral))
}

func (th theme) playlistsCard(all []store.Playlist) discord.MessageCreate {
	if len(all) == 0 {
		return th.notice("This server has no playlists yet. Save the queue as one with `/playlist save`.")
	}
	var list strings.Builder
	options := make([]discord.StringSelectMenuOption, 0, len(all))
	for _, p := range all {
		songs := plural(len(p.Songs), "song")
		fmt.Fprintf(&list, "- **%s** · %s · <@%d>\n", escape(p.Name), songs, p.Owner)
		options = append(options, discord.NewStringSelectMenuOption(p.Name, strconv.Itoa(p.ID)).WithDescription(songs))
	}
	return message(discord.NewContainer(
		discord.NewTextDisplay("### Playlists"),
		discord.NewTextDisplay(list.String()),
		discord.NewActionRow(discord.NewStringSelectMenu(idPlaylists, "Open a playlist", options...)),
	).WithAccentColor(th.accent))
}

func (b *Bot) onPlaylistOpen(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	menu, ok := data.(discord.StringSelectMenuInteractionData)
	if !ok || len(menu.Values) != 1 {
		return errors.New("unexpected playlist menu data")
	}
	l, err := b.savedList(e, menu.Values[0])
	if err != nil {
		return err
	}
	return e.UpdateMessage(edit(b.theme().savedCard(l, 0)))
}

func (b *Bot) onPlaylistSave(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	snap, err := b.snapshot(*e.GuildID())
	if err != nil {
		return err
	}
	if snap.State == player.Idle {
		return player.ErrNothingPlaying
	}
	p, err := b.createPlaylist(e, data.String("name"), append([]source.Track{snap.Current}, snap.Queue...))
	if err != nil {
		return err
	}
	text := fmt.Sprintf("Saved **%s** as **%s**. Play it with `/playlist play`.", plural(len(p.Songs), "song"), escape(p.Name))
	if len(p.Songs) == b.cfg.MaxPlaylist && len(snap.Queue) >= b.cfg.MaxPlaylist {
		text += "\n-# A playlist can't have more songs than that, so the rest of the queue is not in it."
	}
	return e.CreateMessage(b.theme().notice(text))
}

func (b *Bot) createPlaylist(a actor, name string, songs []source.Track) (store.Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxPlaylistName {
		return store.Playlist{}, userErrorf("Give the playlist a name of up to %d characters.", maxPlaylistName)
	}
	p, err := b.store.CreatePlaylist(uint64(*a.GuildID()), name, uint64(a.User().ID), songs, b.cfg.MaxPlaylist)
	switch {
	case errors.Is(err, store.ErrNameTaken):
		return p, userErrorf("There already is a playlist named **%s**. Choose another name.", escape(name))
	case errors.Is(err, store.ErrTooManyPlaylists):
		return p, userErrorf("This server already has %d playlists, which is the most. Delete one with `/playlist delete`.", store.MaxPlaylists)
	}
	return p, err
}

func (b *Bot) onPlaylistAdd(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	name, input := data.String("name"), data.String("song")
	if p, ok := b.findPlaylist(e, name); ok && !b.playlistFor(e, p).mayEdit {
		return needOwner(p)
	}
	if input == "" {
		snap, err := b.snapshot(*e.GuildID())
		if err != nil {
			return err
		}
		if snap.State == player.Idle {
			return player.ErrNothingPlaying
		}
		text, err := b.addToPlaylist(e, name, []source.Track{snap.Current})
		if err != nil {
			return err
		}
		return e.CreateMessage(b.theme().notice(text))
	}

	if err := e.CreateMessage(b.theme().searchingCard(lookingFor(input))); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	var text string
	res, err := b.src.Lookup(ctx, input)
	if err == nil {
		text, err = b.addToPlaylist(e, name, res.Tracks)
	}
	msg := b.theme().notice(text)
	if err != nil {
		msg = b.failure(err)
	}
	_, err = e.UpdateInteractionResponse(edit(msg))
	return b.lateError(err)
}

// addToPlaylist adds songs to a playlist, which it creates if needed, and
// returns what to answer.
func (b *Bot) addToPlaylist(a actor, name string, songs []source.Track) (string, error) {
	p, ok := b.findPlaylist(a, name)
	if !ok {
		p, err := b.createPlaylist(a, name, songs)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Created **%s** with %s.", escape(p.Name), songsAdded(songs, len(p.Songs))), nil
	}
	added, err := b.store.AddToPlaylist(uint64(*a.GuildID()), p.ID, songs, b.cfg.MaxPlaylist)
	switch {
	case errors.Is(err, store.ErrNoPlaylist):
		return "", errPlaylistGone
	case err != nil:
		return "", err
	case added > 0:
		return fmt.Sprintf("Added %s to **%s**.", songsAdded(songs, added), escape(p.Name)), nil
	case slices.ContainsFunc(songs, func(t source.Track) bool { return !contains(p.Songs, t) }):
		return "", userErrorf("**%s** is full. A playlist can have up to %s.", escape(p.Name), plural(b.cfg.MaxPlaylist, "song"))
	default:
		return fmt.Sprintf("**%s** already has that.", escape(p.Name)), nil
	}
}

func songsAdded(songs []source.Track, added int) string {
	if len(songs) == 1 {
		return link(songs[0])
	}
	return fmt.Sprintf("**%s**", plural(added, "song"))
}

func (b *Bot) removeFromPlaylist(a actor, l savedList, match func(source.Track) bool) error {
	if !l.mayEdit { // no longer a DJ since the list was shown
		return userErrorf("Only a DJ or the person who made **%s** can change it.", escape(l.name))
	}
	id, err := strconv.Atoi(l.id)
	if err != nil {
		return err
	}
	return b.store.RemoveFromPlaylist(uint64(*a.GuildID()), id, match)
}

func (b *Bot) onPlaylistDelete(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	p, ok := b.findPlaylist(e, data.String("name"))
	if !ok {
		return noPlaylist(data.String("name"))
	}
	if !b.playlistFor(e, p).mayEdit {
		return needOwner(p)
	}
	if err := b.store.DeletePlaylist(uint64(*e.GuildID()), p.ID); errors.Is(err, store.ErrNoPlaylist) {
		return errPlaylistGone
	} else if err != nil {
		return err
	}
	return e.CreateMessage(b.theme().notice(fmt.Sprintf("Deleted **%s**, which had %s.", escape(p.Name), plural(len(p.Songs), "song"))))
}

// onSuggestPlaylist offers playlists by name. To change one, it offers only
// those that the person may change.
func (b *Bot) onSuggestPlaylist(e *handler.AutocompleteEvent) error {
	if e.Data.Focused().Name == "song" {
		return b.onSuggest(e)
	}
	changing := strings.HasSuffix(e.Data.CommandPath(), "/add") || strings.HasSuffix(e.Data.CommandPath(), "/delete")
	input := strings.ToLower(strings.TrimSpace(e.Data.String("name")))
	choices := []discord.AutocompleteChoice{}
	for _, p := range b.store.Playlists(uint64(*e.GuildID())) {
		if strings.Contains(strings.ToLower(p.Name), input) && (!changing || b.playlistFor(e, p).mayEdit) {
			choices = append(choices, discord.AutocompleteChoiceString{Name: p.Name, Value: p.Name})
		}
	}
	return b.lateError(e.AutocompleteResult(choices))
}
