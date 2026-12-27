package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/thesyncim/gopus"
)

func TestPacketSamples(t *testing.T) {
	tests := []struct {
		name   string
		packet []byte
		want   int
	}{
		{"empty", nil, 0},
		{"CELT 20 ms", []byte{31 << 3}, 960},
		{"CELT 2.5 ms", []byte{28 << 3}, 120},
		{"SILK 60 ms", []byte{3 << 3}, 2880},
		{"hybrid 10 ms", []byte{12 << 3}, 480},
		{"two CELT 10 ms", []byte{30<<3 | 1}, 960},
		{"three CELT 20 ms", []byte{31<<3 | 3, 3}, 2880},
		{"missing count", []byte{31<<3 | 3}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := packetSamples(tt.packet); got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

// el encodes an EBML element with an 8-byte size.
func el(id uint32, body []byte) []byte {
	b := bytes.TrimLeft(binary.BigEndian.AppendUint32(nil, id), "\x00")
	b = binary.BigEndian.AppendUint64(b, 1<<56|uint64(len(body)))
	return append(b, body...)
}

// open encodes an element of unknown size.
func open(id uint32, children ...[]byte) []byte {
	b := bytes.TrimLeft(binary.BigEndian.AppendUint32(nil, id), "\x00")
	return append(append(b, 0xFF), bytes.Join(children, nil)...)
}

func block(track, flags byte, payload string) []byte {
	return append([]byte{0x80 | track, 0, 0, flags}, payload...)
}

func webm(children ...[]byte) []byte {
	tracks := el(idTracks, bytes.Join([][]byte{
		el(idTrackEntry, append(el(idTrackNumber, []byte{1}), el(idCodecID, []byte("V_VP9"))...)),
		el(idTrackEntry, append(el(idCodecID, []byte("A_OPUS")), el(idTrackNumber, []byte{2})...)),
	}, nil))
	return append(el(0x1A45DFA3, []byte("header")), open(idSegment, append([][]byte{tracks}, children...)...)...)
}

func TestWebM(t *testing.T) {
	tests := []struct {
		name    string
		file    []byte
		want    []string
		wantErr string // "" means io.EOF
	}{
		{"simple blocks in clusters", webm(
			open(idCluster, el(0xE7, []byte{0}), el(idSimpleBlock, block(2, 0x80, "one")), el(idSimpleBlock, block(1, 0, "video"))),
			el(idCluster, el(idSimpleBlock, block(2, 0, "two"))),
		), []string{"one", "two"}, ""},
		{"block group", webm(el(idCluster, el(idBlockGroup, append(el(idBlock, block(2, 0, "x")), el(0x9B, []byte{20})...)))), []string{"x"}, ""},
		{"laced", webm(el(idCluster, el(idSimpleBlock, block(2, 0x02, "x")))), nil, "laced"},
		{"no opus track", open(idSegment, el(idCluster, el(idSimpleBlock, block(1, 0, "x")))), nil, "no opus track"},
		{"truncated", webm(el(idCluster, append(el(idSimpleBlock, block(2, 0, "x")), idSimpleBlock, 0x90, 1, 2))), []string{"x"}, "unexpected EOF"},
		{"garbage", []byte{0, 1, 2, 3}, nil, "invalid integer"},
		{"huge block", append(webm(), []byte{idSimpleBlock, 0x08, 0xFF, 0xFF, 0xFF, 0xF0}...), nil, "too large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := NewWebM(io.NopCloser(bytes.NewReader(tt.file)))
			var got []string
			var err error
			for {
				var u Unit
				if u, err = w.Read(); err != nil {
					break
				}
				got = append(got, string(u.Opus))
			}
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("packets = %q, want %q", got, tt.want)
			}
			if tt.wantErr == "" && err != io.EOF || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func FuzzWebM(f *testing.F) {
	f.Add(webm(el(idCluster, el(idSimpleBlock, block(2, 0, "x")))))
	f.Fuzz(func(t *testing.T, data []byte) {
		w := NewWebMAt(io.NopCloser(bytes.NewReader(data)), time.Second, func(off int64) io.ReadCloser {
			return io.NopCloser(bytes.NewReader(data[min(max(off, 0), int64(len(data))):]))
		})
		for {
			if _, err := w.Read(); err != nil {
				return
			}
		}
	})
}

func TestRanged(t *testing.T) {
	file := make([]byte, 2*rangeChunk+12345)
	for i := range file {
		file[i] = byte(i * 7)
	}
	size := int64(len(file))
	serve := func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(file))
	}
	read := func(t *testing.T, h http.HandlerFunc, refresh func(string) (Link, error)) ([]byte, error) {
		srv := httptest.NewServer(h)
		defer srv.Close()
		r := newRanged(srv.Client(), Link{URL: srv.URL + "/old", Size: size, Headers: map[string]string{"X-Key": "v"}}, 0,
			func(context.Context, int) (Link, error) { return refresh(srv.URL) }, time.Millisecond)
		defer r.Close()
		return io.ReadAll(r)
	}
	never := func(string) (Link, error) { return Link{}, errors.New("unexpected refresh") }

	t.Run("whole file", func(t *testing.T) {
		got, err := read(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Key") != "v" {
				t.Error("headers were not sent")
			}
			serve(w, r)
		}, never)
		if err != nil || !bytes.Equal(got, file) {
			t.Fatalf("got %d bytes, err %v", len(got), err)
		}
	})
	t.Run("refused midway resumes with a new link", func(t *testing.T) {
		got, err := read(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/old" && !strings.HasPrefix(r.Header.Get("Range"), "bytes=0-") {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			serve(w, r)
		}, func(base string) (Link, error) {
			return Link{URL: base + "/new", Size: size, Headers: map[string]string{"X-Key": "v"}}, nil
		})
		if err != nil || !bytes.Equal(got, file) {
			t.Fatalf("got %d bytes, err %v", len(got), err)
		}
	})
	t.Run("dropped connection is retried", func(t *testing.T) {
		var n atomic.Int32
		got, err := read(t, func(w http.ResponseWriter, r *http.Request) {
			if n.Add(1) == 2 {
				panic(http.ErrAbortHandler)
			}
			serve(w, r)
		}, never)
		if err != nil || !bytes.Equal(got, file) {
			t.Fatalf("got %d bytes, err %v", len(got), err)
		}
	})
	t.Run("different file is rejected", func(t *testing.T) {
		_, err := read(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) },
			func(base string) (Link, error) { return Link{URL: base, Size: size + 1}, nil })
		if err == nil || !strings.Contains(err.Error(), "different file") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("close unblocks read", func(t *testing.T) {
		started, stop := make(chan struct{}), make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { close(started); <-stop }))
		defer srv.Close()
		defer close(stop)
		r := NewRanged(srv.Client(), Link{URL: srv.URL, Size: 1}, 0, nil)
		go func() { <-started; r.Close() }()
		if _, err := r.Read(make([]byte, 1)); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	})
}

