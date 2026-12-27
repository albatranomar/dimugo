package discord

import (
	"testing"

	"github.com/albatranomar/dimugo/internal/source"
)

func TestDisplayName(t *testing.T) {
	tests := []struct{ title, by, want, artist string }{
		{"Camila Cabello - Havana (Official Audio) ft. Young Thug", "Camila Cabello", "Havana ft. Young Thug", "Camila Cabello"},
		{"Queen – Bohemian Rhapsody (Official Video Remastered)", "Queen Official", "Bohemian Rhapsody", "Queen"},
		{"Rick Astley - Never Gonna Give You Up (Official Video) (4K Remaster)", "RickAstleyVEVO", "Rick Astley - Never Gonna Give You Up", "RickAstley"},
		{"Havana", "Camila Cabello - Topic", "Havana", "Camila Cabello"},
		{"Song (Live in Paris) [Lyrics]", "", "Song (Live in Paris)", ""},
		{"Video Killed the Radio Star (Audiobook)", "x", "Video Killed the Radio Star (Audiobook)", "x"},
		{"Queens of the Stone Age", "Queen", "Queens of the Stone Age", "Queen"},
		{"(Official Video)", "Official", "(Official Video)", "Official"},
		{"فيروز - نسم علينا الهوى", "فيروز", "نسم علينا الهوى", "فيروز"},
		{"Queen - ", "Queen", "Queen - ", "Queen"},
	}
	for _, tt := range tests {
		title, artist := displayName(source.Track{Title: tt.title, Artist: tt.by})
		if title != tt.want || artist != tt.artist {
			t.Errorf("%q by %q: got %q by %q", tt.title, tt.by, title, artist)
		}
	}
}
