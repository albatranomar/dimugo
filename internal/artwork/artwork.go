// Package artwork finds the best picture of a song and a color that suits it.
package artwork

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // for decoding
	_ "image/png"
	"io"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/albatranomar/dimugo/internal/publicnet"
)

const (
	maxBytes  = 8 << 20
	maxPixels = 16 << 20
	samples   = 64 // per side
	hues      = 24
)

// Art is a picture that is known to exist.
type Art struct {
	URL   string // "" if there is none
	Color int    // 0xRRGGBB, or 0 if unknown
}

var client = &http.Client{
	Timeout: 10 * time.Second,
	// Links come from other sites, so they must not reach private networks.
	Transport: publicnet.Transport(),
}

// Find returns the best version of a thumbnail.
func Find(ctx context.Context, thumbnail string) (Art, error) { return find(ctx, client, thumbnail) }

func find(ctx context.Context, client *http.Client, thumbnail string) (Art, error) {
	if thumbnail == "" {
		return Art{}, nil
	}
	var errs []error
	for _, url := range versions(thumbnail) {
		art, err := load(ctx, client, url)
		if err == nil {
			return art, nil
		}
		errs = append(errs, err)
	}
	return Art{}, errors.Join(errs...)
}

var youTube = regexp.MustCompile(`^https://i\d?\.ytimg\.com/vi(?:_webp)?/([\w-]+)/`)

// versions lists the links to try, best first.
func versions(thumbnail string) []string {
	if m := youTube.FindStringSubmatch(thumbnail); m != nil {
		base := "https://i.ytimg.com/vi/" + m[1]
		// Only these have no black bars, and only the last one always exists.
		return []string{base + "/maxresdefault.jpg", base + "/hq720.jpg", base + "/mqdefault.jpg"}
	}
	if strings.Contains(thumbnail, ".sndcdn.com/") {
		return []string{strings.Replace(thumbnail, "-original.", "-t500x500.", 1), thumbnail}
	}
	return []string{thumbnail}
}

func load(ctx context.Context, client *http.Client, url string) (Art, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Art{}, err
	}
	res, err := client.Do(req)
	if err != nil {
		return Art{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Art{}, fmt.Errorf("%s: %s", url, res.Status)
	}
	if kind := res.Header.Get("Content-Type"); !strings.HasPrefix(kind, "image/") {
		return Art{}, fmt.Errorf("%s is %q, not a picture", url, kind)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBytes))
	if err != nil {
		return Art{}, err
	}
	return Art{URL: url, Color: colorOf(data)}, nil
}

// colorOf returns the strongest color of a picture, or 0 if its format isn't
// supported.
func colorOf(data []byte) int {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width*config.Height > maxPixels {
		return 0
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return 0
	}
	return strongest(img)
}

// strongest groups the vivid pixels by hue and returns the average of the
// largest group, or a gray if the picture has no color.
func strongest(img image.Image) int {
	type sum struct{ r, g, b, weight float64 }
	var groups [hues]sum
	var gray sum
	size := img.Bounds()
	for y := range samples {
		for x := range samples {
			ri, gi, bi, _ := img.At(size.Min.X+x*size.Dx()/samples, size.Min.Y+y*size.Dy()/samples).RGBA()
			r, g, b := float64(ri)/0xffff, float64(gi)/0xffff, float64(bi)/0xffff
			gray = sum{gray.r + r, gray.g + g, gray.b + b, gray.weight + 1}
			high, low := max(r, g, b), min(r, g, b)
			chroma := high - low
			if chroma < 0.15 {
				continue
			}
			group := &groups[int(hue(r, g, b, high, chroma)*hues)%hues]
			group.r += r * chroma
			group.g += g * chroma
			group.b += b * chroma
			group.weight += chroma
		}
	}
	best := gray
	for _, g := range groups {
		// A few stray pixels don't make a color.
		if g.weight > samples*samples/200 && (best.weight == gray.weight || g.weight > best.weight) {
			best = g
		}
	}
	r, g, b := best.r/best.weight, best.g/best.weight, best.b/best.weight
	// Lighten dark colors, which would be invisible on Discord's background.
	if high := max(r, g, b); high < 0.6 {
		if high < 0.05 {
			r, g, b, high = 1, 1, 1, 1
		}
		r, g, b = r*0.6/high, g*0.6/high, b*0.6/high
	}
	return int(math.Round(r*255))<<16 | int(math.Round(g*255))<<8 | int(math.Round(b*255))
}

// hue returns a color's position on the color wheel, from 0 to 1.
func hue(r, g, b, high, chroma float64) float64 {
	var h float64
	switch high {
	case r:
		h = math.Mod((g-b)/chroma+6, 6)
	case g:
		h = (b-r)/chroma + 2
	default:
		h = (r-g)/chroma + 4
	}
	return h / 6
}
