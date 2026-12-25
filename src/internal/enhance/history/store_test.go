package history

import (
	"encoding/json"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
)

func TestStoreProtectsSnapshotsAndVersions(t *testing.T) {
	var store Store
	target := Target{"window", bridge.SessionIdentity{Kind: "thread", ID: "a"}, "request", 1}
	original := json.RawMessage(`{"doc":{"type":"doc"},"attachmentStamp":""}`)
	applied := json.RawMessage(`{"doc":{"type":"doc","content":[]},"attachmentStamp":""}`)
	if !store.Begin(target, original) || store.Begin(target, original) {
		t.Fatal("expected precisely one active record")
	}
	original[0] = '!'
	pending, ok := store.Get(target)
	if !ok || pending.Expected != nil || !json.Valid(pending.Original) {
		t.Fatal("pending record should own its original snapshot")
	}
	pending.Original[0] = '!'
	if store.Applied(target, 0, applied) || !store.Applied(target, 2, applied) || store.Applied(target, 2, applied) {
		t.Fatal("only the matching pending revision can be applied once")
	}
	applied[0] = '!'
	if _, ok := store.Get(target); ok || store.Drop(target) {
		t.Fatal("the original version must no longer access or delete the record")
	}
	target.DraftVersion = 2
	wrongRequest := target
	wrongRequest.RequestID = "old"
	if store.Drop(wrongRequest) || store.Begin(wrongRequest, pending.Original) {
		t.Fatal("another request must not replace this record")
	}
	restorable, ok := store.Get(target)
	if !ok || !json.Valid(restorable.Original) || !json.Valid(restorable.Expected) {
		t.Fatal("applied record should own both snapshots")
	}
	if !store.Drop(target) || store.Drop(target) {
		t.Fatal("expected exactly one successful removal")
	}
}

func TestStoreScopesCleanupToWindow(t *testing.T) {
	var store Store
	targets := []Target{
		{"window-a", bridge.SessionIdentity{Kind: "thread", ID: "shared"}, "r", 0},
		{"window-a", bridge.SessionIdentity{Kind: "new", ID: "shared"}, "r", 0},
		{"window-b", bridge.SessionIdentity{Kind: "thread", ID: "shared"}, "r", 0},
	}
	for _, target := range targets {
		if !store.Begin(target, json.RawMessage(`{}`)) {
			t.Fatal("each window and session kind must be independent")
		}
	}
	store.ClearWindow("window-a")
	for _, target := range targets[:2] {
		if _, ok := store.Get(target); ok {
			t.Fatal("closed window still retains a draft")
		}
	}
	if _, ok := store.Get(targets[2]); !ok {
		t.Fatal("window cleanup lost an unrelated draft")
	}
	store.Clear()
	if _, ok := store.Get(targets[2]); ok {
		t.Fatal("global cleanup retained a draft")
	}
}
