package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStoreLifecycleAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	e, first := s.TrackPending(PendingEntry{
		Key: "u1:item1", UserID: "u1", UserName: "alice",
		ItemID: "item1", ItemName: "Movie A", ItemType: "Movie", Reason: "likes=false",
	}, t0)
	if !first || !e.FirstSeenAt.Equal(t0) {
		t.Fatalf("unexpected first track: first=%v entry=%+v", first, e)
	}

	t1 := t0.Add(30 * time.Second)
	e2, first2 := s.TrackPending(PendingEntry{
		Key: "u1:item1", UserID: "u1", UserName: "alice",
		ItemID: "item1", ItemName: "Movie A", ItemType: "Movie", Reason: "likes=false",
	}, t1)
	if first2 || !e2.FirstSeenAt.Equal(t0) || !e2.LastSeenAt.Equal(t1) {
		t.Fatalf("expected preserved FirstSeenAt, got %+v", e2)
	}

	s.RecordEvent(ActionEvent{Timestamp: t1, Action: "queued", ItemID: "item1", ItemName: "Movie A"})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pending, events := reloaded.Snapshot()
	if len(pending) != 1 || len(events) != 1 {
		t.Fatalf("unexpected reloaded counts: pending=%d events=%d", len(pending), len(events))
	}
}
