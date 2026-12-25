package browser

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestScanLibraryReportsUnreadableDirectory(t *testing.T) {
	root := t.TempDir()
	createFile(t, root, "可读.md", "可读")
	createFile(t, root, "不可读/测试.md", "被独占目录中的测试数据")
	path, err := syscall.UTF16PtrFromString(filepath.Join(root, "不可读"))
	if err != nil {
		t.Fatal(err)
	}

	// Keeping a directory open with share access disabled produces a real
	// Windows directory read failure without changing the directory ACL.
	handle, err := syscall.CreateFile(path, syscall.GENERIC_READ, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(handle)

	result := scannerAt(root).ScanLibrary("library")
	if result.Value != nil || result.Error == nil || !strings.Contains(result.Error.Message, "不可读") {
		t.Fatalf("expected a directory read failure, got snapshot %+v, error %+v", result.Value, result.Error)
	}
}

// A user can browse the tree even when another program has opened a file
// exclusively. Only opening that document should require reading its text.
func TestScanLibraryDoesNotReadMarkdownBodies(t *testing.T) {
	root := t.TempDir()
	createFile(t, root, "分类/不可读正文.MD", "# 这个文件已被独占")
	file, err := syscall.UTF16PtrFromString(filepath.Join(root, "分类", "不可读正文.MD"))
	if err != nil {
		t.Fatal(err)
	}
	handle, err := syscall.CreateFile(file, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(handle)

	if content, err := os.ReadFile(filepath.Join(root, "分类", "不可读正文.MD")); err == nil {
		t.Fatalf("expected the exclusive handle to block document reads, got %q", content)
	}
	snapshot := resultSnapshot(t, scannerAt(root).ScanLibrary("library"))
	if len(snapshot.Prompts) != 1 || snapshot.Prompts[0].Path != "分类/不可读正文.MD" ||
		snapshot.Prompts[0].Name != "不可读正文" || snapshot.Prompts[0].Preview != "" {
		t.Fatalf("tree should include file metadata without reading the body: %+v", snapshot.Prompts)
	}
}
