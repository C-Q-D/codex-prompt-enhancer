package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

const createProtectionWorker = "CPE_CREATE_PROTECTION_TEST_LIBRARY"

func TestCreatePromptProtectsMissingActivePath(t *testing.T) {
	if root := os.Getenv(createProtectionWorker); root != "" {
		testCreateProtection(t, root)
		return
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	program := t.TempDir()
	copyPath := filepath.Join(program, filepath.Base(exe))
	if err := os.WriteFile(copyPath, binary, 0700); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(copyPath, "-test.run=^TestCreatePromptProtectsMissingActivePath$")
	command.Env = append(os.Environ(), createProtectionWorker+"="+t.TempDir())
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("create protection scenario: %v\n%s", err, output)
	}
}

func testCreateProtection(t *testing.T, root string) {
	events := 0
	backend := newManagerBackend(func(string) (string, error) { return root, nil }, func(manager.RefreshNotice) { events++ }, false)
	opened := backend.ChooseLibrary(manager.LibraryChangeRequest{Mode: manager.LibraryInitialize})
	if opened.Error != nil || opened.Value == nil || opened.Value.State == nil {
		t.Fatalf("initialize test library: %+v", opened)
	}
	state := *opened.Value.State
	folder := backend.CreateDirectory(manager.EntryRef{LibraryID: state.LibraryID}, "Prompts")
	if folder.Error != nil || folder.Value == nil {
		t.Fatalf("create original directory: %+v", folder)
	}
	request := manager.CreatePromptRequest{
		Directory: *folder.Value,
		Name:      "Active",
		Markdown:  "original",
	}
	active := backend.CreatePrompt(request)
	if active.Error != nil || active.Value == nil {
		t.Fatalf("create original: %+v", active)
	}
	selected := backend.SetActivePrompt(active.Value.File)
	if selected.Error != nil || selected.Value == nil {
		t.Fatalf("select original: %+v", selected)
	}
	request.Name = "  aCTIVE.MD  "
	if duplicate := backend.CreatePrompt(request); duplicate.Error == nil || duplicate.Error.Code != manager.ErrorAlreadyExists {
		t.Fatalf("ready active path must still be treated as an existing file: %+v", duplicate)
	}
	activePath := filepath.Join(root, active.Value.File.Path)
	if err := os.Remove(activePath); err != nil {
		t.Fatal(err)
	}
	observed := backend.LibraryStatus()
	if observed.Error != nil || observed.Value == nil || observed.Value.Active.Status != manager.ActiveMissing {
		t.Fatalf("deletion was not observed: %+v", observed)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(filepath.Dir(exe), "config.json")
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	previousEvents := events

	request.Directory.Path = "PROMPTS"
	request.Markdown = "different document"
	result := backend.CreatePrompt(request)
	if result.Error == nil || result.Error.Code != manager.ErrorProtected || result.Value != nil {
		t.Fatalf("same path was not protected: %+v", result)
	}
	if _, err := os.Stat(activePath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rejected creation changed disk: %v", err)
	}
	after, err := os.ReadFile(configPath)
	if err != nil || !bytes.Equal(after, before) || events != previousEvents {
		t.Fatalf("rejected creation changed configuration or notified: %v", err)
	}
	reopened := newManagerBackend(nil, func(manager.RefreshNotice) {}, false)
	missing := reopened.LibraryStatus()
	if missing.Error != nil || missing.Value == nil || missing.Value.Active.Status != manager.ActiveMissing {
		t.Fatalf("missing state was not preserved after reload: %+v", missing)
	}
	if switched := backend.SetActivePrompt(manager.EntryRef{LibraryID: state.LibraryID, Path: state.Active.Path}); switched.Error != nil {
		t.Fatalf("restore active selection: %+v", switched.Error)
	}
	if result := backend.CreatePrompt(request); result.Error != nil || result.Value == nil {
		t.Fatalf("create after changing active selection: %+v", result)
	}
}
