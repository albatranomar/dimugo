package discord

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
)

const allMySongs = "all" // value of the /remove suggestion

// Paths of buttons and menus, used as their custom IDs.
const (
	idQueuePage = "/queue/" // followed by the page number
	idShowQueue = "/player/queue"
	idShuffle   = "/player/shuffle"
)

var queueCommands = []discord.ApplicationCommandCreate{
	command("queue", "Show what is coming up"),
	command("remove", "Take songs out of the queue", queuedOption(false), discord.ApplicationCommandOptionUser{
		Name: "user", Description: "Remove everything this person added (DJ only)",
	}),
	command("move", "Move a song within the queue", queuedOption(true), discord.ApplicationCommandOptionInt{
		Name: "to", Description: "Its new position", Required: true, MinValue: new(1),
	}),
	command("skipto", "Skip ahead to a song in the queue", queuedOption(true)),
	command("shuffle", "Shuffle your songs, or the whole queue if you are a DJ"),
}

func (b *Bot) queueRoutes(r handler.Router) {
	r.SlashCommand("/queue", b.onQueue)
	r.SlashCommand("/remove", b.onRemove)
	r.SlashCommand("/move", b.onMove)
	r.SlashCommand("/skipto", b.onSkipTo)
	r.SlashCommand("/shuffle", b.onShuffle)

	r.Autocomplete("/remove", b.onSuggestQueued)
	r.Autocomplete("/move", b.onSuggestQueued)
	r.Autocomplete("/skipto", b.onSuggestQueued)
	r.ButtonComponent(idQueuePage+"{page}", b.onQueuePage)
	r.ButtonComponent(idShowQueue, func(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
		return b.showQueue(*e.GuildID(), e.CreateMessage)
	})
	r.ButtonComponent(idShuffle, b.onShuffleButton)
}

func queuedOption(required bool) discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionString{
		Name: "song", Description: "A song in the queue, or its position", Required: required, Autocomplete: true,
	}
}

func (b *Bot) onQueue(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	return b.showQueue(*e.GuildID(), e.CreateMessage)
}

func (b *Bot) onQueuePage(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	page, err := pageVar(e)
	if err != nil {
		return err
	}
	snap, err := b.snapshot(*e.GuildID())
	if err != nil {
		return err
	}
	return e.UpdateMessage(edit(b.theme().queueCard(snap, page)))
}

func (b *Bot) showQueue(guild snowflake.ID, reply replyFunc) error {
	snap, err := b.snapshot(guild)
	if err != nil {
		return err
	}
	return reply(b.theme().queueCard(snap, 0).AddFlags(discord.MessageFlagEphemeral))
}

func (th theme) queueCard(s player.Snapshot, page int) discord.MessageCreate {
	if len(s.Queue) == 0 {
		return message(discord.NewContainer(
			discord.NewTextDisplay("The queue is empty. Add a song with `/play`."),
			discord.NewActionRow(historyButton()),
		).WithAccentColor(th.accent))
	}
	start, end, page, pages := pageOf(len(s.Queue), page)
	var total time.Duration
	for _, t := range s.Queue {
		total += t.Duration
	}
	c := discord.NewContainer(
		discord.NewTextDisplay("### Up next"),
		discord.NewTextDisplay(songList(s.Queue[start:end], start)),
		discord.NewTextDisplayf("-# %s · %s · Page %d of %d", plural(len(s.Queue), "song"), clock(total), page+1, pages),
	).WithAccentColor(th.accent)
	buttons := discord.NewActionRow(historyButton())
	if pages > 1 {
		buttons = pageButtons(idQueuePage, page, pages).AddComponents(historyButton())
	}
	return message(c.AddComponents(buttons))
}