// units is a Source over a fixed list.
type units struct {
	list []Unit
	err  error
}

func (u *units) Read() (Unit, error) {
	if len(u.list) == 0 {
		return Unit{}, u.err
	}
	next := u.list[0]
	u.list = u.list[1:]
	return next, nil
}
func (u *units) Close() error { return nil }

func sine(from, samples int) []float32 {
	pcm := make([]float32, samples*Channels)
	for i := range samples {
		v := float32(0.5 * math.Sin(2*math.Pi*440*float64(from+i)/SampleRate))
		pcm[2*i], pcm[2*i+1] = v, v
	}
	return pcm
}

func tone(t *testing.T, packets int) []Unit {
	t.Helper()
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: SampleRate, Channels: Channels, Application: gopus.ApplicationAudio})
	if err != nil {
		t.Fatal(err)
	}
	out := make([]Unit, packets)
	for i := range out {
		buf := make([]byte, 1500)
		n, err := enc.Encode(sine(i*FrameSamples, FrameSamples), buf)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = Unit{Opus: buf[:n]}
	}
	return out
}

func frame(t *testing.T, s *Stream, volume int) ([]byte, error) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if f, err := s.NextFrame(volume); !errors.Is(err, ErrBuffering) {
			return f, err
		}
	}
	t.Fatal("still buffering")
	return nil, nil
}

