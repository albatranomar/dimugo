// Package tools finds, installs and updates the external programs the bot runs.
package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	ytdlpRelease = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/"
	denoRelease  = "https://github.com/denoland/deno/releases/latest/download/"
	maxDownload  = 300 << 20
)

// Manager locates tools. Tools it installs live in Dir and win over ones on
// PATH. Explicitly configured paths win over both.
type Manager struct {
	Dir        string
	YTDLPPath  string
	FFmpegPath string
	Log        *slog.Logger
}

// YTDLP returns the path of yt-dlp, or "".
func (m *Manager) YTDLP() string { return m.find(m.YTDLPPath, "yt-dlp") }

// FFmpeg returns the path of ffmpeg, or "".
func (m *Manager) FFmpeg() string { return m.find(m.FFmpegPath, "ffmpeg") }

// JSRuntime returns the JavaScript runtime yt-dlp should use as "name:path", or "".
func (m *Manager) JSRuntime() string {
	for _, name := range []string{"deno", "node"} {
		if p := m.find("", name); p != "" {
			return name + ":" + p
		}
	}
	return ""
}

func (m *Manager) find(configured, name string) string {
	if configured != "" {
		return configured
	}
	if p := m.managed(name); isFile(p) {
		return p
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

func (m *Manager) managed(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(m.Dir, name)
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// Install downloads the latest yt-dlp and Deno into Dir.
func (m *Manager) Install(ctx context.Context) error {
	if _, err := m.UpdateYTDLP(ctx); err != nil {
		return fmt.Errorf("installing yt-dlp: %w", err)
	}
	if err := m.installDeno(ctx); err != nil {
		return fmt.Errorf("installing deno: %w", err)
	}
	return nil
}

// UpdateYTDLP installs the latest yt-dlp into Dir unless the one in use is
// already identical to it. It reports whether anything changed.
func (m *Manager) UpdateYTDLP(ctx context.Context) (bool, error) {
	asset, err := ytdlpAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return false, err
	}
	sums, err := download(ctx, ytdlpRelease+"SHA2-256SUMS")
	if err != nil {
		return false, err
	}
	want, err := findSum(sums, asset)
	if err != nil {
		return false, err
	}
	if have, err := hashFile(m.YTDLP()); err == nil && have == want {
		return false, nil
	}
	data, err := verified(ctx, ytdlpRelease+asset, want)
	if err != nil {
		return false, err
	}
	return true, writeExecutable(m.managed("yt-dlp"), data)
}

// KeepUpdated checks for a new yt-dlp now and then daily, until ctx is done.
func (m *Manager) KeepUpdated(ctx context.Context) {
	for {
		changed, err := m.UpdateYTDLP(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			m.Log.Warn("could not update yt-dlp", "err", err)
		case changed:
			m.Log.Info("updated yt-dlp", "path", m.YTDLP())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

func (m *Manager) installDeno(ctx context.Context) error {
	target, err := denoTarget(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	asset := "deno-" + target + ".zip"
	sums, err := download(ctx, denoRelease+asset+".sha256sum")
	if err != nil {
		return err
	}
	want := sha256Hex.Find(sums) // the file covers one asset, in varying formats
	if want == nil {
		return errors.New("no checksum published for " + asset)
	}
	data, err := verified(ctx, denoRelease+asset, strings.ToLower(string(want)))
	if err != nil {
		return err
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range archive.File {
		if f.Name != "deno" && f.Name != "deno.exe" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		defer r.Close()
		bin, err := io.ReadAll(io.LimitReader(r, maxDownload))
		if err != nil {
			return err
		}
		return writeExecutable(m.managed("deno"), bin)
	}
	return errors.New("deno is not in the archive")
}

func ytdlpAsset(goos, goarch string) (string, error) {
	name, ok := map[string]string{
		"linux/amd64":   "yt-dlp_linux",
		"linux/arm64":   "yt-dlp_linux_aarch64",
		"darwin/amd64":  "yt-dlp_macos",
		"darwin/arm64":  "yt-dlp_macos",
		"windows/amd64": "yt-dlp.exe",
		"windows/arm64": "yt-dlp_arm64.exe",
	}[goos+"/"+goarch]
	if !ok {
		return "", fmt.Errorf("no download for %s/%s, install it yourself", goos, goarch)
	}
	return name, nil
}

func denoTarget(goos, goarch string) (string, error) {
	arch, okArch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[goarch]
	system, okOS := map[string]string{
		"linux": "unknown-linux-gnu", "darwin": "apple-darwin", "windows": "pc-windows-msvc",
	}[goos]
	if !okArch || !okOS {
		return "", fmt.Errorf("no download for %s/%s, install it yourself", goos, goarch)
	}
	return arch + "-" + system, nil
}

var sha256Hex = regexp.MustCompile(`\b[0-9a-fA-F]{64}\b`)

// findSum returns the checksum of name in the output format of sha256sum.
func findSum(sums []byte, name string) (string, error) {
	for line := range strings.Lines(string(sums)) {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", errors.New("no checksum published for " + name)
}

func verified(ctx context.Context, url, want string) ([]byte, error) {
	data, err := download(ctx, url)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("checksum mismatch for %s: got %s, want %s", url, got, want)
	}
	return data, nil
}

func download(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxDownload))
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// writeExecutable replaces path in one step, so a running bot never sees half a file.
func writeExecutable(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
