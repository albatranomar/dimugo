package discord

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
)

// Favorites belong to a person and are the same in every server. Playlists
// belong to a server, and are in playlists.go. Both are shown by savedCard.

// Paths of buttons and menus, used as their custom IDs.
const (
	idFavorite = "/player/favorite"
	idSaved    = "/saved/" // followed by the ID of a savedList and what to do
)

const favoritesID = "me"

var favoriteCommands = []discord.ApplicationCommandCreate{
	command("favorite", "Save the current song to your favorites"),
	command("favorites", "Show, play or remove your favorite songs"),
}

func (b *Bot) savedRoutes(r handler.Router) {
	r.SlashCommand("/favorite", b.onFavorite)
	r.SlashCommand("/favorites", b.onFavorites)
	r.ButtonComponent(idFavorite, b.onFavoriteButton)

	r.ButtonComponent(idSaved+"{list}/play", b.onSavedPlay)
	r.ButtonComponent(idSaved+"{list}/page/{page}", b.onSavedPage)
	r.SelectMenuComponent(idSaved+"{list}/add", b.onSavedAdd)
	r.SelectMenuComponent(idSaved+"{list}/remove/{page}", b.onSavedRemove)
}

func (b *Bot) onFavorite(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	return b.favorite(e, e.CreateMessage)
}

func (b *Bot) onFavoriteButton(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	return b.favorite(e, e.CreateMessage)
}

// favorite saves the current song for one person.
func (b *Bot) favorite(a actor, reply replyFunc) error {
	snap, err := b.snapshot(*a.GuildID())
	if err != nil {
		return err
	}
	if snap.State == player.Idle {
		return player.ErrNothingPlaying
	}
	user, song := uint64(a.User().ID), snap.Current
	added, err := b.store.AddFavorite(user, song, b.cfg.MaxPlaylist)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("Saved %s to your `/favorites`.", link(song))
	if !added {
		if !contains(b.store.Favorites(user), song) {
			return userErrorf("You already have %d favorites, which is the most. Remove some with `/favorites`.", b.cfg.MaxPlaylist)
		}
		text = fmt.Sprintf("%s is already in your `/favorites`.", link(song))
	}
	return reply(b.theme().notice(text).AddFlags(discord.MessageFlagEphemeral))
}

func contains(songs []source.Track, t source.Track) bool {
	return slices.ContainsFunc(songs, func(s source.Track) bool { return s.URL == t.URL })
}

func (b *Bot) onFavorites(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	l, err := b.savedList(e, favoritesID)
	if err != nil {
		return err
	}
	return e.CreateMessage(b.theme().savedCard(l, 0).AddFlags(discord.MessageFlagEphemeral))
}

// savedList is someone's favorites or a playlist.
type savedList struct {
	id      string
	name    string
	songs   []source.Track
	mayEdit bool // the person looking at it
}

func (b *Bot) savedList(a actor, id string) (savedList, error) {
	if id == favoritesID {
		return savedList{id, "Your favorites", b.store.Favorites(uint64(a.User().ID)), true}, nil
	}
	for _, p := range b.store.Playlists(uint64(*a.GuildID())) {
		if strconv.Itoa(p.ID) == id {
			return b.playlistFor(a, p), nil
		}
	}
	return savedList{}, errPlaylistGone
}

func (th theme) savedCard(l savedList, page int) discord.MessageCreate {
	if len(l.songs) == 0 {
		if l.id == favoritesID {
			return th.notice("You have no favorites yet. Save the current song with the heart on the player, or with `/favorite`.")
		}
		return th.notice(fmt.Sprintf("**%s** is empty. Add songs with `/playlist add`.", escape(l.name)))
	}
	start, end, page, pages := pageOf(len(l.songs), page)
	id, songs := idSaved+l.id, l.songs[start:end]
	options := songOptions(songs)
	c := discord.NewContainer(
		discord.NewTextDisplayf("### %s", escape(l.name)),
		discord.NewTextDisplay(songList(songs, start)),
		discord.NewTextDisplayf("-# %s · Page %d of %d", plural(len(l.songs), "song"), page+1, pages),
		discord.NewActionRow(discord.NewStringSelectMenu(id+"/add", "Add songs to the queue", options...).WithMaxValues(len(options))),
	).WithAccentColor(th.accent)
	if l.mayEdit {
		c = c.AddComponents(discord.NewActionRow(
			discord.NewStringSelectMenu(fmt.Sprint(id, "/remove/", page), "Remove songs from this list", options...).WithMaxValues(len(options))))
	}
	buttons := discord.NewActionRow(discord.NewPrimaryButton("Play all", id+"/play"))
	if pages > 1 {
		buttons = buttons.AddComponents(pageButtons(id+"/page/", page, pages).Components...)
	}
	return message(c.AddComponents(buttons))
}

