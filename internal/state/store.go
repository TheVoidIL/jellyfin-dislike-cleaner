package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// PendingEntry tracks a disliked item awaiting its grace period before deletion.
type PendingEntry struct {
	Key         string    `json:"key"`
	UserID      string    `json:"user_id"`
	UserName    string    `json:"user_name"`
	ItemID      string    `json:"item_id"`
	ItemName    string    `json:"item_name"`
	ItemType    string    `json:"item_type"`
	Reason      string    `json:"reason"`
	Path        string    `json:"path"`
	FirstSeenAt time.Time `json:"first_seen_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
}

// ActionEvent records a completed deletion, dry-run simulation, cancellation, or error.
type ActionEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Action    string    `json:"action"`
	ItemID    string    `json:"item_id,omitempty"`
	ItemName  string    `json:"item_name,omitempty"`
	ItemType  string    `json:"item_type,omitempty"`
	User      string    `json:"user,omitempty"`
	Detail    string    `json:"detail,omitempty"`
}

type persistedData struct {
	Pending map[string]PendingEntry `json:"pending"`
	Events  []ActionEvent           `json:"events,omitempty"`
}

// Store persists grace-period state and a bounded recent-action history.
type Store struct {
	mu        sync.Mutex
	filePath  string
	maxEvents int
	data      persistedData
}

// Open loads or initializes state from filePath.
func Open(filePath string) (*Store, error) {
	s := &Store{
		filePath:  filePath,
		maxEvents: 50,
		data: persistedData{
			Pending: make(map[string]PendingEntry),
		},
	}
	if filePath == "" {
		return s, nil
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	if len(raw) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(raw, &s.data); err != nil {
		return nil, err
	}
	if s.data.Pending == nil {
		s.data.Pending = make(map[string]PendingEntry)
	}
	return s, nil
}

// TrackPending inserts or updates a disliked item in the grace-period queue and returns
// its entry along with whether this is the first time it was observed.
func (s *Store) TrackPending(entry PendingEntry, now time.Time) (PendingEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.data.Pending[entry.Key]
	if ok {
		existing.LastSeenAt = now
		existing.Reason = entry.Reason
		existing.Path = entry.Path
		existing.ItemName = entry.ItemName
		s.data.Pending[entry.Key] = existing
		return existing, false
	}
	entry.FirstSeenAt = now
	entry.LastSeenAt = now
	s.data.Pending[entry.Key] = entry
	return entry, true
}

// RemovePending deletes a key from the pending queue, returning the removed entry if present.
func (s *Store) RemovePending(key string) (PendingEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.data.Pending[key]
	if ok {
		delete(s.data.Pending, key)
	}
	return existing, ok
}

// PendingKeys returns a copy of all pending keys.
func (s *Store) PendingKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	keys := make([]string, 0, len(s.data.Pending))
	for k := range s.data.Pending {
		keys = append(keys, k)
	}
	return keys
}

// RecordEvent appends an action event to the bounded history.
func (s *Store) RecordEvent(ev ActionEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.data.Events = append(s.data.Events, ev)
	if len(s.data.Events) > s.maxEvents {
		s.data.Events = append([]ActionEvent(nil), s.data.Events[len(s.data.Events)-s.maxEvents:]...)
	}
}

// Snapshot returns a thread-safe copy of pending entries and recent events.
func (s *Store) Snapshot() ([]PendingEntry, []ActionEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pending := make([]PendingEntry, 0, len(s.data.Pending))
	for _, p := range s.data.Pending {
		pending = append(pending, p)
	}
	events := make([]ActionEvent, len(s.data.Events))
	copy(events, s.data.Events)
	return pending, events
}

// Save atomically persists state to disk.
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.filePath == "" {
		return nil
	}
	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, s.filePath)
}
