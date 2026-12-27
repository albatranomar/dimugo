package artwork

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// picture is mostly one color, with a stripe of another.
func picture(main, stripe color.Color) image.Image {
	img := image.NewRGBA(image.Rect(10, 10, 110, 60))
	for y := 10; y < 60; y++ {
		for x := 10; x < 110; x++ {
			if y < 20 {
				img.Set(x, y, stripe)
			} else {
				img.Set(x, y, main)
			}
		}
	}
	return img
}

func TestStrongest(t *testing.T) {
	black, white := color.RGBA{A: 255}, color.RGBA{255, 255, 255, 255}
	red, blue := color.RGBA{220, 20, 30, 255}, color.RGBA{20, 40, 230, 255}
	tests := []struct {
		name string
		img  image.Image
		want int
	}{
		{"most of it", picture(red, blue), 0xDC141E},
		{"color beats black", picture(black, blue), 0x1428E6},
		{"color beats white", picture(white, red), 0xDC141E},
		{"black becomes visible", picture(black, black), 0x999999},
		{"dark becomes lighter", picture(color.RGBA{50, 0, 0, 255}, black), 0x990000},
		{"white", picture(white, white), 0xFFFFFF},
		{"one pixel", image.NewRGBA(image.Rect(0, 0, 1, 1)), 0x999999},
	}
	for _, tt := range tests {
		if got := strongest(tt.img); got != tt.want {
			t.Errorf("%s: got %06X, want %06X", tt.name, got, tt.want)
		}
	}
}

func TestVersions(t *testing.T) {
	for in, want := range map[string]string{
		"https://i.ytimg.com/vi/a-B_1/hqdefault.jpg?sqp=x": "https://i.ytimg.com/vi/a-B_1/maxresdefault.jpg",
		"https://i.ytimg.com/vi_webp/ab/sddefault.webp":    "https://i.ytimg.com/vi/ab/maxresdefault.jpg",
		"https://i1.sndcdn.com/artworks-1-original.jpg":    "https://i1.sndcdn.com/artworks-1-t500x500.jpg",
		"https://other.example/a.jpg":                      "https://other.example/a.jpg",
	} {
		if got := versions(in)[0]; got != want {
			t.Errorf("%s: got %s", in, got)
		}
	}
}

func TestFind(t *testing.T) {
	var good bytes.Buffer
	if err := png.Encode(&good, picture(color.RGBA{220, 20, 30, 255}, color.Black)); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/good":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(good.Bytes())
		case "/unknown":
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write([]byte("RIFF"))
		case "/page":
			_, _ = w.Write([]byte("<html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tests := []struct {
		path string
		want Art
		ok   bool
	}{
		{"/good", Art{srv.URL + "/good", 0xDC141E}, true},
		{"/unknown", Art{srv.URL + "/unknown", 0}, true}, // Discord can still show it
		{"/page", Art{}, false},
		{"/missing", Art{}, false},
	}
	for _, tt := range tests {
		got, err := find(t.Context(), srv.Client(), srv.URL+tt.path)
		if got != tt.want || (err == nil) != tt.ok {
			t.Errorf("%s: got %+v, %v", tt.path, got, err)
		}
	}
	if got, err := Find(t.Context(), ""); got != (Art{}) || err != nil {
		t.Errorf("no thumbnail: got %+v, %v", got, err)
	}
	if _, err := Find(t.Context(), srv.URL+"/good"); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Errorf("a private address gave %v", err)
	}
}
