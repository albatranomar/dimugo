package discord

import (
	"reflect"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"

	"github.com/albatranomar/dimugo/internal/release"
	"github.com/albatranomar/dimugo/internal/store"
)

func TestSettingsPanel(t *testing.T) {
	h := newHarness(t, "")
	h.play(alice, alice, alice, bob)
	h.want(h.command(alice, "settings"), "Only people who can manage")
	h.want(h.choose(alice, discord.ComponentTypeRoleSelectMenu, idSetDJ, "400"), "Only people who can manage")
	h.want(h.command(admin, "settings"), "Everyone is a DJ: off")

	h.want(h.choose(admin, discord.ComponentTypeRoleSelectMenu, idSetDJ, "400"), `"default_values":[{"type":"role","id":"400"}]`)
	h.choose(admin, discord.ComponentTypeChannelSelectMenu, idSetText, "201")
	h.choose(admin, discord.ComponentTypeChannelSelectMenu, idSetVoice, "301")
	h.choose(admin, discord.ComponentTypeStringSelectMenu, idSetSkip, "75")
	for _, name := range []string{toggleFair, toggleCompact, toggleButtons, toggleStatus} {
		if _, how := h.click(admin, idSetToggle+name); how != discord.InteractionResponseTypeUpdateMessage {
			t.Errorf("%s answered with %v", name, how)
		}
	}
	want := store.Settings{DJRole: 400, TextChannel: 201, VoiceChannel: 301, SkipPercent: 75, SeekSeconds: 10, FairQueue: true, CompactCard: true, HideButtons: true, VoiceStatus: true}
	if got := h.bot.settings(guildID); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if got := queued(h.snap()); got != "243" {
		t.Errorf("queue is %q after turning on taking turns", got)
	}

	h.want(h.command(admin, "queue"), "only work in \\u003c#201\\u003e")
	h.want(h.command(admin, "settings"), "Fair queue: on") // still works anywhere
	h.want(h.commandIn(201, admin, "play"+str("song", "x")), "only plays in \\u003c#301\\u003e")

	h.bot.onChannelDelete(&events.GuildChannelDelete{GenericGuildChannel: &events.GenericGuildChannel{GuildID: guildID, ChannelID: 201}})
	h.bot.onRoleDelete(&events.RoleDelete{GenericRole: &events.GenericRole{GuildID: guildID, RoleID: 400}})
	h.choose(admin, discord.ComponentTypeChannelSelectMenu, idSetVoice) // cleared
	if got := h.bot.settings(guildID); got.TextChannel != 0 || got.DJRole != 0 || got.VoiceChannel != 0 {
		t.Errorf("not cleared: %+v", got)
	}
	h.click(admin, idSetToggle+toggleEveryone)
	if got := h.bot.settings(guildID); got.DJRole != guildID {
		t.Errorf("DJ role is %d", got.DJRole)
	}
}

func TestSettingsMentionANewVersion(t *testing.T) {
	newer := &release.Release{Version: "1.10.0", URL: "https://github.example/v1.10.0"}
	const text = "[Version 1.10.0](https://github.example/v1.10.0) is available"
	if got := render(t, testTheme(t).settingsCard(1, store.Default(), true, newer)); !strings.Contains(got, text) {
		t.Errorf("got %s", got)
	}
	if got := render(t, testTheme(t).settingsCard(1, store.Default(), true, nil)); strings.Contains(got, "is available") {
		t.Errorf("got %s", got)
	}
}
