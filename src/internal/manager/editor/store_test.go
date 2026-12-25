package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	directory := t.TempDir()
	return New(func() manager.Result[manager.LibraryState] {
		return manager.Result[manager.LibraryState]{Value: &manager.LibraryState{
			Root: directory, LibraryID: "test-library",
		}}
	}), directory
}

func requireDocument(t *testing.T, result manager.Result[manager.PromptDocument]) manager.PromptDocument {
	t.Helper()
	if result.Error != nil || result.Value == nil || result.Value.Version == "" {
		t.Fatalf("expected saved document, got %+v; error=%+v", result.Value, result.Error)
	}
	return *result.Value
}

func requireFailure(t *testing.T, result manager.Result[manager.PromptDocument], code manager.ErrorCode) {
	t.Helper()
	if result.Value != nil || result.Error == nil || result.Error.Code != code {
		t.Fatalf("expected %s, got value=%+v error=%+v", code, result.Value, result.Error)
	}
}

func TestCreateDuplicateAndSaveOriginal(t *testing.T) {
	store, directory := newTestStore(t)
	request := manager.CreatePromptRequest{
		Directory: manager.EntryRef{LibraryID: "test-library"},
		Name:      "   交互.Prompt.MD   ",
		Markdown:  "# 示例\r\n\r\n原文件",
	}
	created := requireDocument(t, store.CreatePrompt(request))
	if created.File.Path != "交互.Prompt.md" {
		t.Fatalf("unexpected path %q", created.File.Path)
	}

	request.Name, request.Markdown = "交互.prompt", "同名不覆盖"
	requireFailure(t, store.CreatePrompt(request), manager.ErrorAlreadyExists)
	reopened := requireDocument(t, store.ReadPrompt(created.File))
	if reopened.Markdown != created.Markdown || reopened.Version != created.Version {
		t.Fatalf("create did not return the disk revision: %+v", reopened)
	}
	saved := requireDocument(t, store.SavePrompt(manager.SavePromptRequest{
		File: created.File, Markdown: "# 示例\r\n\r\n新版本", ExpectedVersion: created.Version,
	}))
	reopened = requireDocument(t, store.ReadPrompt(created.File))
	if reopened != saved || saved.Version == created.Version {
		t.Fatalf("saved revision=%+v, reopened=%+v", saved, reopened)
	}
	requireFile(t, filepath.Join(directory, saved.File.Path), saved.Markdown)
}

func TestSavePreservesExternalChangeAndDeletion(t *testing.T) {
	store, directory := newTestStore(t)
	created := requireDocument(t, store.CreatePrompt(manager.CreatePromptRequest{
		Directory: manager.EntryRef{LibraryID: "test-library"},
		Name:      "sample",
		Markdown:  "原文",
	}))
	target := filepath.Join(directory, created.File.Path)
	if err := os.WriteFile(target, []byte("外部修改"), 0666); err != nil {
		t.Fatal(err)
	}
	request := manager.SavePromptRequest{File: created.File, Markdown: "草稿", ExpectedVersion: created.Version}
	requireFailure(t, store.SavePrompt(request), manager.ErrorConflict)
	requireFile(t, target, "外部修改")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	requireFailure(t, store.SavePrompt(request), manager.ErrorConflict)
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("deleted file was recreated or could not be checked: %v", err)
	}
}

func TestRejectsInvalidPathsNamesAndStaleLibrary(t *testing.T) {
	store, _ := newTestStore(t)
	for _, name := range []string{"", ".md", "trailing.", "CON", "nul.txt.md", "COM¹", "..\\Us", "one/two", "test:alternate", strings.Repeat("方", 81)} {
		t.Run(name, func(t *testing.T) {
			requireFailure(t, store.CreatePrompt(manager.CreatePromptRequest{
				Directory: manager.EntryRef{LibraryID: "test-library"}, Name: name,
			}), manager.ErrorInvalidName)
		})
	}
	for _, relative := range []string{"/absolute.md", "sub//item.md", "../external.md", "sub/../item.md", "text.txt"} {
		requireFailure(t, store.ReadPrompt(manager.EntryRef{LibraryID: "test-library", Path: relative}), manager.ErrorInvalidPath)
	}
	requireFailure(t, store.ReadPrompt(manager.EntryRef{LibraryID: "old-library", Path: "prompt.md"}), manager.ErrorStaleLibrary)
}

func TestReadOnlySaveLeavesOriginalAvailable(t *testing.T) {
	store, directory := newTestStore(t)
	created := requireDocument(t, store.CreatePrompt(manager.CreatePromptRequest{
		Directory: manager.EntryRef{LibraryID: "test-library"}, Name: "readonly", Markdown: "原文",
	}))
	target := filepath.Join(directory, created.File.Path)
	if err := os.Chmod(target, 0444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(target, 0666) })
	requireFailure(t, store.SavePrompt(manager.SavePromptRequest{
		File: created.File, Markdown: "草稿", ExpectedVersion: created.Version,
	}), manager.ErrorPermissionDenied)
	requireFile(t, target, "原文")
}

func requireFile(t *testing.T, target, expected string) {
	t.Helper()
	content, err := os.ReadFile(target)
	if err != nil || string(content) != expected {
		t.Fatalf("disk content = %q, err=%v; want %q", content, err, expected)
	}
}
