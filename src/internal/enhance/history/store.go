package history

import (
	"bytes"
	"encoding/json"
	"sync"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
)

type Target struct {
	WindowID     string
	Session      bridge.SessionIdentity
	RequestID    string
	DraftVersion uint64
}

type Record struct {
	Original json.RawMessage
	Expected json.RawMessage
}

type sessionKey struct {
	windowID string
	kind     string
	id       string
}

func (t Target) key() sessionKey {
	return sessionKey{t.WindowID, t.Session.Kind, t.Session.ID}
}

type entry struct {
	target Target
	record Record
}

// Store keeps one in-flight or restorable snapshot per window and session.
// The zero value is ready for use.
type Store struct {
	mu      sync.Mutex
	entries map[sessionKey]entry
}

func (s *Store) Begin(target Target, original json.RawMessage) bool {
	if target.WindowID == "" || target.RequestID == "" || target.Session.ID == "" ||
		(target.Session.Kind != "thread" && target.Session.Kind != "new") || !isSnapshot(original) {
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	key := target.key()
	if _, exists := s.entries[key]; exists {
		return false
	}
	if s.entries == nil {
		s.entries = make(map[sessionKey]entry)
	}
	s.entries[key] = entry{target: target, record: Record{Original: bytes.Clone(original)}}
	return true
}

func (s *Store) Applied(source Target, writtenVersion uint64, expected json.RawMessage) bool {
	if writtenVersion < source.DraftVersion || !isSnapshot(expected) {
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	key := source.key()
	current, exists := s.entries[key]
	if !exists || current.target != source || current.record.Expected != nil {
		return false
	}
	current.target.DraftVersion = writtenVersion
	current.record.Expected = bytes.Clone(expected)
	s.entries[key] = current
	return true
}

func (s *Store) Get(target Target) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, exists := s.entries[target.key()]
	if !exists || current.target != target {
		return Record{}, false
	}
	return Record{
		Original: bytes.Clone(current.record.Original),
		Expected: bytes.Clone(current.record.Expected),
	}, true
}

func (s *Store) Drop(target Target) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := target.key()
	current, exists := s.entries[key]
	if !exists || current.target != target {
		return false
	}
	delete(s.entries, key)
	return true
}

func (s *Store) ClearWindow(windowID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key := range s.entries {
		if key.windowID == windowID {
			delete(s.entries, key)
		}
	}
}

func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = nil
}

func isSnapshot(snapshot json.RawMessage) bool {
	content := bytes.TrimSpace(snapshot)
	return len(content) > 0 && content[0] == '{' && json.Valid(content)
}
