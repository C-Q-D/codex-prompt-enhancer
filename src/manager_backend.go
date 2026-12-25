package main

import (
	"errors"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/browser"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/editor"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager/library"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type managerBackend struct {
	library *library.Manager
	scanner *browser.Scanner
	editor  *editor.Store
	mutate  sync.Mutex
	notify  func(manager.RefreshNotice)
	fail    atomic.Bool
}

var _ manager.Backend = (*managerBackend)(nil)

func newManagerBackend(picker library.Picker, notify func(manager.RefreshNotice), failOnce bool) *managerBackend {
	lib := library.Open(picker)
	backend := &managerBackend{
		library: lib,
		scanner: browser.NewScanner(lib),
		editor:  editor.New(lib.LibraryStatus),
		notify:  notify,
	}
	backend.fail.Store(failOnce)
	return backend
}

func (b *managerBackend) LibraryStatus() manager.Result[manager.LibraryState] {
	return b.library.LibraryStatus()
}

func (b *managerBackend) ChooseLibrary(request manager.LibraryChangeRequest) manager.Result[manager.LibraryChange] {
	b.mutate.Lock()
	defer b.mutate.Unlock()

	result := b.library.ChooseLibrary(request)
	if result.Error == nil && result.Value != nil && result.Value.State != nil && !result.Value.Cancelled {
		b.notify(manager.RefreshNotice{LibraryID: result.Value.State.LibraryID, Reason: manager.RefreshLibraryChange})
	}
	return result
}

func (b *managerBackend) ScanLibrary(id manager.LibraryID) manager.Result[manager.LibrarySnapshot] {
	if b.fail.Swap(false) {
		return managerError[manager.LibrarySnapshot](manager.ErrorIO, "暂时无法读取提示词库。请重试。")
	}
	return b.scanner.ScanLibrary(id)
}

func (b *managerBackend) ReadPrompt(file manager.EntryRef) manager.Result[manager.PromptDocument] {
	return b.editor.ReadPrompt(file)
}

func (b *managerBackend) ReadActivePrompt() manager.Result[manager.PromptDocument] {
	return b.library.ReadActivePrompt(b.editor.ReadPrompt)
}

func (b *managerBackend) CreatePrompt(request manager.CreatePromptRequest) manager.Result[manager.PromptDocument] {
	b.mutate.Lock()
	defer b.mutate.Unlock()

	if name, valid := editor.PromptFileName(request.Name); valid {
		status := b.library.LibraryStatus()
		if status.Error != nil {
			return manager.Result[manager.PromptDocument]{Error: status.Error}
		}
		state := status.Value
		if state != nil && state.LibraryID == request.Directory.LibraryID &&
			samePromptDestination(state, request.Directory.Path, name) {
			if state.Active.Status == manager.ActiveMissing {
				return managerError[manager.PromptDocument](manager.ErrorProtected, "当前元提示词已失效。请先将其他元提示词设为当前使用，再重试。")
			}
			// The active file may be deleted after this check. Reject the
			// duplicate before any create can refill the active pathname.
			return managerError[manager.PromptDocument](manager.ErrorAlreadyExists, "已有同名文件，请更换名称")
		}
	}

	result := b.editor.CreatePrompt(request)
	if result.Error == nil && result.Value != nil {
		b.notify(manager.RefreshNotice{LibraryID: result.Value.File.LibraryID, Reason: manager.RefreshMutation})
	}
	return result
}

func samePromptDestination(state *manager.LibraryState, directory, name string) bool {
	if !strings.EqualFold(name, path.Base(state.Active.Path)) {
		return false
	}
	destinationParent := path.Join(".", directory)
	activeParent := path.Dir(state.Active.Path)
	if destinationParent == activeParent {
		return true
	}
	// The same Windows directory may be referenced with different casing or
	// by its short name. Compare the actual directories before creating.
	root, err := os.OpenRoot(state.Root)
	if err != nil {
		return false
	}
	defer root.Close()
	activeDir, err := root.Stat(activeParent)
	if err != nil {
		return false
	}
	destinationDir, err := root.Stat(destinationParent)
	return err == nil && os.SameFile(activeDir, destinationDir)
}

func (b *managerBackend) SavePrompt(request manager.SavePromptRequest) manager.Result[manager.PromptDocument] {
	b.mutate.Lock()
	defer b.mutate.Unlock()

	result := b.editor.SavePrompt(request)
	if result.Error == nil && result.Value != nil {
		b.notify(manager.RefreshNotice{LibraryID: result.Value.File.LibraryID, Reason: manager.RefreshMutation})
	}
	return result
}

func (b *managerBackend) SetActivePrompt(entry manager.EntryRef) manager.Result[manager.LibraryState] {
	b.mutate.Lock()
	defer b.mutate.Unlock()

	result := b.library.SetActivePrompt(entry)
	if result.Error == nil && result.Value != nil {
		b.notify(manager.RefreshNotice{LibraryID: result.Value.LibraryID, Reason: manager.RefreshMutation})
	}
	return result
}

func (b *managerBackend) CreateDirectory(entry manager.EntryRef, name string) manager.Result[manager.EntryRef] {
	b.mutate.Lock()
	defer b.mutate.Unlock()

	result := b.library.CreateDirectory(entry, name)
	if result.Error == nil && result.Value != nil {
		b.notify(manager.RefreshNotice{LibraryID: result.Value.LibraryID, Reason: manager.RefreshMutation})
	}
	return result
}

func (b *managerBackend) MoveEntry(request manager.MoveEntryRequest) manager.Result[manager.EntryRef] {
	b.mutate.Lock()
	defer b.mutate.Unlock()

	result := b.library.MoveEntry(request)
	// A rollback that failed can report the actual on-disk destination together with an error.
	if result.Value != nil {
		b.notify(manager.RefreshNotice{LibraryID: result.Value.LibraryID, Reason: manager.RefreshMutation})
	}
	return result
}

func (b *managerBackend) RecycleEntry(entry manager.EntryRef) manager.Result[manager.EntryRef] {
	b.mutate.Lock()
	defer b.mutate.Unlock()

	result := b.library.RecycleEntry(entry)
	if result.Error == nil && result.Value != nil {
		b.notify(manager.RefreshNotice{LibraryID: result.Value.LibraryID, Reason: manager.RefreshMutation})
	}
	return result
}

func managerError[T any](code manager.ErrorCode, message string) manager.Result[T] {
	return manager.Result[T]{Error: &manager.Failure{Code: code, Message: message}}
}

func chooseManagerFolder(app *application.App, windows *manager.Windows, title string) (string, error) {
	window := windows.Active()
	if window == nil {
		return "", errors.New("management window is closed")
	}
	path, err := app.Dialog.OpenFile().
		SetTitle(title).
		CanChooseFiles(false).
		CanChooseDirectories(true).
		CanCreateDirectories(true).
		AttachToWindow(window).
		PromptForSingleSelection()
	// Wails v3.1.0 returns the private cfd cancellation error unchanged.
	if err != nil && err.Error() == "cancelled by user" {
		return "", nil
	}
	return path, err
}
