// Package service provides the business logic layer including store, matcher, and coordinator services.
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Record wraps a raw JSON value with metadata
type Record struct {
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// Store is a thread-safe, file-persisted key-value store
type Store struct {
	mu      sync.RWMutex
	path    string
	data    map[string]Record
	dirty   bool
	flushCh chan struct{}
}

// NewStore loads (or creates) a store at the given file path.
// The store's background flush worker stops when ctx is cancelled.
func NewStore(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, fmt.Errorf("store: mkdir: %w", err)
	}

	s := &Store{
		path:    path,
		data:    make(map[string]Record),
		flushCh: make(chan struct{}, 1),
	}

	if err := s.load(); err != nil {
		return nil, err
	}

	go s.flushWorker(ctx)
	return s, nil
}

// Set stores a value under the given key (value must be JSON-serialisable)
func (s *Store) Set(key string, value interface{}) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("store: marshal: %w", err)
	}
	s.mu.Lock()
	s.data[key] = Record{Key: key, Value: raw, UpdatedAt: time.Now()}
	s.dirty = true
	s.mu.Unlock()
	s.scheduleFlush()
	return nil
}

// Get retrieves a record and unmarshals it into dst
func (s *Store) Get(key string, dst interface{}) (bool, error) {
	s.mu.RLock()
	rec, ok := s.data[key]
	s.mu.RUnlock()
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal(rec.Value, dst); err != nil {
		return true, fmt.Errorf("store: unmarshal: %w", err)
	}
	return true, nil
}

// Delete removes a key from the store
func (s *Store) Delete(key string) {
	s.mu.Lock()
	delete(s.data, key)
	s.dirty = true
	s.mu.Unlock()
	s.scheduleFlush()
}

// Keys returns all keys with the given prefix
func (s *Store) Keys(prefix string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0)
	for k := range s.data {
		if len(prefix) == 0 || len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			out = append(out, k)
		}
	}
	return out
}

// Flush forces an immediate write to disk
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeLocked()
}

// Close flushes and closes the store
func (s *Store) Close() error {
	return s.Flush()
}

// --- internals ---

func (s *Store) load() error {
	f, err := os.Open(s.path)
	if os.IsNotExist(err) {
		return nil // fresh store
	}
	if err != nil {
		return fmt.Errorf("store: open: %w", err)
	}
	defer f.Close()

	var records []Record
	if err := json.NewDecoder(f).Decode(&records); err != nil {
		return fmt.Errorf("store: decode: %w", err)
	}
	for _, r := range records {
		s.data[r.Key] = r
	}
	return nil
}

func (s *Store) writeLocked() error {
	if !s.dirty {
		return nil
	}
	records := make([]Record, 0, len(s.data))
	for _, r := range s.data {
		records = append(records, r)
	}

	tmp := s.path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("store: create tmp: %w", err)
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(records); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("store: encode: %w", err)
	}
	f.Close()

	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("store: rename: %w", err)
	}
	s.dirty = false
	return nil
}

func (s *Store) scheduleFlush() {
	select {
	case s.flushCh <- struct{}{}:
	default:
	}
}

func (s *Store) flushWorker(ctx context.Context) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			// Final flush on shutdown
			s.mu.Lock()
			s.writeLocked()
			s.mu.Unlock()
			return
		case <-s.flushCh:
			s.mu.Lock()
			s.writeLocked()
			s.mu.Unlock()
		case <-ticker.C:
			s.mu.Lock()
			s.writeLocked()
			s.mu.Unlock()
		}
	}
}
