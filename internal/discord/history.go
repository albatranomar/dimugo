package discord

import (
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/source"
)

// Paths of buttons and menus, used as their custom IDs.
const (
	idHistoryPage = "/history/page/" // followed by the page number
	idShowHistory = "/player/history"
	idHistoryAdd  = "/history/add"
)

var historyCommands = []discord.ApplicationCommandCreate{
	command("history", "Show what was played, and play it again"),
}

func (b *Bot) historyRoutes(r handler.Router) {
	r.SlashCommand("/history", b.onHistory)
	r.ButtonComponent(idShowHistory, func(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
		return b.showHistory(*e.GuildID(), e.CreateMessage)
	})

	r.ButtonComponent(idHistoryPage+"{page}", b.onHistoryPage)
	r.SelectMenuComponent(idHistoryAdd, b.onHistoryAdd)
}

// historyButton is for other cards.
func historyButton() discord.ButtonComponent {
	return discord.NewSecondaryButton("Played before", idShowHistory)
}

func (b *Bot) onHistory(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	return b.showHistory(*e.GuildID(), e.CreateMessage)
}

func (b *Bot) showHistory(guild snowflake.ID, reply replyFunc) error {
	return reply(b.theme().historyCard(b.store.History(uint64(guild)), 0).AddFlags(discord.MessageFlagEphemeral))
}

func (b *Bot) onHistoryPage(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	page, err := pageVar(e)
	if err != nil {
		return err
	}
	return e.UpdateMessage(edit(b.theme().historyCard(b.store.History(uint64(*e.GuildID())), page)))
}

func (th theme) historyCard(history []source.Track, page int) discord.MessageCreate {
	if len(history) == 0 {
		return th.notice("Nothing has been played yet.")
	}
	start, end, page, pages := pageOf(len(history), page)
	c := discord.NewContainer(
		discord.NewTextDisplay("### Played before"),
		discord.NewTextDisplay(songList(history[start:end], start)),
	).WithAccentColor(th.accent)
	if options := songOptions(history[start:end]); len(options) > 0 {
		menu := discord.NewStringSelectMenu(idHistoryAdd, "Add songs to the queue", options...).WithMaxValues(len(options))
		c = c.AddComponents(discord.NewActionRow(menu))
	}
	if pages > 1 {
		c = c.AddComponents(pageButtons(idHistoryPage, page, pages))
	}
	return message(c)
}

// onHistoryAdd queues songs picked from the history.
func (b *Bot) onHistoryAdd(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	chosen, err := chosenSongs(data)
	if err != nil {
		return err
	}
	return b.playChosen(e, b.store.History(uint64(*e.GuildID())), chosen)
}
