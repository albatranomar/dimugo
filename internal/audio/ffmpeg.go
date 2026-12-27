package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// FFmpeg decodes any format ffmpeg understands to PCM.
type FFmpeg struct {
	cancel context.CancelFunc
	cmd    *exec.Cmd
	out    io.ReadCloser
	stderr tail
	buf    []byte

	wait    sync.Once
	waitErr error
}

// NewFFmpeg starts the ffmpeg binary at path on link, skipping to start. env is
// its environment, or nil for the current one.
func NewFFmpeg(path string, env []string, link Link, start time.Duration) (*FFmpeg, error) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &FFmpeg{cancel: cancel, buf: make([]byte, FrameSamples*Channels*2)}
	f.cmd = exec.CommandContext(ctx, path, ffmpegArgs(link, start)...)
	f.cmd.Env = env
	f.cmd.Stderr = &f.stderr
	f.cmd.WaitDelay = 2 * time.Second
	out, err := f.cmd.StdoutPipe()
	if err == nil {
		err = f.cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, fmt.Errorf("starting ffmpeg: %w", err)
	}
	f.out = out
	return f, nil
}

func ffmpegArgs(link Link, start time.Duration) []string {
	args := []string{
		"-nostdin", "-hide_banner", "-loglevel", "error",
		// The URL comes from the internet: never let it name a local file.
		"-protocol_whitelist", "http,https,httpproxy,tcp,tls,crypto",
	}
	if len(link.Headers) > 0 {
		var h strings.Builder
		clean := strings.NewReplacer("\r", "", "\n", "")
		keys := make([]string, 0, len(link.Headers))
		for k := range link.Headers {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			fmt.Fprintf(&h, "%s: %s\r\n", clean.Replace(k), clean.Replace(link.Headers[k]))
		}
		args = append(args, "-headers", h.String())
	}
	args = append(args, "-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "5")
	input := []string{"-i", link.URL}
	if start > 0 {
		seek := []string{"-ss", fmt.Sprintf("%.3f", start.Seconds())}
		if link.Segmented {
			// Before the input it would be faster, but SoundCloud's streams
			// then play nothing. This reads and drops everything up to start.
			input = append(input, seek...)
		} else {
			input = append(seek, input...)
		}
	}
	args = append(args, input...)
	return append(args,
		"-vn", "-sn", "-dn", "-f", "s16le", "-ar", "48000", "-ac", "2", "pipe:1")
}

// Read returns up to 20 ms of PCM.
func (f *FFmpeg) Read() (Unit, error) {
	n, err := io.ReadFull(f.out, f.buf)
	if n -= n % (Channels * 2); n > 0 {
		pcm := make([]float32, n/2)
		for i := range pcm {
			pcm[i] = float32(int16(binary.LittleEndian.Uint16(f.buf[2*i:]))) / 32768
		}
		return Unit{PCM: pcm}, nil
	}
	if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return Unit{}, err
	}
	if err := f.finish(); err != nil {
		return Unit{}, fmt.Errorf("ffmpeg: %w: %s", err, f.stderr.String())
	}
	return Unit{}, io.EOF
}

// Close kills ffmpeg if it is still running.
func (f *FFmpeg) Close() error {
	f.cancel()
	go f.finish() // reap the process
	return nil
}

func (f *FFmpeg) finish() error {
	f.wait.Do(func() { f.waitErr = f.cmd.Wait() })
	return f.waitErr
}

// tail keeps the last part of what is written to it.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - 1024; over > 0 {
		t.b = slices.Clone(t.b[over:])
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}
