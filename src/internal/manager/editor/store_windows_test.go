package editor

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"golang.org/x/sys/windows"
)

func TestWindowsSharingViolationCannotReplaceOriginal(t *testing.T) {
	store, directory := newTestStore(t)
	created := requireDocument(t, store.CreatePrompt(manager.CreatePromptRequest{
		Directory: manager.EntryRef{LibraryID: "test-library"}, Name: "locked", Markdown: "原文",
	}))
	target := filepath.Join(directory, created.File.Path)
	name, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := syscall.CreateFile(name, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil,
		syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(lock)

	result := store.SavePrompt(manager.SavePromptRequest{
		File: created.File, Markdown: "草稿", ExpectedVersion: created.Version,
	})
	if result.Error == nil || result.Value != nil ||
		(result.Error.Code != manager.ErrorPermissionDenied && result.Error.Code != manager.ErrorIO) {
		t.Fatalf("expected a replace failure, got %+v error=%+v", result.Value, result.Error)
	}
	requireFile(t, target, "原文")
	files, err := os.ReadDir(directory)
	if err != nil || len(files) != 1 || files[0].Name() != created.File.Path {
		t.Fatalf("temporary file remains after failed replacement: %v, err=%v", files, err)
	}
}

func TestWindowsFinalSaveCheckBlocksInPlaceWritesAndAllowsReaders(t *testing.T) {
	store, directory := newTestStore(t)
	created := requireDocument(t, store.CreatePrompt(manager.CreatePromptRequest{
		Directory: manager.EntryRef{LibraryID: "test-library"}, Name: "shared", Markdown: "原文",
	}))
	target := filepath.Join(directory, created.File.Path)
	requireOpenReplacement(t, target)
	handle, err := openSharedFile(target, windows.GENERIC_READ)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)

	replaced := false
	store.replace = func(root *os.Root, from, to string) error {
		// The replacement hook runs after the final content and path checks.
		err := os.WriteFile(target, []byte("并发修改"), 0666)
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Fatalf("concurrent write got %v; want sharing violation", err)
		}
		requireFile(t, target, "原文")
		replaced = true
		return root.Rename(from, to)
	}

	requireDocument(t, store.SavePrompt(manager.SavePromptRequest{
		File: created.File, Markdown: "保存的草稿", ExpectedVersion: created.Version,
	}))
	if !replaced {
		t.Fatal("the test did not reach the replacement boundary")
	}
	requireFile(t, target, "保存的草稿")
}

func TestWindowsAlreadyOpenWriterCausesSaveConflict(t *testing.T) {
	store, directory := newTestStore(t)
	created := requireDocument(t, store.CreatePrompt(manager.CreatePromptRequest{
		Directory: manager.EntryRef{LibraryID: "test-library"}, Name: "writing", Markdown: "原文",
	}))
	target := filepath.Join(directory, created.File.Path)
	requireOpenReplacement(t, target)
	handle, err := openSharedFile(target, windows.GENERIC_WRITE)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)

	requireFailure(t, store.SavePrompt(manager.SavePromptRequest{
		File: created.File, Markdown: "草稿", ExpectedVersion: created.Version,
	}), manager.ErrorConflict)
	requireFile(t, target, "原文")
}

func openSharedFile(path string, access uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(
		name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0,
	)
}

func requireOpenReplacement(t *testing.T, path string) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if !supportsOpenReplacement(file) {
		t.Skip("The test volume does not support replacing an open destination")
	}
}
