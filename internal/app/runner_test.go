package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/config"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/jellyfin"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/safety"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/server"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/state"
)

func boolPtr(b bool) *bool { return &b }

func TestRunnerGracePeriodDeletionAndRefresh(t *testing.T) {
	base := t.TempDir()
	moviesRoot := filepath.Join(base, "Movies")
	movieDir := filepath.Join(moviesRoot, "Bad Movie (2025)")
	movieFile := filepath.Join(movieDir, "Bad.Movie.2025.mkv")
	movieSub := filepath.Join(movieDir, "Bad.Movie.2025.en.srt")
	for _, p := range []string{movieFile, movieSub} {
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("data"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	disliked := true
	var refreshCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Users":
			_ = json.NewEncoder(w).Encode([]jellyfin.User{{ID: "u1", Name: "Alice"}})
		case "/Items":
			mu.Lock()
			isDisliked := disliked
			mu.Unlock()
			var likes *bool
			if isDisliked {
				likes = boolPtr(false)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TotalRecordCount": 1,
				"Items": []jellyfin.MediaItem{
					{
						ID:   "m1",
						Name: "Bad Movie",
						Type: "Movie",
						Path: "/media/Movies/Bad Movie (2025)/Bad.Movie.2025.mkv",
						UserData: &jellyfin.UserData{
							Likes: likes,
						},
					},
				},
			})
		case "/Library/Refresh":
			refreshCalls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.JellyfinURL = srv.URL
	cfg.JellyfinAPIKey = "test-token"
	cfg.TargetUsers = []string{"Alice"}
	cfg.PathMappings = []config.PathMapping{{JellyfinPrefix: "/media/Movies", LocalPrefix: moviesRoot}}
	cfg.AllowedRoots = []string{moviesRoot}
	cfg.DryRun = false
	cfg.GracePeriod = 60 * time.Second
	cfg.StateFile = filepath.Join(base, "state.json")

	v, err := safety.NewValidator(cfg.PathMappings, cfg.AllowedRoots)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	stats := server.NewStats(cfg.DryRun)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	jf := jellyfin.NewClient(cfg.JellyfinURL, cfg.JellyfinAPIKey, 5*time.Second)

	r := NewRunner(cfg, jf, v, st, stats, logger)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	r.nowFn = func() time.Time { return now }

	// Poll 1: queued into grace period, NOT deleted yet.
	if err := r.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(movieDir); err != nil {
		t.Fatalf("movieDir should still exist during grace period: %v", err)
	}
	if refreshCalls.Load() != 0 {
		t.Fatalf("expected 0 refreshes before grace period")
	}

	// User clears dislike before grace period expires -> cancelled!
	mu.Lock()
	disliked = false
	mu.Unlock()
	now = now.Add(30 * time.Second)
	if err := r.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	pending, _ := st.Snapshot()
	if len(pending) != 0 {
		t.Fatalf("expected pending queue cleared after dislike removal, got %d", len(pending))
	}

	// Dislike again, wait full grace period -> deleted & library refreshed!
	mu.Lock()
	disliked = true
	mu.Unlock()
	now = now.Add(10 * time.Second)
	if err := r.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(65 * time.Second)
	if err := r.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(movieDir); !os.IsNotExist(err) {
		t.Fatalf("expected movieDir to be deleted after grace period")
	}
	if refreshCalls.Load() != 1 {
		t.Fatalf("expected 1 library refresh, got %d", refreshCalls.Load())
	}
}
