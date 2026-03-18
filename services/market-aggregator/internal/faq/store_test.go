package faq

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreCRUD(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "faq.json")

	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// Create
	entry, err := store.Create(
		"What is a market?",
		"A market is a venue where participants trade.",
		"definition",
	)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if entry.ID == "" {
		t.Error("expected non-empty ID")
	}

	// List
	entries := store.List()
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}

	// Get
	got, ok := store.Get(entry.ID)
	if !ok {
		t.Fatal("expected to find entry by ID")
	}
	if got.Question != "What is a market?" {
		t.Errorf("unexpected question: %s", got.Question)
	}

	// Update
	updated, err := store.Update(entry.ID, "What defines a market?", "", "")
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Question != "What defines a market?" {
		t.Errorf("update didn't change question: %s", updated.Question)
	}
	if updated.Answer != "A market is a venue where participants trade." {
		t.Error("update shouldn't change fields not provided")
	}

	// Delete
	if err := store.Delete(entry.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	entries = store.List()
	if len(entries) != 0 {
		t.Errorf("expected 0 entries after delete, got %d", len(entries))
	}
}

func TestStorePersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "faq.json")

	// Create store and add entry
	store1, _ := NewStore(path)
	store1.Create("Q1", "A1", "cat")

	// Create new store from same file — should load existing data
	store2, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore reload: %v", err)
	}

	entries := store2.List()
	if len(entries) != 1 {
		t.Fatalf("expected persisted entry, got %d entries", len(entries))
	}
	if entries[0].Question != "Q1" {
		t.Errorf("expected Q1, got %s", entries[0].Question)
	}
}

func TestStoreDeleteNotFound(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "faq.json")

	store, _ := NewStore(path)
	err := store.Delete("nonexistent")
	if err == nil {
		t.Error("expected error deleting nonexistent entry")
	}
}

func TestStoreFileNotExist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "does-not-exist.json")

	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("should handle missing file: %v", err)
	}

	_ = store
	_ = os.Remove(path) // cleanup
}
