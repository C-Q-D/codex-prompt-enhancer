package library_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/C-Q-D/codex-prompt-enhancer/assets/prompts"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/editor"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/library"
)

const (
	activeWorkerFlag = "CPE_M03_TEST_WORKER"
	firstActivePath  = "分类甲/同名.md"
	secondActivePath = "分类乙/同名.md"
	replacementText  = "原路径上的另一份正文"
)

func TestActivePromptSelectionAndDiskReads(t *testing.T) {
	exe, root, cwd := fixture(t)
	runWorker(t, exe, cwd, "initialize", root)
	makeDir(t, filepath.Join(root, "分类甲"))
	makeDir(t, filepath.Join(root, "分类乙"))
	writeFile(t, filepath.Join(root, filepath.FromSlash(firstActivePath)), "甲的磁盘正文")
	writeFile(t, filepath.Join(root, filepath.FromSlash(secondActivePath)), "乙的磁盘正文")

	for _, phase := range []string{"select-and-read", "restart-and-delete", "restart-after-deletion", "refresh-and-delete", "restart-after-refresh", "restart-after-reselection", "retry-loss-recording"} {
		command := exec.Command(exe, "-test.run=^TestActivePromptWorker$", "--", phase, root)
		command.Dir = cwd
		command.Env = append(os.Environ(), activeWorkerFlag+"=isolated")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", phase, err, output)
		}
		if phase == "restart-and-delete" || phase == "refresh-and-delete" {
			assertMissingConfig(t, filepath.Dir(exe), root, secondActivePath)
		} else {
			assertConfig(t, filepath.Dir(exe), root, secondActivePath)
		}
	}
	assertFile(t, filepath.Join(root, filepath.FromSlash(firstActivePath)), "甲的磁盘正文")
	assertFile(t, filepath.Join(root, prompts.DefaultName), prompts.DefaultMarkdown)
	assertFile(t, filepath.Join(root, filepath.FromSlash(secondActivePath)), replacementText)
	assertNoConfig(t, cwd)
}

