package discord

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/omit"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/release"
	"github.com/albatranomar/dimugo/internal/store"
)

// Paths of buttons and menus, used as their custom IDs.
const (
	idSettings  = "/settings/show"
	idSetDJ     = "/settings/dj"
	idSetText   = "/settings/text"
	idSetVoice  = "/settings/voice"
	idSetSkip   = "/settings/skip"
	idSetToggle = "/settings/toggle/" // followed by one of the names below
)

// Names of the on/off settings.
const (
	toggleEveryone = "everyone"
	toggleFair     = "fair"
	toggleCompact  = "compact"
	toggleButtons  = "buttons"
	toggleStatus   = "status"
)

var settingsCommands = []discord.ApplicationCommandCreate{settingsCommand()}

func settingsCommand() discord.ApplicationCommandCreate {
	c := command("settings", "Change how the bot works in this server")
	c.DefaultMemberPermissions = omit.NewPtr(discord.PermissionManageGuild)
	return c
}

func (b *Bot) settingsRoutes(r handler.Router) {
	r.SlashCommand("/settings", b.onSettings)
	r.ButtonComponent(idSettings, b.onBackToSettings)
	b.layoutRoutes(r)

	r.SelectMenuComponent(idSetDJ, b.onSetDJ)
	r.SelectMenuComponent(idSetText, b.onSetTextChannel)
	r.SelectMenuComponent(idSetVoice, b.onSetVoiceChannel)
	r.SelectMenuComponent(idSetSkip, b.onSetSkip)
	r.ButtonComponent(idSetToggle+"{name}", b.onToggleSetting)
}

func (b *Bot) onSettings(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	if err := needManager(e); err != nil {
		return err
	}
	guild := *e.GuildID()
	return e.CreateMessage(b.theme().settingsCard(guild, b.settings(guild), mayShowStatus(e.AppPermissions()), b.updates.Newer()).AddFlags(discord.MessageFlagEphemeral))
}

func (b *Bot) onBackToSettings(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	if err := needManager(e); err != nil {
		return err
	}
	return b.showSettings(e, b.settings(*e.GuildID()))
}

func (b *Bot) showSettings(e *handler.ComponentEvent, s store.Settings) error {
	return e.UpdateMessage(edit(b.theme().settingsCard(*e.GuildID(), s, mayShowStatus(e.AppPermissions()), b.updates.Newer())))
}

func needManager(a actor) error {
	if !isManager(a.Member()) {
		return userError("Only people who can manage this server can change its settings.")
	}
	return nil
}

// changeSettings saves a change and shows the new settings.
func (b *Bot) changeSettings(e *handler.ComponentEvent, change func(*store.Settings)) error {
	settings, err := b.saveSettings(e, change)
	if err != nil {
		return err
	}
	return b.showSettings(e, settings)
}

// saveSettings saves a change and applies it to the music that is playing.
func (b *Bot) saveSettings(a actor, change func(*store.Settings)) (store.Settings, error) {
	if err := needManager(a); err != nil {
		return store.Settings{}, err
	}
	guild := *a.GuildID()
	settings, err := b.store.Update(uint64(guild), change)
	if err != nil {
		return settings, err
	}
	if s := b.session(guild); s != nil {
		_ = s.player.SetFair(settings.FairQueue) // fails only if it just stopped
		s.markChanged()
	}
	return settings, nil
}

// mayShowStatus reports whether the bot may change voice channel statuses.
func mayShowStatus(p *discord.Permissions) bool {
	return p == nil || p.Has(discord.PermissionSetVoiceChannelStatus) || p.Has(discord.PermissionAdministrator)
}

// firstOr0 returns the chosen ID, or 0 if the choice was cleared.
func firstOr0(ids []snowflake.ID) uint64 {
	if len(ids) == 0 {
		return 0
	}
	return uint64(ids[0])
}

func (b *Bot) onSetDJ(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	menu, ok := data.(discord.RoleSelectMenuInteractionData)
	if !ok {
		return errors.New("unexpected role menu data")
	}
	return b.changeSettings(e, func(s *store.Settings) { s.DJRole = firstOr0(menu.Values) })
}

func (b *Bot) onSetTextChannel(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	menu, ok := data.(discord.ChannelSelectMenuInteractionData)
	if !ok {
		return errors.New("unexpected channel menu data")
	}
	return b.changeSettings(e, func(s *store.Settings) { s.TextChannel = firstOr0(menu.Values) })
}

func (b *Bot) onSetVoiceChannel(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	menu, ok := data.(discord.ChannelSelectMenuInteractionData)
	if !ok {
		return errors.New("unexpected channel menu data")
	}
	return b.changeSettings(e, func(s *store.Settings) { s.VoiceChannel = firstOr0(menu.Values) })
}

func (b *Bot) onSetSkip(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	menu, ok := data.(discord.StringSelectMenuInteractionData)
	if !ok || len(menu.Values) != 1 {
		return errors.New("unexpected skip menu data")
	}
	percent, err := strconv.Atoi(menu.Values[0])
	if err != nil || percent < 0 || percent > 100 {
		return fmt.Errorf("unexpected skip percentage %q", menu.Values[0])
	}
	return b.changeSettings(e, func(s *store.Settings) { s.SkipPercent = percent })
}

