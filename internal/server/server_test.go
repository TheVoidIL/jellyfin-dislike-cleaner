package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/TheVoidIL/jellyfin-dislike-cleaner/internal/state"
)

func TestHealthzAndWebhookAuth(t *testing.T) {
	store, err := state.Open("")
	if err != nil {
		t.Fatal(err)
	}
	stats := NewStats(true)
	var triggered atomic.Int32
	h := NewHandler(store, stats, "top-secret", func() bool {
		triggered.Add(1)
		return true
	})

	// /healthz returns 200
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["status"] != "ok" {
		t.Fatalf("expected ok, got %v", payload["status"])
	}

	// /webhook without secret -> 401
	req2 := httptest.NewRequest(http.MethodPost, "/webhook", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec2.Code)
	}

	// /webhook with valid secret -> 202
	req3 := httptest.NewRequest(http.MethodPost, "/webhook", nil)
	req3.Header.Set("X-Webhook-Secret", "top-secret")
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusAccepted || triggered.Load() != 1 {
		t.Fatalf("expected 202 and 1 trigger, got code=%d triggers=%d", rec3.Code, triggered.Load())
	}
}
