// Package config stores the portable application's selected prompt library.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	filename       = "config.json"
	commitLockWait = 2 * time.Second
	commitLockPoll = 10 * time.Millisecond
)

var ErrChanged = errors.New("stored library selection has changed")

type Selection struct {
	LibraryRoot         string `json:"libraryRoot"`
	ActivePrompt        string `json:"activePrompt"`
	ActivePromptMissing bool   `json:"activePromptMissing,omitempty"`
}

type Store struct {
	path string
}

func BesideExecutable() (Store, error) {
	executable, err := os.Executable()
	if err != nil {
		return Store{}, fmt.Errorf("locate executable: %w", err)
	}
	return Store{path: filepath.Join(filepath.Dir(executable), filename)}, nil
}

func (s Store) Load() (*Selection, error) {
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		if directory, dirErr := os.Stat(filepath.Dir(s.path)); dirErr == nil && directory.IsDir() {
			return nil, nil
		}
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("configuration path is not a regular file")
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	var fields struct {
		LibraryRoot         *string `json:"libraryRoot"`
		ActivePrompt        *string `json:"activePrompt"`
		ActivePromptMissing bool    `json:"activePromptMissing"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if fields.LibraryRoot == nil || !filepath.IsAbs(*fields.LibraryRoot) || fields.ActivePrompt == nil {
		return nil, errors.New("config requires an absolute libraryRoot and activePrompt")
	}
	if fields.ActivePromptMissing && *fields.ActivePrompt == "" {
		return nil, errors.New("missing selection requires an activePrompt path")
	}
	return &Selection{
		LibraryRoot: *fields.LibraryRoot, ActivePrompt: *fields.ActivePrompt,
		ActivePromptMissing: fields.ActivePromptMissing,
	}, nil
}

// Stage writes and flushes the new configuration beside the executable.
// The caller can finish the library operation before publishing the selection.
func (s Store) Stage(selection Selection) (*PendingWrite, error) {
	if existing, err := os.Lstat(s.path); err == nil && !existing.Mode().IsRegular() {
		return nil, errors.New("configuration path is not a regular file")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	file, err := os.CreateTemp(filepath.Dir(s.path), ".config-*.tmp")
	if err != nil {
		return nil, err
	}
	write := &PendingWrite{source: file.Name(), store: s}
	err = json.NewEncoder(file).Encode(selection)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		write.Discard()
		return nil, err
	}
	return write, nil
}

type PendingWrite struct {
	source string
	store  Store
}

// Commit creates the first selection without replacing an existing file.
// For later updates, it checks that the stored selection still matches the one
// the caller is working from while excluding other commits through this API.
// External programs that edit config.json directly do not take this lock.
func (w *PendingWrite) Commit(expected *Selection) error {
	release, err := acquireCommitLock(w.store.path)
	if err != nil {
		return err
	}
	defer release()

	if expected == nil {
		if err := publishInitial(w.source, w.store.path); err != nil {
			return err
		}
	} else {
		current, err := w.store.Load()
		if err != nil {
			return err
		}
		if current == nil || *current != *expected {
			return ErrChanged
		}
		if err := os.Rename(w.source, w.store.path); err != nil {
			return err
		}
	}
	w.source = ""
	return nil
}

func (w *PendingWrite) Discard() {
	if w.source != "" {
		_ = os.Remove(w.source)
	}
}