func (b *Bot) onSavedPage(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	page, err := pageVar(e)
	if err != nil {
		return err
	}
	l, err := b.savedList(e, e.Vars["list"])
	if err != nil {
		return err
	}
	return e.UpdateMessage(edit(b.theme().savedCard(l, page)))
}

func (b *Bot) onSavedPlay(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	l, err := b.savedList(e, e.Vars["list"])
	if err != nil {
		return err
	}
	return b.playSaved(e, l)
}

// playSaved adds a whole list to the queue.
func (b *Bot) playSaved(e answerer, l savedList) error {
	if len(l.songs) == 0 {
		return userError("There are no songs in that list yet.")
	}
	// The owner may have lowered the limit since the songs were saved.
	songs := slices.Clone(l.songs[:min(len(l.songs), b.cfg.MaxPlaylist)])
	return b.playSongs(e, source.Result{Tracks: songs, Playlist: l.name})
}

func (b *Bot) onSavedAdd(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	l, err := b.savedList(e, e.Vars["list"])
	if err != nil {
		return err
	}
	chosen, err := chosenSongs(data)
	if err != nil {
		return err
	}
	return b.playChosen(e, l.songs, chosen)
}

func (b *Bot) onSavedRemove(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	page, err := pageVar(e)
	if err != nil {
		return err
	}
	l, err := b.savedList(e, e.Vars["list"])
	if err != nil {
		return err
	}
	chosen, err := chosenSongs(data)
	if err != nil {
		return err
	}
	if l.id == favoritesID {
		err = b.store.RemoveFavorites(uint64(e.User().ID), chosen)
	} else {
		err = b.removeFromPlaylist(e, l, chosen)
	}
	if err != nil {
		return err
	}
	if l, err = b.savedList(e, l.id); err != nil {
		return err
	}
	return e.UpdateMessage(edit(b.theme().savedCard(l, page)))
}

// chosenSongs returns whether a song was chosen in a menu of songOptions.
func chosenSongs(data discord.SelectMenuInteractionData) (func(source.Track) bool, error) {
	menu, ok := data.(discord.StringSelectMenuInteractionData)
	if !ok {
		return nil, errors.New("unexpected song menu data")
	}
	return func(t source.Track) bool { return slices.Contains(menu.Values, songKey(t)) }, nil
}

// playChosen queues the songs that were chosen from a list.
func (b *Bot) playChosen(e answerer, songs []source.Track, chosen func(source.Track) bool) error {
	songs = slices.DeleteFunc(slices.Clone(songs), func(t source.Track) bool { return !chosen(t) })
	if len(songs) == 0 {
		return userError("Those songs are no longer in the list.")
	}
	return b.playSongs(e, source.Result{Tracks: songs})
}

// answerer is a command, button or menu that can be answered later.
type answerer interface {
	actor
	Channel() discord.InteractionChannel
	DeferCreateMessage(ephemeral bool, opts ...rest.RequestOpt) error
	UpdateInteractionResponse(discord.MessageUpdate, ...rest.RequestOpt) (*discord.Message, error)
}

// playSongs queues songs that are already known.
func (b *Bot) playSongs(e answerer, songs source.Result) error {
	voice, err := b.playTarget(e)
	if err != nil {
		return err
	}
	if err := e.DeferCreateMessage(false); err != nil {
		return err
	}
	msg := b.play(request{*e.GuildID(), voice, e.Channel().ID(), e.User().ID, false}, known(songs))
	_, err = e.UpdateInteractionResponse(edit(msg))
	return b.lateError(err)
}