type decoder struct {
	t *testing.T
	d *gopus.Decoder
}

func newDecoder(t *testing.T) decoder {
	d, err := gopus.NewDecoder(gopus.DefaultDecoderConfig(SampleRate, Channels))
	if err != nil {
		t.Fatal(err)
	}
	return decoder{t, d}
}

func (d decoder) rms(packet []byte) float64 {
	pcm := make([]float32, 5760*Channels)
	n, err := d.d.Decode(packet, pcm)
	if err != nil {
		d.t.Fatal(err)
	}
	if n != FrameSamples {
		d.t.Fatalf("frame has %d samples, want %d", n, FrameSamples)
	}
	var sum float64
	for _, v := range pcm[:n*Channels] {
		sum += float64(v) * float64(v)
	}
	return math.Sqrt(sum / float64(n*Channels))
}

func TestStreamPassesOpusThroughAtFullVolume(t *testing.T) {
	in := tone(t, 20)
	s := NewStream(&units{in, io.EOF}, 0)
	defer s.Close()
	for i, want := range in {
		got, err := frame(t, s, FullVolume)
		if err != nil || !bytes.Equal(got, want.Opus) {
			t.Fatalf("frame %d was changed (err %v)", i, err)
		}
	}
	for range 2 {
		if _, err := frame(t, s, FullVolume); err != io.EOF {
			t.Fatalf("err = %v, want io.EOF", err)
		}
	}
	if got := s.Position(); got != 400*time.Millisecond {
		t.Errorf("position = %v", got)
	}
}

func TestStreamVolumeChangesMidSong(t *testing.T) {
	s := NewStream(&units{tone(t, 200), io.EOF}, 0)
	defer s.Close()
	dec := newDecoder(t)
	full := 0.5 / math.Sqrt2
	for _, step := range []struct {
		volume int
		want   float64
	}{{100, full}, {50, full / 2}, {100, full}, {20, full / 5}, {0, 0}, {130, full * 1.3}} {
		for i := range 25 {
			f, err := frame(t, s, step.volume)
			if err != nil {
				t.Fatal(err)
			}
			if got := dec.rms(f); i >= 3 && math.Abs(got-step.want) > 0.02 {
				t.Errorf("volume %d, frame %d: level %.3f, want %.3f", step.volume, i, got, step.want)
			}
		}
	}
}

func TestStreamReframes(t *testing.T) {
	long := tone(t, 3) // three 20 ms packets merged into one of 60 ms
	merged := append([]byte{long[0].Opus[0]&^3 | 3, 0x80 | 3}, 0)
	merged = merged[:2]
	for _, u := range long[:2] {
		n := len(u.Opus) - 1
		if n >= 252 {
			merged = append(merged, byte(252+n&3), byte((n-(252+n&3))/4))
		} else {
			merged = append(merged, byte(n))
		}
	}
	for _, u := range long {
		merged = append(merged, u.Opus[1:]...)
	}
	tests := []struct {
		name string
		in   []Unit
		want int
	}{
		{"60 ms opus packet", []Unit{{Opus: merged}}, 3},
		{"uneven PCM is padded", []Unit{{PCM: sine(0, 1000)}, {PCM: sine(1000, 1000)}}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewStream(&units{tt.in, io.EOF}, 0)
			defer s.Close()
			dec := newDecoder(t)
			for range tt.want {
				f, err := frame(t, s, FullVolume)
				if err != nil {
					t.Fatal(err)
				}
				dec.rms(f)
			}
			if _, err := frame(t, s, FullVolume); err != io.EOF {
				t.Errorf("err = %v, want io.EOF", err)
			}
		})
	}
}