func TestActivePromptWorker(t *testing.T) {
	if os.Getenv(activeWorkerFlag) != "isolated" {
		return
	}
	index := slices.Index(os.Args, "--")
	if index < 0 || len(os.Args) != index+3 {
		t.Fatal("isolated worker requires a phase and library directory")
	}
	phase, root := os.Args[index+1], os.Args[index+2]
	m := library.Open(nil)
	store := editor.New(m.LibraryStatus)
	initial := m.LibraryStatus()
	if initial.Error != nil || initial.Value == nil {
		t.Fatalf("configured library required: %+v", initial.Error)
	}
	id := initial.Value.LibraryID
	read := func(path, text string) manager.PromptDocument {
		t.Helper()
		result := m.ReadActivePrompt(store.ReadPrompt)
		want := manager.EntryRef{LibraryID: id, Path: path}
		if result.Error != nil || result.Value == nil || result.Value.File != want ||
			result.Value.Markdown != text || result.Value.Version == "" {
			t.Fatalf("saved revision for %q: value=%+v, error=%+v", path, result.Value, result.Error)
		}
		return *result.Value
	}

	secondFile := filepath.Join(root, filepath.FromSlash(secondActivePath))
	switch phase {
	case "select-and-read":
		for _, path := range []string{firstActivePath, secondActivePath} {
			result := m.SetActivePrompt(manager.EntryRef{LibraryID: id, Path: path})
			if result.Error != nil || result.Value == nil || result.Value.LibraryID != id {
				t.Fatalf("set active %q: value=%+v error=%+v", path, result.Value, result.Error)
			}
			assertState(t, result.Value, root, path, manager.ActiveReady)
		}
		before := read(secondActivePath, "乙的磁盘正文")
		writeFile(t, secondFile, "乙的外部修改")
		latest := read(secondActivePath, "乙的外部修改")
		if before.Version == latest.Version || before.Markdown != "乙的磁盘正文" {
			t.Fatal("a new read should see the external edit while the first result stays unchanged")
		}
	case "restart-and-delete":
		read(secondActivePath, "乙的外部修改")
		missingDuringRead := m.ReadActivePrompt(func(ref manager.EntryRef) manager.Result[manager.PromptDocument] {
			if err := os.Remove(secondFile); err != nil {
				t.Fatal(err)
			}
			// Simulate the normal reader seeing removal just after the
			// selection probe, without another status lookup.
			return manager.Result[manager.PromptDocument]{
				Error: &manager.Failure{Code: manager.ErrorNotFound, Message: "文件已不存在"},
			}
		})
		assertActiveMissing(t, missingDuringRead)
		writeFile(t, secondFile, replacementText)
		assertActiveMissing(t, m.ReadActivePrompt(store.ReadPrompt))
	case "refresh-and-delete":
		read(secondActivePath, replacementText)
		if err := os.Remove(secondFile); err != nil {
			t.Fatal(err)
		}
		assertState(t, m.LibraryStatus().Value, root, secondActivePath, manager.ActiveMissing)
		writeFile(t, secondFile, replacementText)
		assertActiveMissing(t, m.ReadActivePrompt(store.ReadPrompt))
		movedPath := "分类乙/另一路径.md"
		moved := m.MoveEntry(manager.MoveEntryRequest{
			Entry: manager.EntryRef{LibraryID: id, Path: secondActivePath}, NewPath: movedPath,
		})
		if moved.Error != nil || moved.Value == nil || moved.Value.Path != movedPath {
			t.Fatalf("move inactive replacement: %+v, %+v", moved.Value, moved.Error)
		}
		assertState(t, m.LibraryStatus().Value, root, secondActivePath, manager.ActiveMissing)
		if err := os.Rename(filepath.Join(root, filepath.FromSlash(movedPath)), secondFile); err != nil {
			t.Fatal(err)
		}
	case "restart-after-deletion", "restart-after-refresh":
		assertState(t, initial.Value, root, secondActivePath, manager.ActiveMissing)
		assertActiveMissing(t, m.ReadActivePrompt(func(manager.EntryRef) manager.Result[manager.PromptDocument] {
			t.Fatal("a known missing selection must not invoke the optimizer file reader")
			return manager.Result[manager.PromptDocument]{}
		}))
		reselected := m.SetActivePrompt(manager.EntryRef{LibraryID: id, Path: secondActivePath})
		assertState(t, reselected.Value, root, secondActivePath, manager.ActiveReady)
		read(secondActivePath, replacementText)
	case "restart-after-reselection":
		read(secondActivePath, replacementText)
	case "retry-loss-recording":
		read(secondActivePath, replacementText)
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		configPath := filepath.Join(filepath.Dir(exe), "config.json")
		backup := configPath + ".backup"
		if err := os.Rename(configPath, backup); err != nil {
			t.Fatal(err)
		}
		makeDir(t, configPath)
		if err := os.Remove(secondFile); err != nil {
			t.Fatal(err)
		}
		assertFailure(t, m.LibraryStatus().Error, manager.ErrorConfigWrite)
		writeFile(t, secondFile, replacementText)
		assertFailure(t, m.ReadActivePrompt(store.ReadPrompt).Error, manager.ErrorConfigWrite)
		if err := os.Remove(configPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(backup, configPath); err != nil {
			t.Fatal(err)
		}
		assertState(t, m.LibraryStatus().Value, root, secondActivePath, manager.ActiveMissing)
		assertActiveMissing(t, m.ReadActivePrompt(store.ReadPrompt))
		reselected := m.SetActivePrompt(manager.EntryRef{LibraryID: id, Path: secondActivePath})
		assertState(t, reselected.Value, root, secondActivePath, manager.ActiveReady)
	default:
		t.Fatalf("unknown phase %q", phase)
	}
}

func assertActiveMissing(t *testing.T, result manager.Result[manager.PromptDocument]) {
	t.Helper()
	assertFailure(t, result.Error, manager.ErrorNotFound)
	if result.Value != nil || !strings.Contains(result.Error.Message, "重新选择") {
		t.Fatalf("expected to guide reselection, got value=%+v error=%+v", result.Value, result.Error)
	}
}
