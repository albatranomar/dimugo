package store

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/albatranomar/dimugo/internal/source"
)

func songs(from, to int) (list []source.Track) {
	for i := from; i <= to; i++ {
		list = append(list, source.Track{URL: fmt.Sprint(i), Requester: 9})
	}
	return list
}

func urls(list []source.Track) (all string) {
	for _, t := range list {
		if t.Requester != 0 {
			all += "!"
		}
		all += t.URL
	}
	return all
}

func is(url string) func(source.Track) bool {
	return func(t source.Track) bool { return t.URL == url }
}

func TestPlaylists(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	rock, err := s.CreatePlaylist(1, "Rock", 7, append(songs(1, 3), songs(2, 5)...), 4)
	if err != nil || urls(rock.Songs) != "1234" {
		t.Fatalf("got %+v, %v", rock, err)
	}
	if _, err := s.CreatePlaylist(1, "ROCK", 8, nil, 9); !errors.Is(err, ErrNameTaken) {
		t.Errorf("same name: %v", err)
	}
	jazz, err := s.CreatePlaylist(1, "jazz", 8, nil, 9)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.AddToPlaylist(1, rock.ID, songs(3, 9), 6); n != 2 || err != nil {
		t.Errorf("added %d, %v", n, err)
	}
	// A limit that was lowered doesn't delete songs.
	if n, err := s.AddToPlaylist(1, rock.ID, songs(9, 9), 2); n != 0 || err != nil {
		t.Errorf("added %d, %v", n, err)
	}
	before := s.Playlists(1)
	if err := s.RemoveFromPlaylist(1, rock.ID, is("2")); err != nil {
		t.Fatal(err)
	}
	if got := urls(before[1].Songs); got != "123456" {
		t.Errorf("an earlier result changed to %s", got)
	}

	s = open(t, dir)
	got := s.Playlists(1)
	if len(got) != 2 || got[0].Name != "jazz" || got[1].Owner != 7 || urls(got[1].Songs) != "13456" {
		t.Fatalf("got %+v", got)
	}
	if len(s.Playlists(2)) != 0 {
		t.Error("another server has playlists")
	}
	if err := errors.Join(s.DeletePlaylist(1, jazz.ID), s.DeletePlaylist(1, rock.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddToPlaylist(1, rock.ID, songs(1, 1), 9); !errors.Is(err, ErrNoPlaylist) {
		t.Errorf("adding to a deleted playlist: %v", err)
	}
	if err := s.DeletePlaylist(1, rock.ID); !errors.Is(err, ErrNoPlaylist) {
		t.Errorf("deleting twice: %v", err)
	}
	// An old message about a deleted playlist must not act on a new one.
	if p, _ := s.CreatePlaylist(1, "new", 7, nil, 9); p.ID <= jazz.ID {
		t.Errorf("ID %d is used again", p.ID)
	}
	for i := range MaxPlaylists - 1 {
		if _, err := s.CreatePlaylist(1, fmt.Sprint(i), 7, nil, 9); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreatePlaylist(1, "one more", 7, nil, 9); !errors.Is(err, ErrTooManyPlaylists) {
		t.Errorf("too many: %v", err)
	}
}

func TestFavorites(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	var added []bool
	for _, i := range []int{1, 2, 1, 3, 4} {
		ok, err := s.AddFavorite(5, songs(i, i)[0], 3)
		if err != nil {
			t.Fatal(err)
		}
		added = append(added, ok)
	}
	if !slices.Equal(added, []bool{true, true, false, true, false}) {
		t.Errorf("added %v", added)
	}
	if err := s.RemoveFavorites(5, is("2")); err != nil {
		t.Fatal(err)
	}
	s = open(t, dir)
	if got := urls(s.Favorites(5)); got != "31" || len(s.Favorites(6)) != 0 {
		t.Errorf("got %s and %v", got, s.Favorites(6))
	}
}
