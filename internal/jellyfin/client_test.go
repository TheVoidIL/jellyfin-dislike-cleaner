package jellyfin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func boolPtr(b bool) *bool        { return &b }
func floatPtr(f float64) *float64 { return &f }

func TestIsDislikedEvaluation(t *testing.T) {
	policy := DislikePolicy{
		MatchLikesFalse:    true,
		MaxRatingThreshold: 2.0,
		SkipFavorites:      true,
	}

	cases := []struct {
		name   string
		ud     *UserData
		want   bool
		reason string
	}{
		{"nil userdata", nil, false, ""},
		{"likes nil neutral", &UserData{Likes: nil, IsFavorite: false}, false, ""},
		{"likes true", &UserData{Likes: boolPtr(true)}, false, ""},
		{"likes false", &UserData{Likes: boolPtr(false)}, true, "likes=false"},
		{"likes false but favorite skipped", &UserData{Likes: boolPtr(false), IsFavorite: true}, false, ""},
		{"low rating triggers", &UserData{Rating: floatPtr(1.0)}, true, "rating=1.0"},
		{"high rating ignored", &UserData{Rating: floatPtr(8.0)}, false, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := IsDisliked(MediaItem{UserData: tc.ud}, policy)
			if got != tc.want || reason != tc.reason {
				t.Fatalf("got (%v, %q), want (%v, %q)", got, reason, tc.want, tc.reason)
			}
		})
	}
}

func TestClientResolveUsersListAndRefresh(t *testing.T) {
	var refreshed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "tok-123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/Users":
			_ = json.NewEncoder(w).Encode([]User{
				{ID: "B59D816F-4D71-43E9-B70D-7C927B78331E", Name: "Alice"},
			})
		case "/Items":
			_ = json.NewEncoder(w).Encode(itemsResponse{
				TotalRecordCount: 2,
				Items: []MediaItem{
					{ID: "1", Name: "Neutral Movie", Type: "Movie", Path: "/media/Movies/A.mkv", UserData: &UserData{Likes: nil}},
					{ID: "2", Name: "Bad Movie", Type: "Movie", Path: "/media/Movies/B.mkv", UserData: &UserData{Likes: boolPtr(false)}},
				},
			})
		case "/Library/Refresh":
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			refreshed.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok-123", 5*time.Second)
	users, err := c.ResolveUsers(context.Background(), []string{"alice"})
	if err != nil || len(users) != 1 {
		t.Fatalf("ResolveUsers failed: users=%v err=%v", users, err)
	}
	items, err := c.ListItemsForUser(context.Background(), users[0].ID, []string{"Movie", "Episode"})
	if err != nil || len(items) != 2 {
		t.Fatalf("ListItemsForUser failed: len=%d err=%v", len(items), err)
	}
	if err := c.TriggerLibraryRefresh(context.Background()); err != nil {
		t.Fatalf("TriggerLibraryRefresh failed: %v", err)
	}
	if refreshed.Load() != 1 {
		t.Fatalf("expected 1 refresh call, got %d", refreshed.Load())
	}
}
