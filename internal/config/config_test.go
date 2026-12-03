package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func clearTestEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"JELLYFIN_URL", "JELLYFIN_API_KEY", "JELLYFIN_USERS", "ITEM_TYPES",
		"PATH_MAPPINGS", "ALLOWED_ROOTS", "DRY_RUN", "GRACE_PERIOD", "POLL_INTERVAL",
		"REQUEST_TIMEOUT", "MATCH_LIKES_FALSE", "MAX_RATING_THRESHOLD", "SKIP_FAVORITES",
		"ALLOW_SERIES_DELETE", "DELETE_EMPTY_SEASON_DIRS", "DELETE_EMPTY_SERIES_DIRS",
		"REFRESH_LIBRARY", "STATE_FILE", "HTTP_ADDR", "ALLOW_NON_LOOPBACK_HTTP",
		"WEBHOOK_SECRET", "NOTIFY_URL", "LOG_FORMAT", "LOG_LEVEL",
	}
	for _, k := range keys {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func TestLoadFromEnvFileAndOverrides(t *testing.T) {
	clearTestEnv(t)
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	moviesDir := filepath.Join(dir, "Movies")
	tvDir := filepath.Join(dir, "TV")
	content := "# Sample env\n" +
		"JELLYFIN_URL=http://127.0.0.1:8096/\n" +
		"JELLYFIN_API_KEY=secret-from-file\n" +
		"JELLYFIN_USERS=alice, bob\n" +
		"PATH_MAPPINGS=/media/Movies=" + moviesDir + ",/media/TV=" + tvDir + "\n" +
		"ALLOWED_ROOTS=" + moviesDir + "," + tvDir + "\n" +
		"DRY_RUN=false\n" +
		"GRACE_PERIOD=90s\n"
	err := os.WriteFile(envPath, []byte(content), 0600)
	if err != nil {
		t.Fatal(err)
	}

	// OS env overrides .env file.
	t.Setenv("DRY_RUN", "true")

	cfg, err := Load("", envPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.JellyfinURL != "http://127.0.0.1:8096" {
		t.Fatalf("unexpected url: %q", cfg.JellyfinURL)
	}
	if !cfg.DryRun {
		t.Fatalf("expected OS env DRY_RUN=true to override .env file")
	}
	if cfg.GracePeriod != 90*time.Second {
		t.Fatalf("unexpected grace period: %v", cfg.GracePeriod)
	}
	if len(cfg.TargetUsers) != 2 || cfg.TargetUsers[0] != "alice" || cfg.TargetUsers[1] != "bob" {
		t.Fatalf("unexpected users: %#v", cfg.TargetUsers)
	}
}

func TestRejectsNonLoopbackAndRootAllowedRoots(t *testing.T) {
	clearTestEnv(t)
	t.Setenv("JELLYFIN_URL", "http://127.0.0.1:8096")
	t.Setenv("JELLYFIN_API_KEY", "test-key")
	t.Setenv("JELLYFIN_USERS", "alice")
	rootDir := string(filepath.Separator)
	t.Setenv("PATH_MAPPINGS", "/media/Movies="+filepath.Join(t.TempDir(), "Movies"))
	t.Setenv("ALLOWED_ROOTS", rootDir)
	t.Setenv("HTTP_ADDR", "0.0.0.0:8098")

	if _, err := Load("", ""); err == nil {
		t.Fatalf("expected validation error for root ALLOWED_ROOTS and 0.0.0.0 HTTP_ADDR")
	}
}
