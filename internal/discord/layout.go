package discord

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"

	"github.com/albatranomar/dimugo/internal/store"
)

// Paths of buttons and menus, used as their custom IDs.
const (
	idLayout       = "/settings/layout/show"    // the router also matches longer paths
	idLayoutPick   = "/settings/layout/pick/"   // followed by the button's name
	idLayoutMove   = "/settings/layout/move/"   // followed by its name and a direction
	idLayoutRemove = "/settings/layout/remove/" // followed by its name
	idLayoutAdd    = "/settings/layout/add"
	idLayoutReset  = "/settings/layout/reset"
	idLayoutSeek   = "/settings/layout/seek"
)

func (b *Bot) layoutRoutes(r handler.Router) {
	r.ButtonComponent(idLayout, b.onLayout)
	r.ButtonComponent(idLayoutPick+"{name}", b.onLayout)
	r.ButtonComponent(idLayoutMove+"{name}/{direction}", b.onMoveButton)
	r.ButtonComponent(idLayoutRemove+"{name}", b.onRemoveButton)
	r.SelectMenuComponent(idLayoutAdd, b.onAddButton)
	r.ButtonComponent(idLayoutReset, b.onResetLayout)
	r.SelectMenuComponent(idLayoutSeek, b.onSetSeek)
}

// onLayout opens the editor, or selects a button in it.
func (b *Bot) onLayout(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	if err := needManager(e); err != nil {
		return err
	}
	return e.UpdateMessage(edit(b.theme().layoutCard(b.settings(*e.GuildID()), e.Vars["name"])))
}

// changeLayout saves a change and shows the editor with a button selected.
func (b *Bot) changeLayout(e *handler.ComponentEvent, selected string, change func(layout) layout) error {
	settings, err := b.saveSettings(e, func(s *store.Settings) {
		s.Buttons = change(layoutOf(*s))
		if defaultLayout.equal(s.Buttons) {
			s.Buttons = nil
		}
	})
	if err != nil {
		return err
	}
	return e.UpdateMessage(edit(b.theme().layoutCard(settings, selected)))
}

func (b *Bot) onMoveButton(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	name := e.Vars["name"]
	return b.changeLayout(e, name, func(l layout) layout { return l.move(name, e.Vars["direction"]) })
}

func (b *Bot) onRemoveButton(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	return b.changeLayout(e, "", func(l layout) layout {
		if less := l.remove(e.Vars["name"]); len(less) > 0 {
			return less
		}
		return l // the last button stays; /settings can hide them all
	})
}

func (b *Bot) onAddButton(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	menu, ok := data.(discord.StringSelectMenuInteractionData)
	if !ok || len(menu.Values) != 1 {
		return errors.New("unexpected button menu data")
	}
	name := menu.Values[0]
	if _, ok := findButton(name); !ok {
		return fmt.Errorf("unknown player button %q", name)
	}
	return b.changeLayout(e, name, func(l layout) layout { return l.add(name) })
}

func (b *Bot) onResetLayout(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	return b.changeLayout(e, "", func(layout) layout { return defaultLayout })
}

func (b *Bot) onSetSeek(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	menu, ok := data.(discord.StringSelectMenuInteractionData)
	if !ok || len(menu.Values) != 1 {
		return errors.New("unexpected seek menu data")
	}
	seconds, err := strconv.Atoi(menu.Values[0])
	if err != nil || !slices.Contains(seekChoices, seconds) {
		return fmt.Errorf("unexpected number of seconds %q", menu.Values[0])
	}
	settings, err := b.saveSettings(e, func(s *store.Settings) { s.SeekSeconds = seconds })
	if err != nil {
		return err
	}
	return e.UpdateMessage(edit(b.theme().layoutCard(settings, "")))
}

// layoutCard shows the player's buttons as they are, to select and move them.
func (th theme) layoutCard(s store.Settings, selected string) discord.MessageCreate {
	l, seconds := layoutOf(s), seekSeconds(s)
	intro := "### Player buttons\nSelect a button to move or remove it. The player changes at once."
	if s.HideButtons {
		intro += "\n⚠️ **Player buttons** is off in the settings, so the player doesn't show them."
	}
	c := discord.NewContainer(discord.NewTextDisplay(intro)).WithAccentColor(th.accent)
	c = c.AddComponents(l.draw(func(b cardButton) discord.ButtonComponent {
		if b.name == selected {
			return discord.NewPrimaryButton("", idLayout).WithEmoji(th.icons.button(b.icon(seconds)))
		}
		return discord.NewSecondaryButton("", idLayoutPick+b.name).WithEmoji(th.icons.button(b.icon(seconds)))
	})...)
	c = c.AddComponents(discord.NewSmallSeparator())

	if _, _, ok := l.find(selected); ok {
		b, _ := findButton(selected)
		move := func(arrow, direction string) discord.ButtonComponent {
			return discord.NewSecondaryButton("", idLayoutMove+b.name+"/"+direction).
				WithEmoji(discord.NewComponentEmoji(arrow)).WithDisabled(l.move(b.name, direction).equal(l))
		}
		c = c.AddComponents(
			discord.NewTextDisplayf("**%s**\n-# %s.", b.label, b.help),
			discord.NewActionRow(move("⬅️", left), move("➡️", right), move("⬆️", up), move("⬇️", down),
				discord.NewDangerButton("Remove", idLayoutRemove+b.name).WithDisabled(len(l.remove(b.name)) == 0)),
		)
	}
	if missing := l.missing(); len(missing) > 0 {
		var options []discord.StringSelectMenuOption
		for _, b := range missing {
			options = append(options, discord.NewStringSelectMenuOption(b.label, b.name).
				WithDescription(b.help).WithEmoji(th.icons.button(b.icon(seconds))))
		}
		c = c.AddComponents(discord.NewActionRow(discord.NewStringSelectMenu(idLayoutAdd, "Add a button", options...)))
	}
	var jumps []discord.StringSelectMenuOption
	for _, n := range seekChoices {
		jumps = append(jumps, discord.NewStringSelectMenuOption(fmt.Sprintf("Jump %d seconds", n), strconv.Itoa(n)).
			WithDescription("With the back and forward buttons").WithDefault(n == seconds))
	}
	c = c.AddComponents(discord.NewActionRow(discord.NewStringSelectMenu(idLayoutSeek, "Choose", jumps...)))
	return message(c.AddComponents(discord.NewActionRow(
		discord.NewSecondaryButton("Back to settings", idSettings),
		discord.NewSecondaryButton("Use the default", idLayoutReset).WithDisabled(l.equal(defaultLayout)),
	)))
}
