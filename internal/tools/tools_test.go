package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFindPrefersConfiguredThenManagedThenPath(t *testing.T) {
	onPath, dir := t.TempDir(), t.TempDir()
	t.Setenv("PATH", onPath)
	m := &Manager{Dir: dir}
	if got := m.YTDLP(); got != "" {
		t.Errorf("found %q", got)
	}
	exe := filepath.Base(m.managed("yt-dlp"))
	if err := writeExecutable(filepath.Join(onPath, exe), []byte("x")); err != nil {
		t.Fatal(err)
	}
	if got := m.YTDLP(); filepath.Dir(got) != onPath {
		t.Errorf("found %q, want the one on PATH", got)
	}
	if err := writeExecutable(m.managed("yt-dlp"), []byte("x")); err != nil {
		t.Fatal(err)
	}
	if got := m.YTDLP(); filepath.Dir(got) != dir {
		t.Errorf("found %q, want the managed one", got)
	}
	m.YTDLPPath = "/custom"
	if got := m.YTDLP(); got != "/custom" {
		t.Errorf("found %q, want the configured one", got)
	}
}

func TestWriteExecutableReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bin", "tool")
	for _, content := range []string{"old", "new"} {
		if err := writeExecutable(path, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "new" {
		t.Errorf("content %q, err %v", b, err)
	}
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v", st.Mode())
	}
	if left, _ := os.ReadDir(filepath.Dir(path)); len(left) != 1 {
		t.Errorf("temporary files were left behind: %v", left)
	}
}

func TestFindSum(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	sums := []byte("00 yt-dlp\n" + strings.ToUpper(sum) + "  yt-dlp_linux\n11 *yt-dlp.exe\n")
	if got, err := findSum(sums, "yt-dlp_linux"); err != nil || got != sum {
		t.Errorf("got %q, err %v", got, err)
	}
	if got, err := findSum(sums, "yt-dlp.exe"); err != nil || got != "11" {
		t.Errorf("got %q, err %v", got, err)
	}
	if _, err := findSum(sums, "yt-dlp_lin"); err == nil {
		t.Error("matched part of a name")
	}
}

func TestEveryReleasedPlatformHasDownloads(t *testing.T) {
	for _, p := range []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64"} {
		goos, goarch, _ := strings.Cut(p, "/")
		if _, err := ytdlpAsset(goos, goarch); err != nil {
			t.Error(err)
		}
		if _, err := denoTarget(goos, goarch); err != nil {
			t.Error(err)
		}
	}
}
