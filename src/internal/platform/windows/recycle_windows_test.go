package windows

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRecycleLockedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locked.md")
	if err := os.WriteFile(path, []byte("keep this file"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(handle) })

	if err := Recycle(path); err == nil {
		t.Fatal("locked file was reported recycled")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "keep this file" {
		t.Fatalf("locked file = %q, %v", got, err)
	}
}