func TestFFmpeg(t *testing.T) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	wav := filepath.Join(t.TempDir(), "a.wav")
	if out, err := exec.Command(path, "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", wav).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != "v" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		http.ServeFile(w, r, wav)
	}))
	defer srv.Close()

	play := func(link Link, start time.Duration) (frames int, err error) {
		src, err := NewFFmpeg(path, nil, link, start)
		if err != nil {
			t.Fatal(err)
		}
		s := NewStream(src, 0)
		defer s.Close()
		for {
			if _, err := frame(t, s, FullVolume); err != nil {
				return frames, err
			}
			frames++
		}
	}
	if n, err := play(Link{URL: srv.URL, Headers: map[string]string{"X-Key": "v"}}, 0); n != 50 || err != io.EOF {
		t.Errorf("played %d frames, err %v, want 50 and EOF", n, err)
	}
	if n, err := play(Link{URL: srv.URL, Headers: map[string]string{"X-Key": "v"}}, 600*time.Millisecond); n != 20 || err != io.EOF {
		t.Errorf("played %d frames after seeking, err %v, want 20 and EOF", n, err)
	}
	if n, err := play(Link{URL: srv.URL, Headers: map[string]string{"X-Key": "v"}, Segmented: true}, 600*time.Millisecond); n != 20 || err != io.EOF {
		t.Errorf("played %d frames after seeking in segments, err %v, want 20 and EOF", n, err)
	}
	if n, err := play(Link{URL: srv.URL}, 0); n != 0 || err == io.EOF || !strings.Contains(err.Error(), "403") {
		t.Errorf("refused link: %d frames, err %v", n, err)
	}
	if n, err := play(Link{URL: wav}, 0); n != 0 || err == io.EOF {
		t.Errorf("a local file was opened: %d frames, err %v", n, err)
	}
}

func TestWebMStartsLater(t *testing.T) {
	// Four clusters of one second, each with two packets half a second apart.
	cluster := func(second int) []byte {
		var blocks []byte
		for i, ms := range []uint16{0, 500} {
			b := block(2, 0, fmt.Sprintf("%d.%d", second, i*5))
			binary.BigEndian.PutUint16(b[1:], ms)
			blocks = append(blocks, el(idSimpleBlock, b)...)
		}
		return el(idCluster, append(el(idClusterTime, binary.BigEndian.AppendUint16(nil, uint16(second*1000))), blocks...))
	}
	build := func(withCues bool) []byte {
		file := webm()
		segment := bytes.Index(file, []byte{0x18, 0x53, 0x80, 0x67}) + 5
		size := len(cluster(0))
		cues := func(first int) (b []byte) {
			for i := range 4 {
				b = append(b, el(idCuePoint, append(el(idCueTime, binary.BigEndian.AppendUint16(nil, uint16(i*1000))),
					el(idCuePosition, el(idCueCluster, binary.BigEndian.AppendUint32(nil, uint32(first+i*size-segment))))...))...)
			}
			return el(idCues, b)
		}
		if withCues {
			file = append(file, cues(len(file)+len(cues(0)))...)
		}
		for i := range 4 {
			file = append(file, cluster(i)...)
		}
		return file
	}
	tests := []struct {
		name  string
		cues  bool
		start time.Duration
		want  string
		jumps int
	}{
		{"index", true, 2 * time.Second, "[2.0 2.5 3.0 3.5]", 1},
		{"index, inside a cluster", true, 2200 * time.Millisecond, "[2.5 3.0 3.5]", 1},
		{"index, first cluster", true, 300 * time.Millisecond, "[0.5 1.0 1.5 2.0 2.5 3.0 3.5]", 0},
		{"no index", false, 2200 * time.Millisecond, "[2.5 3.0 3.5]", 0},
		{"past the end", true, time.Hour, "[]", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, jumps := build(tt.cues), 0
			w := NewWebMAt(io.NopCloser(bytes.NewReader(file)), tt.start, func(off int64) io.ReadCloser {
				jumps++
				return io.NopCloser(bytes.NewReader(file[off:]))
			})
			got := []string{}
			for {
				u, err := w.Read()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, string(u.Opus))
			}
			if fmt.Sprint(got) != tt.want || jumps != tt.jumps {
				t.Errorf("got %v with %d jumps, want %s with %d", got, jumps, tt.want, tt.jumps)
			}
		})
	}
}