func (b *Bot) onToggleSetting(_ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	everyone := uint64(*e.GuildID()) // the ID of the @everyone role
	change, ok := map[string]func(*store.Settings){
		toggleFair:    func(s *store.Settings) { s.FairQueue = !s.FairQueue },
		toggleCompact: func(s *store.Settings) { s.CompactCard = !s.CompactCard },
		toggleStatus:  func(s *store.Settings) { s.VoiceStatus = !s.VoiceStatus },
		toggleButtons: func(s *store.Settings) { s.HideButtons = !s.HideButtons },
		toggleEveryone: func(s *store.Settings) {
			if s.DJRole == everyone {
				s.DJRole = 0
			} else {
				s.DJRole = everyone
			}
		},
	}[e.Vars["name"]]
	if !ok {
		return fmt.Errorf("unknown setting %q", e.Vars["name"])
	}
	return b.changeSettings(e, change)
}

// A deleted role or channel must not lock everyone out.

func (b *Bot) onRoleDelete(e *events.RoleDelete) {
	if b.settings(e.GuildID).DJRole == uint64(e.RoleID) {
		b.remember(e.GuildID, func(s *store.Settings) { s.DJRole = 0 })
	}
}

func (b *Bot) onChannelDelete(e *events.GuildChannelDelete) {
	id, now := uint64(e.ChannelID), b.settings(e.GuildID)
	if now.TextChannel == id || now.VoiceChannel == id {
		b.remember(e.GuildID, func(s *store.Settings) {
			if s.TextChannel == id {
				s.TextChannel = 0
			}
			if s.VoiceChannel == id {
				s.VoiceChannel = 0
			}
		})
	}
}

// settingsCard shows a server's settings, and newer if there is a new version
// of the bot.
func (th theme) settingsCard(guild snowflake.ID, s store.Settings, mayShowStatus bool, newer *release.Release) discord.MessageCreate {
	intro := "### Settings\nChanges are saved at once. Clear a menu to go back to its default."
	if newer != nil {
		intro += fmt.Sprintf("\n🆕 [Version %s](%s) is available. Whoever runs this bot can install it.", newer.Version, newer.URL)
	}
	options := "-# A fair queue makes people take turns. The compact player leaves out the artwork and details. " +
		"Channel status shows the song under the voice channel's name."
	if s.VoiceStatus && !mayShowStatus {
		options += "\n⚠️ For the channel status, give me the **Set Voice Channel Status** permission."
	}
	dj := discord.NewRoleSelectMenu(idSetDJ, "Only people who can manage the server").WithMinValues(0)
	if s.DJRole == uint64(guild) {
		dj = dj.WithPlaceholder("Everyone")
	} else if s.DJRole != 0 {
		dj = dj.SetDefaultValues(snowflake.ID(s.DJRole))
	}
	text := discord.NewChannelSelectMenu(idSetText, "Any channel").WithMinValues(0).
		WithChannelTypes(discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews, discord.ChannelTypeGuildVoice)
	if s.TextChannel != 0 {
		text = text.SetDefaultValues(snowflake.ID(s.TextChannel))
	}
	voice := discord.NewChannelSelectMenu(idSetVoice, "Any voice channel").WithMinValues(0).
		WithChannelTypes(discord.ChannelTypeGuildVoice, discord.ChannelTypeGuildStageVoice)
	if s.VoiceChannel != 0 {
		voice = voice.SetDefaultValues(snowflake.ID(s.VoiceChannel))
	}

	var skips []discord.StringSelectMenuOption
	for _, o := range []struct {
		percent int
		label   string
	}{
		{0, "No vote, anyone can skip"}, {25, "A quarter of the listeners"}, {33, "A third of the listeners"},
		{50, "Half of the listeners"}, {55, "More than half of the listeners"}, {75, "Three quarters of the listeners"},
		{100, "Everyone listening"},
	} {
		skips = append(skips, discord.NewStringSelectMenuOption(o.label, strconv.Itoa(o.percent)).WithDefault(o.percent == s.SkipPercent))
	}

	toggle := func(label, name string, on bool) discord.ButtonComponent {
		if on {
			return discord.NewSuccessButton(label+": on", idSetToggle+name)
		}
		return discord.NewSecondaryButton(label+": off", idSetToggle+name)
	}
	return message(discord.NewContainer(
		discord.NewTextDisplay(intro),
		discord.NewTextDisplay("**DJ role**\n-# DJs can pause, stop, change the volume and edit the queue. Others can add songs, vote to skip, and manage their own songs."),
		discord.NewActionRow(dj),
		discord.NewTextDisplay("**Votes needed to skip**\n-# DJs and whoever added the song skip without a vote."),
		discord.NewActionRow(discord.NewStringSelectMenu(idSetSkip, "Choose", skips...)),
		discord.NewTextDisplay("**Text channel for commands**"),
		discord.NewActionRow(text),
		discord.NewTextDisplay("**Voice channel to play in**"),
		discord.NewActionRow(voice),
		discord.NewTextDisplay(options),
		discord.NewActionRow(
			toggle("Everyone is a DJ", toggleEveryone, s.DJRole == uint64(guild)),
			toggle("Fair queue", toggleFair, s.FairQueue),
			toggle("Compact player", toggleCompact, s.CompactCard),
			toggle("Player buttons", toggleButtons, !s.HideButtons),
			toggle("Channel status", toggleStatus, s.VoiceStatus),
		),
		discord.NewActionRow(discord.NewSecondaryButton("Arrange player buttons", idLayout)),
	).WithAccentColor(th.accent))
}

// remember saves a setting that already took effect.
func (b *Bot) remember(guild snowflake.ID, change func(*store.Settings)) {
	if _, err := b.store.Update(uint64(guild), change); err != nil {
		b.log.Error("could not save a setting", "guild", guild, "err", err)
	}
}
