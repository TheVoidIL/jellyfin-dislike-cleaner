package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/state"
)

// Stats holds runtime polling telemetry exposed on /healthz and /status.
type Stats struct {
	mu           sync.RWMutex
	startedAt    time.Time
	dryRun       bool
	lastPollAt   time.Time
	lastPollErr  string
	totalDeleted int
	lastScanned  int
}

// NewStats initializes a thread-safe Stats collector.
func NewStats(dryRun bool) *Stats {
	return &Stats{
		startedAt: time.Now().UTC(),
		dryRun:    dryRun,
	}
}

// UpdatePoll records the outcome of the latest poll cycle.
func (s *Stats) UpdatePoll(scanned, deleted int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastPollAt = time.Now().UTC()
	s.lastScanned = scanned
	s.totalDeleted += deleted
	if err != nil {
		s.lastPollErr = err.Error()
	} else {
		s.lastPollErr = ""
	}
}

func (s *Stats) snapshot() (startedAt, lastPollAt time.Time, dryRun bool, lastErr string, scanned, totalDeleted int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.startedAt, s.lastPollAt, s.dryRun, s.lastPollErr, s.lastScanned, s.totalDeleted
}

// NewHandler builds the local HTTP handler for health checks, status inspection, and webhook triggers.
func NewHandler(store *state.Store, stats *Stats, webhookSecret string, triggerFn func() bool) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		startedAt, lastPollAt, dryRun, lastErr, scanned, totalDeleted := stats.snapshot()
		pending, _ := store.Snapshot()
		status := "ok"
		if lastErr != "" {
			status = "degraded"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":        status,
			"dry_run":       dryRun,
			"uptime_sec":    int(time.Since(startedAt).Seconds()),
			"last_poll_at":  lastPollAt,
			"last_error":    lastErr,
			"last_scanned":  scanned,
			"pending_count": len(pending),
			"total_deleted": totalDeleted,
		})
	})

	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		startedAt, lastPollAt, dryRun, lastErr, scanned, totalDeleted := stats.snapshot()
		pending, events := store.Snapshot()
		writeJSON(w, http.StatusOK, map[string]any{
			"started_at":    startedAt,
			"dry_run":       dryRun,
			"last_poll_at":  lastPollAt,
			"last_error":    lastErr,
			"last_scanned":  scanned,
			"total_deleted": totalDeleted,
			"pending":       pending,
			"recent_events": events,
		})
	})

	triggerHandler := func(w http.ResponseWriter, r *http.Request) {
		if webhookSecret != "" && !authorizedWebhook(r, webhookSecret) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		queued := triggerFn()
		writeJSON(w, http.StatusAccepted, map[string]any{
			"accepted": true,
			"queued":   queued,
		})
	}
	mux.HandleFunc("POST /webhook", triggerHandler)
	mux.HandleFunc("POST /trigger", triggerHandler)

	return mux
}

func authorizedWebhook(r *http.Request, secret string) bool {
	if h := strings.TrimSpace(r.Header.Get("X-Webhook-Secret")); h != "" {
		return subtle.ConstantTimeCompare([]byte(h), []byte(secret)) == 1
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		token := strings.TrimSpace(auth[len("bearer "):])
		return subtle.ConstantTimeCompare([]byte(token), []byte(secret)) == 1
	}
	return false
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// Start runs the HTTP server until ctx is cancelled.
func Start(ctx context.Context, addr string, handler http.Handler) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		return err
	}
}
