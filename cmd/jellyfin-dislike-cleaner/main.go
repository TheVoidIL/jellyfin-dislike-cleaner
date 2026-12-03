package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/app"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/config"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/jellyfin"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/safety"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/server"
	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/state"
)

var version = "dev"

func main() {
	var (
		configPath     = flag.String("config", "", "Optional path to JSON config file")
		envFile        = flag.String("env-file", "", "Optional path to .env file")
		once           = flag.Bool("once", false, "Run a single poll cycle and exit")
		forceDryRun    = flag.Bool("dry-run", false, "Force dry-run mode regardless of config")
		showVersion    = flag.Bool("version", false, "Print version and exit")
		healthcheckURL = flag.String("healthcheck", "", "Probe healthcheck URL and exit 0 if HTTP 200")
	)
	flag.Parse()

	if *showVersion {
		fmt.Printf("jellyfin-dislike-cleaner %s\n", version)
		return
	}

	if *healthcheckURL != "" {
		os.Exit(runHealthcheck(*healthcheckURL))
	}

	cfg, err := config.Load(*configPath, *envFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		os.Exit(1)
	}
	if *forceDryRun {
		cfg.DryRun = true
	}

	logger := newLogger(cfg.LogFormat, cfg.LogLevel)

	validator, err := safety.NewValidator(cfg.PathMappings, cfg.AllowedRoots)
	if err != nil {
		logger.Error("path safety setup failed", "error", err)
		os.Exit(1)
	}

	store, err := state.Open(cfg.StateFile)
	if err != nil {
		logger.Error("state store open failed", "state_file", cfg.StateFile, "error", err)
		os.Exit(1)
	}

	jf := jellyfin.NewClient(cfg.JellyfinURL, cfg.JellyfinAPIKey, cfg.RequestTimeout)
	stats := server.NewStats(cfg.DryRun)
	runner := app.NewRunner(cfg, jf, validator, store, stats, logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	info, err := jf.Ping(ctx)
	if err != nil {
		logger.Warn("initial Jellyfin ping failed (will retry on poll)", "jellyfin_url", cfg.JellyfinURL, "error", err)
	} else {
		logger.Info("connected to Jellyfin",
			"server_name", info.ServerName,
			"jellyfin_version", info.Version,
		)
	}

	logger.Info("starting jellyfin-dislike-cleaner",
		"version", version,
		"jellyfin_url", cfg.JellyfinURL,
		"users", cfg.TargetUsers,
		"item_types", cfg.ItemTypes,
		"allowed_roots", cfg.AllowedRoots,
		"dry_run", cfg.DryRun,
		"grace_period", cfg.GracePeriod.String(),
		"poll_interval", cfg.PollInterval.String(),
		"allow_series_delete", cfg.AllowSeriesDelete,
		"delete_empty_season_dirs", cfg.DeleteEmptySeasonDirs,
		"delete_empty_series_dirs", cfg.DeleteEmptySeriesDirs,
		"http_addr", cfg.HTTPAddr,
	)

	if *once {
		if err := runner.RunOnce(ctx); err != nil {
			logger.Error("poll cycle failed", "error", err)
			os.Exit(1)
		}
		return
	}

	triggerCh := make(chan struct{}, 1)
	if cfg.HTTPAddr != "" {
		handler := server.NewHandler(store, stats, cfg.WebhookSecret, func() bool {
			select {
			case triggerCh <- struct{}{}:
				return true
			default:
				return false
			}
		})
		go func() {
			if err := server.Start(ctx, cfg.HTTPAddr, handler); err != nil {
				logger.Error("local HTTP server stopped with error", "addr", cfg.HTTPAddr, "error", err)
			}
		}()
	}

	if err := runner.RunOnce(ctx); err != nil {
		logger.Warn("initial poll cycle failed", "error", err)
	}

	ticker := time.NewTicker(cfg.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("shutting down gracefully")
			if err := store.Save(); err != nil {
				logger.Error("failed saving state on shutdown", "error", err)
			}
			return
		case <-ticker.C:
			if err := runner.RunOnce(ctx); err != nil {
				logger.Warn("poll cycle failed", "error", err)
			}
		case <-triggerCh:
			logger.Info("running immediate poll triggered via webhook")
			if err := runner.RunOnce(ctx); err != nil {
				logger.Warn("triggered poll cycle failed", "error", err)
			}
		}
	}
}

func runHealthcheck(targetURL string) int {
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(targetURL)
	if err != nil {
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return 0
	}
	return 1
}

func newLogger(format, level string) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	if format == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}
