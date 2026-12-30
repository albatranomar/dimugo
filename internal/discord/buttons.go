package discord

import (
	"fmt"
	"slices"

	"github.com/disgoorg/disgo/discord"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/store"
)

// cardButton is a button the player can have.
type cardButton struct {
	name  string // saved in layouts, so it must not change
	label string
	help  string
	id    string
	adapt func(discord.ButtonComponent, player.Snapshot, icons) discord.ButtonComponent // to the song, or nil
}

var cardButtons = []cardButton{
	{"previous", "Previous", "Restarts the song, or goes back to the one before", idPrevious, nil},
	{"rewind", "Jump back", "Goes back a few seconds in the song", idRewind, needsLength},
	{"pause", "Pause", "Pauses and resumes", idPause, func(b discord.ButtonComponent, s player.Snapshot, i icons) discord.ButtonComponent {
		if s.State == player.Paused {
			return b.WithEmoji(i.button("play")).WithStyle(discord.ButtonStylePrimary)
		}
		return b.WithDisabled(s.State == player.Loading)
	}},
	{"forward", "Jump ahead", "Goes ahead a few seconds in the song", idForward, needsLength},
	{"next", "Skip", "Skips the song, or votes to", idSkip, nil},
	{"shuffle", "Shuffle", "Mixes the queue", idShuffle, func(b discord.ButtonComponent, s player.Snapshot, _ icons) discord.ButtonComponent {
		return b.WithDisabled(len(s.Queue) < 2)
	}},
	{"repeat", "Repeat", "Repeats the queue, the song or nothing", idRepeat, func(b discord.ButtonComponent, s player.Snapshot, i icons) discord.ButtonComponent {
		switch s.Repeat {
		case player.RepeatAll:
			return b.WithStyle(discord.ButtonStylePrimary)
		case player.RepeatOne:
			return b.WithEmoji(i.button("repeat_one")).WithStyle(discord.ButtonStylePrimary)
		}
		return b
	}},
	{"seek", "Jump to a time", "Asks for a time, such as 1:30, and jumps there", idSeek, needsLength},
	{"queue", "Queue", "Shows what is coming up", idShowQueue, nil},
	{"favorite", "Favorite", "Adds the song to your favorites", idFavorite, nil},
	{"quieter", "Quieter", "Turns the volume down", idVolumeDown, func(b discord.ButtonComponent, s player.Snapshot, _ icons) discord.ButtonComponent {
		return b.WithDisabled(s.Volume == 0)
	}},
	{"louder", "Louder", "Turns the volume up", idVolumeUp, func(b discord.ButtonComponent, s player.Snapshot, _ icons) discord.ButtonComponent {
		return b.WithDisabled(s.Volume == player.MaxVolume)
	}},
	{"stop", "Stop", "Clears the queue and leaves the voice channel", idStop, nil},
}

// seekChoices are how many seconds the back and forward buttons can jump. Each
// has its own icons.
var seekChoices = []int{5, 10, 15, 30, 60}

// seekSeconds returns how far those buttons jump in a server.
func seekSeconds(s store.Settings) int {
	if slices.Contains(seekChoices, s.SeekSeconds) {
		return s.SeekSeconds
	}
	return store.Default().SeekSeconds // the file was edited by hand
}

// icon returns the name of the button's icon.
func (b cardButton) icon(seekSeconds int) string {
	if b.name == "rewind" || b.name == "forward" {
		return fmt.Sprintf("%s_%d", b.name, seekSeconds)
	}
	return b.name
}

// needsLength turns off a button for live streams, which have no other parts to
// jump to.
func needsLength(b discord.ButtonComponent, s player.Snapshot, _ icons) discord.ButtonComponent {
	return b.WithDisabled(s.Current.Live || s.Current.Duration <= 0)
}

func findButton(name string) (cardButton, bool) {
	i := slices.IndexFunc(cardButtons, func(b cardButton) bool { return b.name == name })
	if i < 0 {
		return cardButton{}, false
	}
	return cardButtons[i], true
}

const (
	rowLimit    = 3 // enough for every button
	buttonLimit = 5 // in a row, set by Discord
)

// layout is the names of the player's buttons, row by row. Its methods return a
// new layout and leave the old one as it is.
type layout [][]string

var defaultLayout = layout{
	{"previous", "rewind", "pause", "forward", "next"},
	{"shuffle", "repeat", "seek", "queue", "favorite"},
	{"quieter", "louder", "stop"},
}

