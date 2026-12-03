package safety

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/config"
)

func TestMapJellyfinPathAndPrefixBoundaries(t *testing.T) {
	root := t.TempDir()
	moviesRoot := filepath.Join(root, "Movies")
	tvRoot := filepath.Join(root, "TV")
	if err := os.MkdirAll(moviesRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tvRoot, 0755); err != nil {
		t.Fatal(err)
	}

	v, err := NewValidator([]config.PathMapping{
		{JellyfinPrefix: "/media/Movies", LocalPrefix: moviesRoot},
		{JellyfinPrefix: "/media/TV", LocalPrefix: tvRoot},
	}, []string{moviesRoot, tvRoot})
	if err != nil {
		t.Fatal(err)
	}

	got, err := v.MapJellyfinPath("/media/Movies/Alien (1979)/Alien.mkv")
	if err != nil {
		t.Fatalf("unexpected map error: %v", err)
	}
	want := filepath.Join(moviesRoot, "Alien (1979)", "Alien.mkv")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}

	// Reject traversal segments and unmapped prefixes.
	badInputs := []string{
		"",
		"relative/path.mkv",
		"/media/Movies/../../etc/passwd",
		"/media/Movies2/Other.mkv",
		"/music/Song.mp3",
		"/media/Movies", // allowed root itself!
	}
	for _, in := range badInputs {
		if mapped, err := v.MapJellyfinPath(in); err == nil {
			t.Fatalf("expected error for %q, got mapped=%q", in, mapped)
		}
	}
}

func TestEnsureAllowedTargetBlocksSymlinkEscapeAndRoot(t *testing.T) {
	base := t.TempDir()
	allowed := filepath.Join(base, "allowed")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(allowed, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0755); err != nil {
		t.Fatal(err)
	}

	secretFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	validFile := filepath.Join(allowed, "Movie.mkv")
	if err := os.WriteFile(validFile, []byte("vid"), 0600); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(allowed, "escape.mkv")
	if err := os.Symlink(secretFile, escapeLink); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks require Developer Mode or elevated privilege on Windows: %v", err)
		}
		t.Fatal(err)
	}
	escapeDir := filepath.Join(allowed, "escape_dir")
	if err := os.Symlink(outside, escapeDir); err != nil {
		t.Fatal(err)
	}

	v, err := NewValidator([]config.PathMapping{
		{JellyfinPrefix: "/media/Movies", LocalPrefix: allowed},
	}, []string{allowed})
	if err != nil {
		t.Fatal(err)
	}

	if root, clean, err := v.EnsureAllowedTarget(validFile); err != nil || root != allowed || clean != validFile {
		t.Fatalf("valid file failed: root=%q clean=%q err=%v", root, clean, err)
	}
	if _, _, err := v.EnsureAllowedTarget(allowed); err == nil {
		t.Fatalf("expected error when targeting allowed root itself")
	}
	if _, _, err := v.EnsureAllowedTarget(escapeLink); err == nil {
		t.Fatalf("expected error for symlink pointing outside allowed root")
	}
	if _, _, err := v.EnsureAllowedTarget(filepath.Join(escapeDir, "secret.txt")); err == nil {
		t.Fatalf("expected error for file inside symlinked directory escaping allowed root")
	}
}

func TestDepthUnderRoot(t *testing.T) {
	d0, err := DepthUnderRoot("/media/TV", "/media/TV")
	if err != nil || d0 != 0 {
		t.Fatalf("expected depth 0, got %d err=%v", d0, err)
	}
	d1, err := DepthUnderRoot("/media/TV", "/media/TV/Banshee")
	if err != nil || d1 != 1 {
		t.Fatalf("expected depth 1, got %d err=%v", d1, err)
	}
	d3, err := DepthUnderRoot("/media/TV", "/media/TV/Banshee/Season 1/ep1.mkv")
	if err != nil || d3 != 3 {
		t.Fatalf("expected depth 3, got %d err=%v", d3, err)
	}
}
