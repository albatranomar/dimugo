// Package store keeps each server's settings, history and playlists, and each
// person's favorites, in JSON files.
package store

import (
	"path/filepath"
	"slices"

	"github.com/albatranomar/dimugo/internal/player"
	"github.com/albatranomar/dimugo/internal/source"
)

// MaxHistory is how many songs are remembered per server.
const MaxHistory = 100

// Settings are one server's choices. IDs are 0 if not set.
type Settings struct {
	Volume       *int          `json:"volume,omitempty"` // nil for the bot's default
	Repeat       player.Repeat `json:"repeat"`
	DJRole       uint64        `json:"dj_role"`       // the server's own ID means everyone
	TextChannel  uint64        `json:"text_channel"`  // the only channel for commands
	VoiceChannel uint64        `json:"voice_channel"` // the only channel to play in
	SkipPercent  int           `json:"skip_percent"`  // of listeners who must vote to skip
	FairQueue    bool          `json:"fair_queue"`
	CompactCard  bool          `json:"compact_card"`
	HideButtons  bool          `json:"hide_buttons"`
	SeekSeconds  int           `json:"seek_seconds"`      // how far the back and forward buttons jump
	Buttons      [][]string    `json:"buttons,omitempty"` // names of the player's buttons by row, nil for the default
	VoiceStatus  bool          `json:"voice_status"`      // show the song under the voice channel's name
}

// Default returns the settings of a server that hasn't changed any.
func Default() Settings { return Settings{SkipPercent: 55, SeekSeconds: 10} }

type server struct {
	Settings Settings       `json:"settings"`
	History  []source.Track `json:"history"` // most recent first, without duplicates
}

// Store is safe for concurrent use.
type Store struct {
	servers   *files[server]
	playlists *files[playlists] // by server
	favorites *files[favorites] // by person
}

// Open reads everything stored in dir, which is created if needed.
func Open(dir string) (*Store, error) {
	servers, err := openFiles(filepath.Join(dir, "servers"), server{Settings: Default()})
	if err != nil {
		return nil, err
	}
	lists, err := openFiles(filepath.Join(dir, "playlists"), playlists{})
	if err != nil {
		return nil, err
	}
	favorites, err := openFiles(filepath.Join(dir, "favorites"), favorites{})
	if err != nil {
		return nil, err
	}
	return &Store{servers, lists, favorites}, nil
}

// Settings returns a server's settings.
func (s *Store) Settings(guild uint64) Settings { return s.servers.get(guild).Settings }

// Update changes a server's settings and returns the new ones.
func (s *Store) Update(guild uint64, change func(*Settings)) (Settings, error) {
	v, err := s.servers.update(guild, func(v *server) error { change(&v.Settings); return nil })
	return v.Settings, err
}

// History returns the songs a server played, most recent first.
func (s *Store) History(guild uint64) []source.Track { return s.servers.get(guild).History }

// AddHistory remembers that a server played t.
func (s *Store) AddHistory(guild uint64, t source.Track) error {
	_, err := s.servers.update(guild, func(v *server) error {
		history := make([]source.Track, 0, len(v.History)+1)
		history = append(history, t)
		for _, old := range v.History {
			if old.URL != t.URL {
				history = append(history, old)
			}
		}
		v.History = slices.Clip(history[:min(len(history), MaxHistory)])
		return nil
	})
	return err
}