// layoutOf returns a server's layout, without anything this version can't show.
func layoutOf(s store.Settings) layout {
	var l layout
	seen := map[string]bool{}
	for _, names := range s.Buttons {
		var row []string
		for _, name := range names {
			if _, ok := findButton(name); ok && !seen[name] && len(row) < buttonLimit {
				seen[name] = true
				row = append(row, name)
			}
		}
		if len(row) > 0 && len(l) < rowLimit {
			l = append(l, row)
		}
	}
	if len(l) == 0 {
		return defaultLayout
	}
	return l
}

func (l layout) equal(other layout) bool {
	return slices.EqualFunc(l, other, func(a, b []string) bool { return slices.Equal(a, b) })
}

func (l layout) clone() layout {
	c := make(layout, len(l))
	for i, row := range l {
		c[i] = slices.Clone(row)
	}
	return c
}

func (l layout) withoutEmptyRows() layout {
	return slices.DeleteFunc(l, func(row []string) bool { return len(row) == 0 })
}

func (l layout) find(name string) (row, at int, ok bool) {
	for row, names := range l {
		if at := slices.Index(names, name); at >= 0 {
			return row, at, true
		}
	}
	return 0, 0, false
}

// missing returns the buttons that are not in the layout.
func (l layout) missing() (missing []cardButton) {
	for _, b := range cardButtons {
		if _, _, ok := l.find(b.name); !ok {
			missing = append(missing, b)
		}
	}
	return missing
}

// add puts a button at the end, in a new row if the last one is full.
func (l layout) add(name string) layout {
	if _, _, ok := l.find(name); ok {
		return l
	}
	l = l.clone()
	if last := len(l) - 1; last >= 0 && len(l[last]) < buttonLimit {
		l[last] = append(l[last], name)
		return l
	}
	if len(l) < rowLimit {
		return append(l, []string{name})
	}
	for i, row := range l {
		if len(row) < buttonLimit {
			l[i] = append(row, name)
			break
		}
	}
	return l
}

func (l layout) remove(name string) layout {
	row, at, ok := l.find(name)
	if !ok {
		return l
	}
	l = l.clone()
	l[row] = slices.Delete(l[row], at, at+1)
	return l.withoutEmptyRows()
}

// The directions a button can move in.
const (
	left  = "left"
	right = "right"
	up    = "up"
	down  = "down"
)

// move moves a button one place. Going up or down, it changes places with
// another button if that row is full, and starts a new row past the edge. The
// layout stays the same if there is nowhere to go.
func (l layout) move(name, direction string) layout {
	row, at, ok := l.find(name)
	if !ok {
		return l
	}
	l = l.clone()
	step := 1
	if direction == left || direction == up {
		step = -1
	}
	if direction == left || direction == right {
		if to := at + step; to >= 0 && to < len(l[row]) {
			l[row][at], l[row][to] = l[row][to], l[row][at]
		}
		return l
	}
	to := row + step
	if to < 0 || to == len(l) {
		if len(l[row]) == 1 || len(l) == rowLimit {
			return l
		}
		l[row] = slices.Delete(l[row], at, at+1)
		return slices.Insert(l, max(to, 0), []string{name})
	}
	if len(l[to]) == buttonLimit {
		l[row][at], l[to][at] = l[to][at], l[row][at]
		return l
	}
	l[row] = slices.Delete(l[row], at, at+1)
	l[to] = slices.Insert(l[to], min(at, len(l[to])), name)
	return l.withoutEmptyRows()
}

// rows draws the buttons for the current song.
func (l layout) rows(s player.Snapshot, i icons, seekSeconds int) []discord.ContainerSubComponent {
	return l.draw(func(b cardButton) discord.ButtonComponent {
		c := discord.NewSecondaryButton("", b.id).WithEmoji(i.button(b.icon(seekSeconds)))
		if b.adapt != nil {
			c = b.adapt(c, s, i)
		}
		return c
	})
}

func (l layout) draw(button func(cardButton) discord.ButtonComponent) (rows []discord.ContainerSubComponent) {
	for _, names := range l {
		var row []discord.ActionRowSubComponent
		for _, name := range names {
			if b, ok := findButton(name); ok {
				row = append(row, button(b))
			}
		}
		rows = append(rows, discord.NewActionRow(row...))
	}
	return rows
}
