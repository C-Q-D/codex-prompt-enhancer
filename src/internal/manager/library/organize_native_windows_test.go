package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/config"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

func TestOrganizeStopsWhenActiveIdentityLookupFails(t *testing.T) {
	root := t.TempDir()
	active := "分类/当前.md"
	if err := os.Mkdir(filepath.Join(root, "分类"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(active)), []byte("原正文"), 0644); err != nil {
		t.Fatal(err)
	}
	m := &Manager{selection: &config.Selection{LibraryRoot: root, ActivePrompt: active}}
	for _, source := range []string{"分类", active} {
		t.Run(source, func(t *testing.T) {
			info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(source)))
			if err != nil {
				t.Fatal(err)
			}
			next, failure := m.organizedActivePath(func(name string) (fs.FileInfo, error) {
				if name != source {
					t.Fatalf("identity lookup used %q, want %q", name, source)
				}
				return nil, fs.ErrPermission
			}, source, "另一个位置", info)
			if next != "" || failure == nil || failure.Code != manager.ErrorPermissionDenied {
				t.Fatalf("expected permission failure before changing the active path, got %q and %+v", next, failure)
			}
			if m.selection.ActivePrompt != active {
				t.Fatalf("active path changed to %q", m.selection.ActivePrompt)
			}
		})
	}
}

func TestOrganizeRenameNeverReplacesNewFile(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	write := func(name, content string) {
		t.Helper()
		if err := root.WriteFile(name, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("source.md", "source")
	info, err := root.Lstat("source.md")
	if err != nil {
		t.Fatal(err)
	}
	move, err := openOrganizeMove(root, "source.md", info)
	if err != nil {
		t.Fatal(err)
	}
	defer move.Close()

	// Another program can create a target after the manager checks the names.
	write("target.md", "target")
	if err := move.Rename(root, "target.md"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("rename must report the late conflict, got %v", err)
	}
	for name, content := range map[string]string{"source.md": "source", "target.md": "target"} {
		actual, err := root.ReadFile(name)
		if err != nil || string(actual) != content {
			t.Fatalf("%s: %q, %v", name, actual, err)
		}
	}
}