func (b *Bot) onRemove(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	s, err := b.controlled(e)
	if err != nil {
		return err
	}
	song, me := data.String("song"), uint64(e.User().ID)
	if user, ok := data.OptUser("user"); ok || song == allMySongs {
		whose := "your songs"
		if ok && uint64(user.ID) != me {
			if !b.isDJ(e) {
				return b.needDJ(s.guild)
			}
			me, whose = uint64(user.ID), fmt.Sprintf("the songs from <@%d>", user.ID)
		}
		n, err := s.player.RemoveBy(me)
		if err != nil {
			return err
		}
		if n == 0 {
			return userErrorf("The queue has none of %s.", whose)
		}
		return e.CreateMessage(b.theme().notice(fmt.Sprintf("Removed %s: %s.", whose, plural(n, "song"))))
	}
	if song == "" {
		return userError("Choose a song, or a user whose songs to remove.")
	}
	position, err := queuePosition(s, song)
	if err != nil {
		return err
	}
	if b.isDJ(e) {
		me = 0 // may remove anything
	}
	t, removed, err := s.player.Remove(position, me)
	if err != nil {
		return err
	}
	if !removed {
		return userErrorf("Only a DJ or <@%d> can remove %s.", t.Requester, link(t))
	}
	return e.CreateMessage(b.theme().notice("Removed " + link(t) + "."))
}

func (b *Bot) onMove(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	s, err := b.controlledByDJ(e)
	if err != nil {
		return err
	}
	from, err := queuePosition(s, data.String("song"))
	if err != nil {
		return err
	}
	to := data.Int("to")
	t, err := s.player.Move(from, to)
	if err != nil {
		return err
	}
	return e.CreateMessage(b.theme().notice(fmt.Sprintf("Moved %s to position %d.", link(t), to)))
}

func (b *Bot) onSkipTo(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	s, err := b.controlledByDJ(e)
	if err != nil {
		return err
	}
	position, err := queuePosition(s, data.String("song"))
	if err != nil {
		return err
	}
	t, err := s.player.SkipTo(position)
	if err != nil {
		return err
	}
	return e.CreateMessage(b.theme().notice("Skipped to " + link(t) + "."))
}

func queuePosition(s *guildSession, value string) (int, error) {
	snap, err := s.player.Snapshot()
	if err != nil {
		return 0, err
	}
	return findQueued(snap.Queue, value)
}

// queuedValue identifies a song in the queue, even if it moves.
func queuedValue(position int, t source.Track) string {
	if v := fmt.Sprintf("%d %s", position, t.URL); len(v) <= maxChoice {
		return v
	}
	return strconv.Itoa(position)
}

// findQueued returns the position of a song given as a queuedValue, or as
// just a number.
func findQueued(queue []source.Track, value string) (int, error) {
	number, url, picked := strings.Cut(strings.TrimSpace(value), " ")
	position, err := strconv.Atoi(number)
	if err != nil {
		return 0, userError("Pick a song from the list, or give its position in the queue.")
	}
	if inQueue := position >= 1 && position <= len(queue); inQueue && (!picked || queue[position-1].URL == url) {
		return position, nil
	}
	if picked {
		if i := slices.IndexFunc(queue, func(t source.Track) bool { return t.URL == url }); i >= 0 {
			return i + 1, nil
		}
		return 0, userError("That song is no longer in the queue.")
	}
	return 0, player.ErrPosition
}

func (b *Bot) onShuffle(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	text, err := b.shuffle(e)
	if err != nil {
		return err
	}
	return e.CreateMessage(b.theme().notice(text))
}

func (b *Bot) onShuffleButton(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	text, err := b.shuffle(e)
	if err != nil {
		return err
	}
	return e.CreateMessage(b.theme().notice(text).AddFlags(discord.MessageFlagEphemeral))
}

// shuffle mixes the whole queue for DJs and only their own songs for others.
func (b *Bot) shuffle(a actor) (string, error) {
	s, err := b.controlled(a)
	if err != nil {
		return "", err
	}
	whose, requester := "the queue", uint64(0)
	if !b.isDJ(a) {
		whose, requester = "your songs", uint64(a.User().ID)
	}
	n, err := s.player.Shuffle(requester)
	if err != nil {
		return "", err
	}
	if n < 2 {
		return "", userError("There aren't enough songs to shuffle.")
	}
	return fmt.Sprintf("Shuffled %s: %s.", whose, plural(n, "song")), nil
}
