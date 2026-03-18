// Package faq provides a persistent, editable FAQ store.
//
// FAQs capture the architectural thinking and design rationale behind
// Project Equinox. They're intended to demonstrate understanding of the
// problem space and the tradeoffs involved.
package faq

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Entry represents a single FAQ item.
type Entry struct {
	ID        string    `json:"id"`
	Question  string    `json:"question"`
	Answer    string    `json:"answer"`
	Category  string    `json:"category"` // e.g., "architecture", "definition", "tradeoff"
	Order     int       `json:"order"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Store manages FAQ entries with file-based persistence.
type Store struct {
	mu       sync.RWMutex
	entries  []Entry
	filePath string
}

// NewStore creates a store backed by the given JSON file.
// If the file exists, entries are loaded from it.
func NewStore(filePath string) (*Store, error) {
	s := &Store{filePath: filePath}

	data, err := os.ReadFile(filePath)
	if err == nil {
		if err := json.Unmarshal(data, &s.entries); err != nil {
			return nil, fmt.Errorf("faq: parsing %s: %w", filePath, err)
		}
	}

	return s, nil
}

// List returns all FAQ entries sorted by order.
func (s *Store) List() []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Entry, len(s.entries))
	copy(out, s.entries)
	return out
}

// Get returns a single FAQ entry by ID.
func (s *Store) Get(id string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range s.entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// Create adds a new FAQ entry and persists it.
func (s *Store) Create(question, answer, category string) (Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	e := Entry{
		ID:        uuid.New().String(),
		Question:  question,
		Answer:    answer,
		Category:  category,
		Order:     len(s.entries) + 1,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	s.entries = append(s.entries, e)
	if err := s.persist(); err != nil {
		return Entry{}, err
	}
	return e, nil
}

// Update modifies an existing FAQ entry.
func (s *Store) Update(id, question, answer, category string) (Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.entries {
		if s.entries[i].ID == id {
			if question != "" {
				s.entries[i].Question = question
			}
			if answer != "" {
				s.entries[i].Answer = answer
			}
			if category != "" {
				s.entries[i].Category = category
			}
			s.entries[i].UpdatedAt = time.Now()

			if err := s.persist(); err != nil {
				return Entry{}, err
			}
			return s.entries[i], nil
		}
	}

	return Entry{}, fmt.Errorf("faq: entry %s not found", id)
}

// Delete removes an FAQ entry by ID.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.entries {
		if s.entries[i].ID == id {
			s.entries = append(s.entries[:i], s.entries[i+1:]...)
			return s.persist()
		}
	}

	return fmt.Errorf("faq: entry %s not found", id)
}

// persist writes the current entries to disk.
func (s *Store) persist() error {
	data, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return fmt.Errorf("faq: marshaling: %w", err)
	}
	return os.WriteFile(s.filePath, data, 0644)
}
