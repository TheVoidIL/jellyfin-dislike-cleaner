package config

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// PathMapping translates a Jellyfin-reported media path prefix into a local filesystem prefix.
type PathMapping struct {
	JellyfinPrefix string `json:"jellyfin_prefix"`
	LocalPrefix    string `json:"local_prefix"`
}

// Config holds all runtime settings for the cleaner daemon.
type Config struct {
	JellyfinURL           string        `json:"jellyfin_url"`
	JellyfinAPIKey        string        `json:"jellyfin_api_key"`
	TargetUsers           []string      `json:"target_users"`
	ItemTypes             []string      `json:"item_types"`
	PathMappings          []PathMapping `json:"path_mappings"`
	AllowedRoots          []string      `json:"allowed_roots"`
	DryRun                bool          `json:"dry_run"`
	GracePeriod           time.Duration `json:"grace_period"`
	PollInterval          time.Duration `json:"poll_interval"`
	RequestTimeout        time.Duration `json:"request_timeout"`
	MatchLikesFalse       bool          `json:"match_likes_false"`
	MaxRatingThreshold    float64       `json:"max_rating_threshold"`
	SkipFavorites         bool          `json:"skip_favorites"`
	AllowSeriesDelete     bool          `json:"allow_series_delete"`
	DeleteEmptySeasonDirs bool          `json:"delete_empty_season_dirs"`
	DeleteEmptySeriesDirs bool          `json:"delete_empty_series_dirs"`
	RefreshLibrary        bool          `json:"refresh_library"`
	StateFile             string        `json:"state_file"`
	HTTPAddr              string        `json:"http_addr"`
	AllowNonLoopbackHTTP  bool          `json:"allow_non_loopback_http"`
	WebhookSecret         string        `json:"webhook_secret"`
	NotifyURL             string        `json:"notify_url"`
	LogFormat             string        `json:"log_format"`
	LogLevel              string        `json:"log_level"`
}

type rawJSONConfig struct {
	JellyfinURL           *string       `json:"jellyfin_url"`
	JellyfinAPIKey        *string       `json:"jellyfin_api_key"`
	TargetUsers           []string      `json:"target_users"`
	ItemTypes             []string      `json:"item_types"`
	PathMappings          []PathMapping `json:"path_mappings"`
	AllowedRoots          []string      `json:"allowed_roots"`
	DryRun                *bool         `json:"dry_run"`
	GracePeriod           *string       `json:"grace_period"`
	PollInterval          *string       `json:"poll_interval"`
	RequestTimeout        *string       `json:"request_timeout"`
	MatchLikesFalse       *bool         `json:"match_likes_false"`
	MaxRatingThreshold    *float64      `json:"max_rating_threshold"`
	SkipFavorites         *bool         `json:"skip_favorites"`
	AllowSeriesDelete     *bool         `json:"allow_series_delete"`
	DeleteEmptySeasonDirs *bool         `json:"delete_empty_season_dirs"`
	DeleteEmptySeriesDirs *bool         `json:"delete_empty_series_dirs"`
	RefreshLibrary        *bool         `json:"refresh_library"`
	StateFile             *string       `json:"state_file"`
	HTTPAddr              *string       `json:"http_addr"`
	AllowNonLoopbackHTTP  *bool         `json:"allow_non_loopback_http"`
	WebhookSecret         *string       `json:"webhook_secret"`
	NotifyURL             *string       `json:"notify_url"`
	LogFormat             *string       `json:"log_format"`
	LogLevel              *string       `json:"log_level"`
}

// Default returns safe baseline configuration defaults.
func Default() Config {
	return Config{
		ItemTypes:             []string{"Movie", "Episode", "Series"},
		DryRun:                true,
		GracePeriod:           60 * time.Second,
		PollInterval:          60 * time.Second,
		RequestTimeout:        15 * time.Second,
		MatchLikesFalse:       true,
		MaxRatingThreshold:    0,
		SkipFavorites:         true,
		AllowSeriesDelete:     false,
		DeleteEmptySeasonDirs: true,
		DeleteEmptySeriesDirs: false,
		RefreshLibrary:        true,
		StateFile:             "./data/state.json",
		HTTPAddr:              "127.0.0.1:8098",
		AllowNonLoopbackHTTP:  false,
		LogFormat:             "text",
		LogLevel:              "info",
	}
}

