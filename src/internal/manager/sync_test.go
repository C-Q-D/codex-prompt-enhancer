package manager_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/browser"
)

type syncTestLibrary struct {
	root string
}

func (l syncTestLibrary) LibraryStatus() manager.Result[manager.LibraryState] {
	return manager.Result[manager.LibraryState]{Value: &manager.LibraryState{
		LibraryID: "test-library",
		Root:      l.root,
	}}
}

func TestScanReflectsExternalFileChanges(t *testing.T) {
	root := t.TempDir()
	diskPath := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	requireOK := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	writePrompt := func(rel string) {
		t.Helper()
		requireOK(os.WriteFile(diskPath(rel), []byte("# 提示词\n"), 0600))
	}

	requireOK(os.MkdirAll(diskPath("原分类/子分类"), 0700))
	requireOK(os.Mkdir(diskPath("目标分类"), 0700))
	writePrompt("原分类/子分类/移走.md")
	writePrompt("原分类/改名.md")
	writePrompt("删除.md")
	scanner := browser.NewScanner(syncTestLibrary{root: root})
	assertSnapshot := func(wantDirs, wantPrompts []string) {
		t.Helper()
		result := scanner.ScanLibrary("test-library")
		if result.Error != nil || result.Value == nil {
			t.Fatalf("ScanLibrary: %+v", result.Error)
		}
		dirs := make([]string, 0, len(result.Value.Directories))
		for _, dir := range result.Value.Directories {
			dirs = append(dirs, dir.Path)
		}
		prompts := make([]string, 0, len(result.Value.Prompts))
		for _, prompt := range result.Value.Prompts {
			prompts = append(prompts, prompt.Path)
		}
		slices.Sort(dirs)
		slices.Sort(wantDirs)
		slices.Sort(prompts)
		slices.Sort(wantPrompts)
		if !slices.Equal(dirs, wantDirs) || !slices.Equal(prompts, wantPrompts) {
			t.Fatalf("dirs = %v, want %v; prompts = %v, want %v", dirs, wantDirs, prompts, wantPrompts)
		}
	}
	assertSnapshot([]string{"原分类", "原分类/子分类", "目标分类"}, []string{
		"原分类/子分类/移走.md", "原分类/改名.md", "删除.md",
	})

	requireOK(os.Rename(diskPath("原分类/子分类"), diskPath("目标分类/新子分类")))
	requireOK(os.Rename(diskPath("原分类/改名.md"), diskPath("原分类/改名后.md")))
	requireOK(os.Remove(diskPath("删除.md")))
	writePrompt("目标分类/新增.MD")
	assertSnapshot([]string{"原分类", "目标分类", "目标分类/新子分类"}, []string{
		"原分类/改名后.md", "目标分类/新子分类/移走.md", "目标分类/新增.MD",
	})
}
