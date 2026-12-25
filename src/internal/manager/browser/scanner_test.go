package browser

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

type libraryStatusFunc func() manager.Result[manager.LibraryState]

func (source libraryStatusFunc) LibraryStatus() manager.Result[manager.LibraryState] {
	return source()
}

func scannerAt(root string) *Scanner {
	return NewScanner(libraryStatusFunc(func() manager.Result[manager.LibraryState] {
		return libraryStatus("library", root)
	}))
}

func libraryStatus(id, root string) manager.Result[manager.LibraryState] {
	state := manager.LibraryState{
		LibraryID: id, Root: root,
		Active: manager.ActiveSelection{Status: manager.ActiveReady, Path: "甲类/优化.md"},
	}
	return manager.Result[manager.LibraryState]{Value: &state}
}

func createFile(t *testing.T, root, name, markdown string) {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(markdown), 0600); err != nil {
		t.Fatal(err)
	}
}

func resultSnapshot(t *testing.T, result manager.Result[manager.LibrarySnapshot]) *manager.LibrarySnapshot {
	t.Helper()
	if result.Value == nil || result.Error != nil {
		t.Fatalf("expected a snapshot, got %+v", result.Error)
	}
	return result.Value
}

func TestScanLibraryNestedMarkdown(t *testing.T) {
	root := t.TempDir()
	const original = "\ufeff# 优化\r\n\r\n**首行**\r\n第二行\r\n第三行\r\n第四行"
	createFile(t, root, "甲类/优化.md", original)
	createFile(t, root, "乙类/子类/优化.MD", "另一个同名提示词")
	createFile(t, root, "Zulu.md", "根目录")
	createFile(t, root, "alpha.md", "")
	createFile(t, root, "甲类/说明.txt", "仅 Markdown 进入列表")
	if err := os.Mkdir(filepath.Join(root, "空类.md"), 0700); err != nil {
		t.Fatal(err)
	}

	snapshot := resultSnapshot(t, scannerAt(root).ScanLibrary("library"))
	content, err := os.ReadFile(filepath.Join(root, "甲类", "优化.md"))
	if err != nil || string(content) != original {
		t.Fatalf("scan should preserve the Markdown file, got %q, error %v", content, err)
	}
	wantDirs := []manager.Directory{
		{Path: "乙类", Name: "乙类"},
		{Path: "乙类/子类", Name: "子类"},
		{Path: "甲类", Name: "甲类"},
		{Path: "空类.md", Name: "空类.md"},
	}
	if !reflect.DeepEqual(snapshot.Directories, wantDirs) {
		t.Errorf("directories = %+v, want %+v", snapshot.Directories, wantDirs)
	}
	wantCards := []manager.PromptCard{
		{Path: "alpha.md", Name: "alpha"},
		{Path: "Zulu.md", Name: "Zulu"},
		{Path: "乙类/子类/优化.MD", Name: "优化"},
		{Path: "甲类/优化.md", Name: "优化"},
	}
	if !reflect.DeepEqual(snapshot.Prompts, wantCards) {
		t.Errorf("cards = %+v, want %+v", snapshot.Prompts, wantCards)
	}
	if snapshot.Library.Active.Path != "甲类/优化.md" {
		t.Errorf("active selection was changed: %+v", snapshot.Library.Active)
	}
}

func TestScanLibraryEmptyAndRemovedRoot(t *testing.T) {
	root := t.TempDir()
	scanner := scannerAt(root)
	snapshot := resultSnapshot(t, scanner.ScanLibrary("library"))
	if snapshot.Directories == nil || snapshot.Prompts == nil || len(snapshot.Directories)+len(snapshot.Prompts) != 0 {
		t.Fatalf("empty root should yield non-nil empty lists: %+v", snapshot)
	}

	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	result := scanner.ScanLibrary("library")
	if result.Value != nil || result.Error == nil || result.Error.Code != manager.ErrorNotFound {
		t.Fatalf("missing root should be a read failure: %+v", result.Error)
	}
}

func TestScanLibraryRejectsStaleAndNoLibrary(t *testing.T) {
	root := t.TempDir()
	tests := []struct {
		name   string
		source libraryStatusFunc
		want   manager.ErrorCode
	}{
		{
			name: "before scan",
			source: func() manager.Result[manager.LibraryState] {
				return libraryStatus("new-library", root)
			},
			want: manager.ErrorStaleLibrary,
		},
		{
			name: "not configured",
			source: func() manager.Result[manager.LibraryState] {
				return manager.Result[manager.LibraryState]{}
			},
			want: manager.ErrorNoLibrary,
		},
		{
			name: "while reading",
			source: func() libraryStatusFunc {
				id := "library"
				return func() manager.Result[manager.LibraryState] {
					state := libraryStatus(id, root)
					id = "new-library"
					return state
				}
			}(),
			want: manager.ErrorStaleLibrary,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := NewScanner(test.source).ScanLibrary("library")
			if result.Value != nil || result.Error == nil || result.Error.Code != test.want {
				t.Fatalf("expected %s, got %+v", test.want, result.Error)
			}
		})
	}
}

func TestScanLibraryUsesLatestSelection(t *testing.T) {
	root := t.TempDir()
	nextPath := "甲类/优化.md"
	scanner := NewScanner(libraryStatusFunc(func() manager.Result[manager.LibraryState] {
		result := libraryStatus("library", root)
		result.Value.Active.Path = nextPath
		nextPath = "新选择.md"
		return result
	}))
	result := resultSnapshot(t, scanner.ScanLibrary("library"))
	if result.Library.Active.Path != "新选择.md" {
		t.Fatalf("active path = %q", result.Library.Active.Path)
	}
}

func TestScanSkipsLinksOutsideLibrary(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	createFile(t, external, "外部.md", "不属于用户选择的库")
	if err := os.Symlink(external, filepath.Join(root, "链接目录")); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(external, "外部.md"), filepath.Join(root, "链接.md")); err != nil {
		t.Fatal(err)
	}

	snapshot := resultSnapshot(t, scannerAt(root).ScanLibrary("library"))
	if len(snapshot.Directories) != 0 || len(snapshot.Prompts) != 0 {
		t.Fatalf("linked entries leaked into the snapshot: %+v", snapshot)
	}
}

func TestScanReadFailureIdentifiesUnreadableEntry(t *testing.T) {
	result := readFailure("开发/无法读取", &fs.PathError{Op: "readdir", Path: "开发/无法读取", Err: fs.ErrPermission})
	if result.Value != nil || result.Error == nil || result.Error.Code != manager.ErrorPermissionDenied ||
		!strings.Contains(result.Error.Message, "开发/无法读取") {
		t.Fatalf("expected a named permission failure, got %+v", result.Error)
	}
}
