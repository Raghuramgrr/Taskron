package service

import (
	"context"
	"testing"
)

type testVal struct {
	Name  string
	Count int
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := NewStore(ctx, t.TempDir()+"/test.db")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return s
}

func TestStore_SetAndGet(t *testing.T) {
	s := newTestStore(t)
	if err := s.Set("k1", testVal{"hello", 42}); err != nil {
		t.Fatal(err)
	}
	var got testVal
	ok, err := s.Get("k1", &got)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected key to exist")
	}
	if got.Name != "hello" || got.Count != 42 {
		t.Errorf("unexpected value: %+v", got)
	}
}

func TestStore_GetMissing_ReturnsFalse(t *testing.T) {
	s := newTestStore(t)
	var got testVal
	ok, err := s.Get("nonexistent", &got)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("expected ok=false for missing key")
	}
}

func TestStore_Delete_RemovesKey(t *testing.T) {
	s := newTestStore(t)
	s.Set("k1", testVal{"to-delete", 1})
	s.Delete("k1")
	var got testVal
	ok, _ := s.Get("k1", &got)
	if ok {
		t.Error("key should have been deleted")
	}
}

func TestStore_Keys_WithPrefix(t *testing.T) {
	s := newTestStore(t)
	s.Set("job:1", testVal{"a", 1})
	s.Set("job:2", testVal{"b", 2})
	s.Set("node:1", testVal{"c", 3})

	keys := s.Keys("job:")
	if len(keys) != 2 {
		t.Errorf("expected 2 job keys, got %d", len(keys))
	}
	for _, k := range keys {
		if k[:4] != "job:" {
			t.Errorf("unexpected key: %s", k)
		}
	}
}

func TestStore_Keys_EmptyPrefix_ReturnsAll(t *testing.T) {
	s := newTestStore(t)
	s.Set("a", testVal{})
	s.Set("b", testVal{})
	s.Set("c", testVal{})

	if len(s.Keys("")) != 3 {
		t.Errorf("expected 3 keys, got %d", len(s.Keys("")))
	}
}

func TestStore_PersistsAcrossRestart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	dbPath := dir + "/data.db"

	s1, err := NewStore(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	s1.Set("persistent", testVal{"survives", 99})
	s1.Flush()
	cancel() // stop first instance

	// New store instance from same file
	ctx2, cancel2 := context.WithCancel(context.Background())
	t.Cleanup(cancel2)
	s2, err := NewStore(ctx2, dbPath)
	if err != nil {
		t.Fatal(err)
	}

	var got testVal
	ok, err := s2.Get("persistent", &got)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("data did not survive restart")
	}
	if got.Name != "survives" || got.Count != 99 {
		t.Errorf("unexpected value after restart: %+v", got)
	}
}
