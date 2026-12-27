package store

import (
	"errors"
	"slices"
	"strings"

	"github.com/albatranomar/dimugo/internal/source"
)

// MaxPlaylists is how many playlists a server can have. They all fit in one
// Discord menu.
const MaxPlaylists = 25

var (
	ErrNameTaken        = errors.New("there is already a playlist with that name")
	ErrTooManyPlaylists = errors.New("the server has no room for another playlist")
	ErrNoPlaylist       = errors.New("no such playlist")
)

// Playlist is a list of songs that a server saved. Every song is in it once.
type Playlist struct {
	ID    int            `json:"id"` // never used again in the same server
	Name  string         `json:"name"`
	Owner uint64         `json:"owner"`
	Songs []source.Track `json:"songs"`
}

type playlists struct {
	LastID int        `json:"last_id"`
	All    []Playlist `json:"playlists"` // by name
}

type favorites struct {
	Songs []source.Track `json:"songs"` // newest first
}

// Playlists returns a server's playlists, sorted by name.
func (s *Store) Playlists(guild uint64) []Playlist { return s.playlists.get(guild).All }

// CreatePlaylist saves a new playlist with up to limit of the given songs.
func (s *Store) CreatePlaylist(guild uint64, name string, owner uint64, songs []source.Track, limit int) (Playlist, error) {
	var p Playlist
	_, err := s.playlists.update(guild, func(v *playlists) error {
		if slices.ContainsFunc(v.All, func(p Playlist) bool { return strings.EqualFold(p.Name, name) }) {
			return ErrNameTaken
		}
		if len(v.All) >= MaxPlaylists {
			return ErrTooManyPlaylists
		}
		v.LastID++
		p = Playlist{ID: v.LastID, Name: name, Owner: owner, Songs: merge(nil, songs, limit)}
		v.All = append(slices.Clone(v.All), p)
		slices.SortFunc(v.All, func(a, b Playlist) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		return nil
	})
	return p, err
}

// AddToPlaylist adds the songs that a playlist doesn't have yet, up to limit
// songs in total, and returns how many it added.
func (s *Store) AddToPlaylist(guild uint64, id int, songs []source.Track, limit int) (added int, err error) {
	err = s.changePlaylist(guild, id, func(old []source.Track) []source.Track {
		all := merge(old, songs, limit)
		added = len(all) - len(old)
		return all
	})
	return added, err
}

// RemoveFromPlaylist takes out the songs that match.
func (s *Store) RemoveFromPlaylist(guild uint64, id int, match func(source.Track) bool) error {
	return s.changePlaylist(guild, id, func(old []source.Track) []source.Track {
		return slices.DeleteFunc(slices.Clone(old), match)
	})
}

func (s *Store) changePlaylist(guild uint64, id int, change func([]source.Track) []source.Track) error {
	_, err := s.playlists.update(guild, func(v *playlists) error {
		i := slices.IndexFunc(v.All, func(p Playlist) bool { return p.ID == id })
		if i < 0 {
			return ErrNoPlaylist
		}
		v.All = slices.Clone(v.All)
		v.All[i].Songs = change(v.All[i].Songs)
		return nil
	})
	return err
}

// DeletePlaylist deletes a playlist.
func (s *Store) DeletePlaylist(guild uint64, id int) error {
	_, err := s.playlists.update(guild, func(v *playlists) error {
		n := len(v.All)
		v.All = slices.DeleteFunc(slices.Clone(v.All), func(p Playlist) bool { return p.ID == id })
		if len(v.All) == n {
			return ErrNoPlaylist
		}
		return nil
	})
	return err
}

// Favorites returns a person's favorite songs, newest first. They are the same
// in every server.
func (s *Store) Favorites(user uint64) []source.Track { return s.favorites.get(user).Songs }

// AddFavorite saves a song unless there already are limit songs. It reports
// whether the song is new.
func (s *Store) AddFavorite(user uint64, t source.Track, limit int) (added bool, err error) {
	_, err = s.favorites.update(user, func(v *favorites) error {
		if all := merge(v.Songs, []source.Track{t}, limit); len(all) > len(v.Songs) {
			added = true
			v.Songs = append([]source.Track{all[len(all)-1]}, v.Songs...)
		}
		return nil
	})
	return added && err == nil, err
}

// RemoveFavorites takes out the songs that match.
func (s *Store) RemoveFavorites(user uint64, match func(source.Track) bool) error {
	_, err := s.favorites.update(user, func(v *favorites) error {
		v.Songs = slices.DeleteFunc(slices.Clone(v.Songs), match)
		return nil
	})
	return err
}

// merge returns songs followed by those of more that it lacks, up to limit
// songs in total. It never drops any of songs.
func merge(songs, more []source.Track, limit int) []source.Track {
	all := slices.Clone(songs)
	have := map[string]bool{}
	for _, t := range all {
		have[t.URL] = true
	}
	for _, t := range more {
		if len(all) >= limit {
			break
		}
		if !have[t.URL] {
			have[t.URL] = true
			t.Requester = 0 // whoever plays it asks for it
			all = append(all, t)
		}
	}
	return all
}
