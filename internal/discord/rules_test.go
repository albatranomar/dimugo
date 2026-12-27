package discord

import (
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/store"
)

func TestOnlyDJsControlPlayback(t *testing.T) {
	h := newHarness(t, "")
	h.play(bob, bob, bob, bob)
	h.want(h.command(alice, "pause"), "manage this server can do that")
	_, _ = h.bot.store.Update(guildID, func(s *store.Settings) { s.DJRole = djRole })
	for _, c := range []string{"pause", "stop", "volume" + num("level", 5), "repeat" + str("mode", "all"), "previous",
		"move" + str("song", "1") + "," + num("to", 2), "skipto" + str("song", "2"), "playnext" + str("song", "x")} {
		h.want(h.command(alice, c), "Only \\u003c@\\u0026400\\u003e can do that")
	}
	for _, id := range []string{idPause, idStop, idVolumeUp, idVolumeDown, idRepeat, idPrevious} {
		if answer, how := h.click(alice, id); how != discord.InteractionResponseTypeCreateMessage || !strings.Contains(answer, "can do that") {
			t.Errorf("%s: %v %s", id, how, answer)
		}
	}
	if s := h.snap(); s.State != player.Playing || s.Volume != 100 || s.Repeat != player.RepeatOff || queued(s) != "234" {
		t.Fatalf("something changed: %+v", s)
	}

	h.want(h.command(dj, "pause"), "Paused")
	h.want(h.command(alice, "play"), "can do that")
	h.want(h.command(dj, "play"), "Resumed")
	h.want(h.command(admin, "volume"+num("level", 50)), "50%")
	if _, how := h.click(dj, idVolumeUp); how != discord.InteractionResponseTypeDeferredUpdateMessage {
		t.Errorf("volume button answered with %v", how)
	}
	h.click(dj, idRepeat)
	h.want(h.command(dj, "move"+str("song", "3")+","+num("to", 1)), "Moved [Song 4]")
	if s := h.snap(); s.Volume != 60 || s.Repeat != player.RepeatAll || queued(s) != "423" {
		t.Errorf("unexpected %+v", s)
	}
	if s := h.bot.settings(guildID); *s.Volume != 60 || s.Repeat != player.RepeatAll {
		t.Errorf("not saved: %+v", s)
	}
	h.want(h.command(dj, "skipto"+str("song", "2")), "Skipped to [Song 2]")
	h.want(h.command(dj, "previous"), "Went back to [Song 1]")

	h.want(h.command(elsewhere, "skip"), "to control the music")
	_, _ = h.bot.store.Update(guildID, func(s *store.Settings) { s.DJRole = guildID })
	h.want(h.command(alice, "pause"), "Paused")
}

func TestVoteSkip(t *testing.T) {
	h := newHarness(t, "")
	h.play(dj, bob, alice, alice, dj)
	// 4 listeners at 55% is 3 votes, and voting twice counts once.
	h.want(h.command(alice, "skip"), "1 of 3 votes")
	answer, _ := h.click(alice, idSkip)
	h.want(answer, "1 of 3 votes")
	h.want(h.command(bob, "skip"), "2 of 3 votes")
	if have, need := h.bot.skipVotes(h.bot.session(guildID), h.snap().Played); have != 2 || need != 3 {
		t.Errorf("card shows %d of %d", have, need)
	}
	// A deafened listener isn't counted.
	h.bot.client.Caches.AddVoiceState(discord.VoiceState{GuildID: guildID, ChannelID: new(snowflake.ID(voiceID)), UserID: admin, SelfDeaf: true})
	h.bot.client.Caches.AddVoiceState(discord.VoiceState{GuildID: guildID, ChannelID: new(snowflake.ID(voiceID)), UserID: dj, SelfDeaf: true})
	h.want(h.command(bob, "skip"), "Skipped [Song 1]")
	// Votes don't carry over, whoever added a song needs none, and neither do managers.
	h.want(h.command(alice, "skip"), "1 of 2 votes")
	h.want(h.command(bob, "skip"), "Skipped [Song 2]")
	h.want(h.command(alice, "skip"), "Skipped [Song 3]")
	h.want(h.command(admin, "skip"), "Skipped [Song 4]")
	_, _ = h.bot.store.Update(guildID, func(s *store.Settings) { s.SkipPercent = 0 })
	h.want(h.command(alice, "skip"), "Skipped [Song 5]")
	h.want(h.command(alice, "skip"), "Nothing is playing")
}
