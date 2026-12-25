package config

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommitRejectsStaleSelectionAcrossProcesses(t *testing.T) {
	dir := t.TempDir()
	store := Store{path: filepath.Join(dir, filename)}
	initial := Selection{LibraryRoot: dir, ActivePrompt: "original.md"}
	seed, err := store.Stage(initial)
	if err != nil {
		t.Fatal(err)
	}
	defer seed.Discard()
	if err := seed.Commit(nil); err != nil {
		t.Fatal(err)
	}

	winner := Selection{LibraryRoot: dir, ActivePrompt: "winner.md"}
	next, err := store.Stage(winner)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Discard()
	release, err := acquireCommitLock(store.path)
	if err != nil {
		t.Fatal(err)
	}
	holding := true
	defer func() {
		if holding {
			release()
		}
	}()
	// Keep the first commit paused immediately after comparing its expected
	// value with the current configuration.
	loaded, err := store.Load()
	if err != nil || loaded == nil || *loaded != initial {
		t.Fatalf("read before competing commit: %+v, %v", loaded, err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(exe, "-test.run=^TestConfigContender$")
	command.Env = append(os.Environ(), "CPE_CONFIG_LOCK_TEST_DIR="+dir)
	type runResult struct {
		output []byte
		err    error
	}
	done := make(chan runResult, 1)
	go func() {
		output, err := command.CombinedOutput()
		done <- runResult{output, err}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "attempting")); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case result := <-done:
			t.Fatalf("contender exited before attempting: %v\n%s", result.err, result.output)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("contender did not reach the commit")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case result := <-done:
		t.Fatalf("contender bypassed the lock: %v\n%s", result.err, result.output)
	case <-time.After(150 * time.Millisecond):
	}
	// This is the publication step of the first writer, with its commit lock
	// still held. The real Commit in the other process must then see winner.md.
	if err := os.Rename(next.source, store.path); err != nil {
		t.Fatal(err)
	}
	release()
	holding = false
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatalf("stale commit was not rejected: %v\n%s", result.err, result.output)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("contender did not exit")
	}
	current, err := store.Load()
	if err != nil || current == nil || *current != winner {
		t.Fatalf("winning configuration was not preserved: %+v, %v", current, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range files {
		if strings.HasSuffix(entry.Name(), ".lock") || strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("leftover commit artifact: %s", entry.Name())
		}
	}
}

func TestConfigContender(t *testing.T) {
	dir := os.Getenv("CPE_CONFIG_LOCK_TEST_DIR")
	if dir == "" {
		return
	}
	store := Store{path: filepath.Join(dir, filename)}
	expected, err := store.Load()
	if err != nil || expected == nil || expected.ActivePrompt != "original.md" {
		t.Fatalf("contender did not begin from the same configuration: %+v, %v", expected, err)
	}
	staged, err := store.Stage(Selection{LibraryRoot: dir, ActivePrompt: "contender.md"})
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Discard()
	if err := os.WriteFile(filepath.Join(dir, "attempting"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := staged.Commit(expected); !errors.Is(err, ErrChanged) {
		t.Fatalf("want stale selection, got %v", err)
	}
}