// Load parses optional JSON config, optional .env file, and environment overrides.
func Load(configPath, envFile string) (Config, error) {
	cfg := Default()

	if envFile != "" {
		if err := loadEnvFile(envFile); err != nil {
			return cfg, fmt.Errorf("load env file %q: %w", envFile, err)
		}
	} else if _, err := os.Stat(".env"); err == nil {
		if err := loadEnvFile(".env"); err != nil {
			return cfg, fmt.Errorf("load default .env: %w", err)
		}
	}

	if configPath != "" {
		if err := applyJSONFile(&cfg, configPath); err != nil {
			return cfg, fmt.Errorf("load json config %q: %w", configPath, err)
		}
	}

	if err := applyEnvOverrides(&cfg); err != nil {
		return cfg, err
	}

	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func loadEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("line %d: expected KEY=VALUE", lineNum)
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		// Real environment variables always win over .env entries.
		if _, exists := os.LookupEnv(k); !exists {
			if err := os.Setenv(k, v); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func applyJSONFile(cfg *Config, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var raw rawJSONConfig
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.JellyfinURL != nil {
		cfg.JellyfinURL = *raw.JellyfinURL
	}
	if raw.JellyfinAPIKey != nil {
		cfg.JellyfinAPIKey = *raw.JellyfinAPIKey
	}
	if len(raw.TargetUsers) > 0 {
		cfg.TargetUsers = raw.TargetUsers
	}
	if len(raw.ItemTypes) > 0 {
		cfg.ItemTypes = raw.ItemTypes
	}
	if len(raw.PathMappings) > 0 {
		cfg.PathMappings = raw.PathMappings
	}
	if len(raw.AllowedRoots) > 0 {
		cfg.AllowedRoots = raw.AllowedRoots
	}
	if raw.DryRun != nil {
		cfg.DryRun = *raw.DryRun
	}
	if raw.GracePeriod != nil {
		d, err := time.ParseDuration(*raw.GracePeriod)
		if err != nil {
			return fmt.Errorf("invalid grace_period: %w", err)
		}
		cfg.GracePeriod = d
	}
	if raw.PollInterval != nil {
		d, err := time.ParseDuration(*raw.PollInterval)
		if err != nil {
			return fmt.Errorf("invalid poll_interval: %w", err)
		}
		cfg.PollInterval = d
	}
	if raw.RequestTimeout != nil {
		d, err := time.ParseDuration(*raw.RequestTimeout)
		if err != nil {
			return fmt.Errorf("invalid request_timeout: %w", err)
		}
		cfg.RequestTimeout = d
	}
	if raw.MatchLikesFalse != nil {
		cfg.MatchLikesFalse = *raw.MatchLikesFalse
	}
	if raw.MaxRatingThreshold != nil {
		cfg.MaxRatingThreshold = *raw.MaxRatingThreshold
	}
	if raw.SkipFavorites != nil {
		cfg.SkipFavorites = *raw.SkipFavorites
	}
	if raw.AllowSeriesDelete != nil {
		cfg.AllowSeriesDelete = *raw.AllowSeriesDelete
	}
	if raw.DeleteEmptySeasonDirs != nil {
		cfg.DeleteEmptySeasonDirs = *raw.DeleteEmptySeasonDirs
	}
	if raw.DeleteEmptySeriesDirs != nil {
		cfg.DeleteEmptySeriesDirs = *raw.DeleteEmptySeriesDirs
	}
	if raw.RefreshLibrary != nil {
		cfg.RefreshLibrary = *raw.RefreshLibrary
	}
	if raw.StateFile != nil {
		cfg.StateFile = *raw.StateFile
	}
	if raw.HTTPAddr != nil {
		cfg.HTTPAddr = *raw.HTTPAddr
	}
	if raw.AllowNonLoopbackHTTP != nil {
		cfg.AllowNonLoopbackHTTP = *raw.AllowNonLoopbackHTTP
	}
	if raw.WebhookSecret != nil {
		cfg.WebhookSecret = *raw.WebhookSecret
	}
	if raw.NotifyURL != nil {
		cfg.NotifyURL = *raw.NotifyURL
	}
	if raw.LogFormat != nil {
		cfg.LogFormat = *raw.LogFormat
	}
	if raw.LogLevel != nil {
		cfg.LogLevel = *raw.LogLevel
	}
	return nil
}

func applyEnvOverrides(cfg *Config) error {
	if v, ok := lookupTrimmed("JELLYFIN_URL"); ok {
		cfg.JellyfinURL = v
	}
	if v, ok := lookupTrimmed("JELLYFIN_API_KEY"); ok {
		cfg.JellyfinAPIKey = v
	}
	if v, ok := lookupTrimmed("JELLYFIN_USERS"); ok {
		cfg.TargetUsers = splitCSV(v)
	}
	if v, ok := lookupTrimmed("ITEM_TYPES"); ok {
		cfg.ItemTypes = splitCSV(v)
	}
	if v, ok := lookupTrimmed("PATH_MAPPINGS"); ok {
		mappings, err := parseMappings(v)
		if err != nil {
			return fmt.Errorf("PATH_MAPPINGS: %w", err)
		}
		cfg.PathMappings = mappings
	}
	if v, ok := lookupTrimmed("ALLOWED_ROOTS"); ok {
		cfg.AllowedRoots = splitCSV(v)
	}
	if err := envBool("DRY_RUN", &cfg.DryRun); err != nil {
		return err
	}
	if err := envDuration("GRACE_PERIOD", &cfg.GracePeriod); err != nil {
		return err
	}
	if err := envDuration("POLL_INTERVAL", &cfg.PollInterval); err != nil {
		return err
	}
	if err := envDuration("REQUEST_TIMEOUT", &cfg.RequestTimeout); err != nil {
		return err
	}
	if err := envBool("MATCH_LIKES_FALSE", &cfg.MatchLikesFalse); err != nil {
		return err
	}
	if v, ok := lookupTrimmed("MAX_RATING_THRESHOLD"); ok {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("MAX_RATING_THRESHOLD: %w", err)
		}
		cfg.MaxRatingThreshold = f
	}
	if err := envBool("SKIP_FAVORITES", &cfg.SkipFavorites); err != nil {
		return err
	}
	if err := envBool("ALLOW_SERIES_DELETE", &cfg.AllowSeriesDelete); err != nil {
		return err
	}
	if err := envBool("DELETE_EMPTY_SEASON_DIRS", &cfg.DeleteEmptySeasonDirs); err != nil {
		return err
	}
	if err := envBool("DELETE_EMPTY_SERIES_DIRS", &cfg.DeleteEmptySeriesDirs); err != nil {
		return err
	}
	if err := envBool("REFRESH_LIBRARY", &cfg.RefreshLibrary); err != nil {
		return err
	}
	if v, ok := lookupTrimmed("STATE_FILE"); ok {
		cfg.StateFile = v
	}
	if v, ok := os.LookupEnv("HTTP_ADDR"); ok {
		cfg.HTTPAddr = strings.TrimSpace(v)
	}
	if err := envBool("ALLOW_NON_LOOPBACK_HTTP", &cfg.AllowNonLoopbackHTTP); err != nil {
		return err
	}
	if v, ok := os.LookupEnv("WEBHOOK_SECRET"); ok {
		cfg.WebhookSecret = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("NOTIFY_URL"); ok {
		cfg.NotifyURL = strings.TrimSpace(v)
	}
	if v, ok := lookupTrimmed("LOG_FORMAT"); ok {
		cfg.LogFormat = strings.ToLower(v)
	}
	if v, ok := lookupTrimmed("LOG_LEVEL"); ok {
		cfg.LogLevel = strings.ToLower(v)
	}
	return nil
}

// Validate checks all safety invariants and required fields.
func (c *Config) Validate() error {
	var errs []string

	c.JellyfinURL = strings.TrimRight(strings.TrimSpace(c.JellyfinURL), "/")
	if c.JellyfinURL == "" || (!strings.HasPrefix(c.JellyfinURL, "http://") && !strings.HasPrefix(c.JellyfinURL, "https://")) {
		errs = append(errs, "JELLYFIN_URL must be a valid http:// or https:// URL")
	}
	if strings.TrimSpace(c.JellyfinAPIKey) == "" {
		errs = append(errs, "JELLYFIN_API_KEY is required")
	}
	if len(c.TargetUsers) == 0 {
		errs = append(errs, "JELLYFIN_USERS must contain at least one username or user ID")
	}
	if len(c.ItemTypes) == 0 {
		errs = append(errs, "ITEM_TYPES must contain at least one of Movie, Episode, Series")
	}
	for _, t := range c.ItemTypes {
		switch t {
		case "Movie", "Episode", "Series":
		default:
			errs = append(errs, fmt.Sprintf("unsupported item type %q (allowed: Movie, Episode, Series)", t))
		}
	}
	if len(c.PathMappings) == 0 {
		errs = append(errs, "PATH_MAPPINGS must contain at least one jellyfin_prefix=local_prefix entry")
	}
	for i, m := range c.PathMappings {
		jf := path.Clean(strings.TrimSpace(m.JellyfinPrefix))
		loc := filepath.Clean(strings.TrimSpace(m.LocalPrefix))
		if !strings.HasPrefix(jf, "/") || jf == "/" {
			errs = append(errs, fmt.Sprintf("path mapping #%d has invalid jellyfin_prefix %q", i+1, m.JellyfinPrefix))
		}
		if !filepath.IsAbs(loc) || loc == string(filepath.Separator) {
			errs = append(errs, fmt.Sprintf("path mapping #%d has invalid local_prefix %q", i+1, m.LocalPrefix))
		}
		c.PathMappings[i] = PathMapping{JellyfinPrefix: jf, LocalPrefix: loc}
	}
	if len(c.AllowedRoots) == 0 {
		errs = append(errs, "ALLOWED_ROOTS must contain at least one absolute directory path")
	}
	for i, r := range c.AllowedRoots {
		clean := filepath.Clean(strings.TrimSpace(r))
		if !filepath.IsAbs(clean) || clean == string(filepath.Separator) {
			errs = append(errs, fmt.Sprintf("ALLOWED_ROOTS entry %q must be a non-root absolute path", r))
		}
		c.AllowedRoots[i] = clean
	}
	if c.PollInterval <= 0 {
		errs = append(errs, "POLL_INTERVAL must be positive")
	}
	if c.GracePeriod < 0 {
		errs = append(errs, "GRACE_PERIOD cannot be negative")
	}
	if c.RequestTimeout <= 0 {
		errs = append(errs, "REQUEST_TIMEOUT must be positive")
	}
	if !c.MatchLikesFalse && c.MaxRatingThreshold <= 0 {
		errs = append(errs, "at least one dislike condition must be enabled (MATCH_LIKES_FALSE=true or MAX_RATING_THRESHOLD > 0)")
	}
	if c.HTTPAddr != "" && !c.AllowNonLoopbackHTTP {
		host, _, err := net.SplitHostPort(c.HTTPAddr)
		if err != nil {
			errs = append(errs, fmt.Sprintf("invalid HTTP_ADDR %q: %v", c.HTTPAddr, err))
		} else if !isLoopbackHost(host) {
			errs = append(errs, fmt.Sprintf("HTTP_ADDR host %q must be loopback (e.g. 127.0.0.1) unless ALLOW_NON_LOOPBACK_HTTP=true", host))
		}
	}
	switch c.LogFormat {
	case "text", "json":
	default:
		errs = append(errs, fmt.Sprintf("invalid LOG_FORMAT %q (allowed: text, json)", c.LogFormat))
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Sprintf("invalid LOG_LEVEL %q (allowed: debug, info, warn, error)", c.LogLevel))
	}

	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func lookupTrimmed(key string) (string, bool) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return "", false
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return "", false
	}
	return v, true
}

func envBool(key string, dst *bool) error {
	v, ok := lookupTrimmed(key)
	if !ok {
		return nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	*dst = b
	return nil
}

func envDuration(key string, dst *time.Duration) error {
	v, ok := lookupTrimmed(key)
	if !ok {
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	*dst = d
	return nil
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func parseMappings(s string) ([]PathMapping, error) {
	parts := splitCSV(s)
	out := make([]PathMapping, 0, len(parts))
	for _, p := range parts {
		jf, loc, ok := strings.Cut(p, "=")
		if !ok {
			return nil, fmt.Errorf("invalid mapping %q (expected jellyfin_prefix=local_prefix)", p)
		}
		out = append(out, PathMapping{
			JellyfinPrefix: strings.TrimSpace(jf),
			LocalPrefix:    strings.TrimSpace(loc),
		})
	}
	return out, nil
}
