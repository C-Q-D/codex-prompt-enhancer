package library

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/config"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

func TestRecycleEntryProtectsActiveSelection(t *testing.T) {
	folder := t.TempDir()
	active := "写作/检查/当前.md"
	activePath := filepath.Join(folder, filepath.FromSlash(active))
	if err := os.MkdirAll(filepath.Dir(activePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(activePath, []byte("当前正文"), 0o600); err != nil {
		t.Fatal(err)
	}
	library := &Manager{
		loaded: true,
		id:     "recycle-test",
		selection: &config.Selection{
			LibraryRoot:  folder,
			ActivePrompt: active,
		},
	}
	for _, path := range []string{"", ".", "写作", "写作/检查", active} {
		result := library.RecycleEntry(manager.EntryRef{LibraryID: library.id, Path: path})
		if result.Value != nil || result.Error == nil || result.Error.Code != manager.ErrorProtected {
			t.Fatalf("recycle %q: got %+v, expected protected", path, result.Error)
		}
	}
	if got, err := os.ReadFile(activePath); err != nil || string(got) != "当前正文" {
		t.Fatalf("active prompt = %q, %v", got, err)
	}
	previouslySelected := manager.EntryRef{LibraryID: library.id, Path: "写作"}
	library.selection.ActivePrompt = "写作/检查/外部删除.md"
	if result := library.RecycleEntry(previouslySelected); result.Error == nil || result.Error.Code != manager.ErrorProtected {
		t.Fatalf("the surviving ancestor of a missing active file should remain protected: %+v", result)
	}

	if err := os.Mkdir(filepath.Join(folder, "写作备份"), 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	backup, err := root.Lstat("写作备份")
	if err != nil {
		t.Fatal(err)
	}
	if reason := recycleProtection(root, backup, "写作备份", active); reason != "" {
		t.Fatalf("a similarly named sibling should not be protected: %s", reason)
	}
}

func TestRecycleEntryRejectsInvalidTargets(t *testing.T) {
	folder := t.TempDir()
	dataPath := filepath.Join(folder, "notes.txt")
	if err := os.WriteFile(dataPath, []byte("other data"), 0o600); err != nil {
		t.Fatal(err)
	}
	library := &Manager{loaded: true, id: "current", selection: &config.Selection{LibraryRoot: folder}}
	for _, test := range []struct {
		id, path string
		code     manager.ErrorCode
	}{
		{"old", "notes.txt", manager.ErrorStaleLibrary},
		{"current", "../outside.md", manager.ErrorInvalidPath},
		{"current", "notes.txt", manager.ErrorInvalidPath},
		{"current", "missing.md", manager.ErrorNotFound},
	} {
		result := library.RecycleEntry(manager.EntryRef{LibraryID: test.id, Path: test.path})
		if result.Value != nil || result.Error == nil || result.Error.Code != test.code {
			t.Fatalf("recycle %q: got %+v, expected %s", test.path, result.Error, test.code)
		}
	}
	if got, err := os.ReadFile(dataPath); err != nil || string(got) != "other data" {
		t.Fatalf("non-prompt file = %q, %v", got, err)
	}
}
