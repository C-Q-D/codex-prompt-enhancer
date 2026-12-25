// Package library owns the manager's persisted library selection.
package library

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/config"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

var errRecordActiveLoss = errors.New("record missing active prompt")

// Picker returns an absolute folder path, or an empty path when cancelled.
type Picker func(title string) (string, error)

type Manager struct {
	mu      sync.Mutex
	picker  Picker
	picking bool

	loaded    bool
	store     config.Store
	selection *config.Selection
	id        manager.LibraryID
	// Keep a detected loss even if config.json could not be updated yet.
	activeLossPending bool
}

func Open(pick Picker) *Manager {
	return &Manager{picker: pick}
}

func (m *Manager) LibraryStatus() manager.Result[manager.LibraryState] {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.libraryStatusLocked()
}

func (m *Manager) libraryStatusLocked() manager.Result[manager.LibraryState] {
	if problem := m.load(); problem != nil {
		return manager.Result[manager.LibraryState]{Error: problem}
	}
	if m.selection == nil {
		return manager.Result[manager.LibraryState]{}
	}
	state, err := m.state()
	if err != nil {
		return activeFileFailure(err)
	}
	return manager.Result[manager.LibraryState]{Value: &state}
}

func (m *Manager) ChooseLibrary(request manager.LibraryChangeRequest) manager.Result[manager.LibraryChange] {
	title, problem := m.startPicker(request)
	if problem != nil {
		return manager.Result[manager.LibraryChange]{Error: problem}
	}

	path, pickerErr := m.picker(title)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.picking = false
	if pickerErr != nil {
		return changeFailure(manager.ErrorIO, "无法打开文件夹选择器，请重试。")
	}
	if path == "" {
		return manager.Result[manager.LibraryChange]{Value: &manager.LibraryChange{Cancelled: true}}
	}
	if request.LibraryID != m.id {
		return changeFailure(manager.ErrorStaleLibrary, "提示词库已更换，请重新选择文件夹。")
	}
	if request.Mode == manager.LibraryMigrate {
		return m.migrate(path)
	}
	return m.initialize(path)
}

// CommitActivePrompt is the persistence step for enabling a prompt or moving
// the currently active prompt. After a move, pass the resulting path and
// restore the original entry if saving the selection fails.
func (m *Manager) CommitActivePrompt(ref manager.EntryRef) manager.Result[manager.LibraryState] {
	m.mu.Lock()
	defer m.mu.Unlock()

	if problem := m.load(); problem != nil {
		return manager.Result[manager.LibraryState]{Error: problem}
	}
	if m.selection == nil {
		return stateFailure(manager.ErrorNoLibrary, "请先选择提示词库。")
	}
	if ref.LibraryID != m.id {
		return stateFailure(manager.ErrorStaleLibrary, "提示词库已更换，请重新选择元提示词。")
	}
	if !validPromptPath(ref.Path) {
		return stateFailure(manager.ErrorInvalidPath, "请选择库内的 Markdown 文件。")
	}
	root, err := os.OpenRoot(m.selection.LibraryRoot)
	if err != nil {
		return activeFileFailure(err)
	}
	defer root.Close()
	relative, _ := filepath.Localize(ref.Path)
	if err := readablePrompt(root, relative); err != nil {
		return activeFileFailure(err)
	}

	next := *m.selection
	next.ActivePrompt = ref.Path
	next.ActivePromptMissing = false
	if err := m.saveSelection(next); errors.Is(err, config.ErrChanged) {
		return stateFailure(manager.ErrorConfigWrite, configChangedMessage)
	} else if err != nil {
		return stateFailure(manager.ErrorConfigWrite, configWriteMessage)
	}

	state := manager.LibraryState{
		LibraryID: m.id,
		Root:      filepath.Clean(next.LibraryRoot),
		Active:    manager.ActiveSelection{Status: manager.ActiveReady, Path: ref.Path},
	}
	return manager.Result[manager.LibraryState]{Value: &state}
}

func (m *Manager) saveSelection(next config.Selection) error {
	staged, err := m.store.Stage(next)
	if err != nil {
		return err
	}
	defer staged.Discard()
	if err := staged.Commit(m.selection); err != nil {
		return err
	}
	m.selection = &next
	m.activeLossPending = false
	return nil
}

func stateFailure(code manager.ErrorCode, message string) manager.Result[manager.LibraryState] {
	return manager.Result[manager.LibraryState]{Error: &manager.Failure{Code: code, Message: message}}
}

func activeFileFailure(err error) manager.Result[manager.LibraryState] {
	switch {
	case errors.Is(err, errRecordActiveLoss):
		if errors.Is(err, config.ErrChanged) {
			return stateFailure(manager.ErrorConfigWrite, "当前元提示词已失效，且程序旁的配置已变化。请重启程序后重新选择。")
		}
		return stateFailure(manager.ErrorConfigWrite, "当前元提示词已失效。无法记录失效状态，请检查程序目录的写入权限后重新选择。")
	case errors.Is(err, fs.ErrNotExist):
		return stateFailure(manager.ErrorNotFound, "无法找到所选元提示词，请重新选择。")
	case errors.Is(err, fs.ErrPermission):
		return stateFailure(manager.ErrorPermissionDenied, "无法读取所选元提示词，请检查文件访问权限。")
	case errors.Is(err, fs.ErrInvalid):
		return stateFailure(manager.ErrorInvalidPath, "请选择库内可读取的 Markdown 文件。")
	default:
		return stateFailure(manager.ErrorIO, "无法读取所选元提示词，请检查文件后重试。")
	}
}

func (m *Manager) startPicker(request manager.LibraryChangeRequest) (string, *manager.Failure) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if problem := m.load(); problem != nil {
		return "", problem
	}
	if request.LibraryID != m.id {
		return "", &manager.Failure{Code: manager.ErrorStaleLibrary, Message: "提示词库已更换，请重新选择文件夹。"}
	}

	var title string
	switch request.Mode {
	case manager.LibraryInitialize:
		if m.selection != nil {
			return "", &manager.Failure{Code: manager.ErrorStaleLibrary, Message: "已经选择存储目录。"}
		}
		title = "选择存储目录"
	case manager.LibraryNew, manager.LibraryMigrate:
		if m.selection == nil {
			return "", &manager.Failure{Code: manager.ErrorNoLibrary, Message: "请先选择提示词库。"}
		}
		title = "新建提示词库"
		if request.Mode == manager.LibraryMigrate {
			title = "迁移现有提示词库"
		}
	default:
		return "", &manager.Failure{Code: manager.ErrorUnavailable, Message: "当前操作无法选择存储目录。"}
	}

	if m.picking || m.picker == nil {
		return "", &manager.Failure{Code: manager.ErrorUnavailable, Message: "文件夹选择器暂时不可用。"}
	}
	m.picking = true
	return title, nil
}

// load distinguishes a missing configuration from a broken one. The latter
// must never send the user into initialization and overwrite their selection.
func (m *Manager) load() *manager.Failure {
	if m.loaded {
		return nil
	}
	store, err := config.BesideExecutable()
	if err != nil {
		return &manager.Failure{Code: manager.ErrorIO, Message: "无法确定程序所在位置，无法读取 config.json。"}
	}
	saved, err := store.Load()
	if err != nil {
		return &manager.Failure{Code: manager.ErrorIO, Message: "无法读取程序旁的 config.json，请检查文件内容和访问权限。"}
	}
	if saved != nil {
		if saved.ActivePrompt != "" && !validPromptPath(saved.ActivePrompt) {
			return &manager.Failure{Code: manager.ErrorInvalidPath, Message: "config.json 中的当前元提示词路径无效。"}
		}
		m.id = rand.Text()
	}
	m.selection = saved
	m.store = store
	m.loaded = true
	return nil
}

func (m *Manager) state() (manager.LibraryState, error) {
	state := manager.LibraryState{
		LibraryID: m.id,
		Root:      filepath.Clean(m.selection.LibraryRoot),
		Active:    manager.ActiveSelection{Path: m.selection.ActivePrompt, Status: manager.ActiveNone},
	}
	if state.Active.Path == "" {
		return state, nil
	}
	if !m.selection.ActivePromptMissing && !m.activeLossPending {
		err := m.checkActiveFile(state.Active.Path)
		switch {
		case err == nil:
			state.Active.Status = manager.ActiveReady
			return state, nil
		case !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrInvalid):
			return manager.LibraryState{}, err
		}
	}
	if err := m.rememberActiveLoss(); err != nil {
		return manager.LibraryState{}, err
	}
	state.Active.Status = manager.ActiveMissing
	return state, nil
}

func (m *Manager) rememberActiveLoss() error {
	if m.selection.ActivePromptMissing {
		return nil
	}
	m.activeLossPending = true
	next := *m.selection
	next.ActivePromptMissing = true
	if err := m.saveSelection(next); err != nil {
		return errors.Join(errRecordActiveLoss, err)
	}
	return nil
}

func (m *Manager) checkActiveFile(relativePath string) error {
	root, err := os.OpenRoot(m.selection.LibraryRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	path, err := filepath.Localize(relativePath)
	if err != nil {
		return err
	}
	return readablePrompt(root, path)
}

func validPromptPath(path string) bool {
	if path == "." || !fs.ValidPath(path) || strings.ContainsAny(path, "\\:") ||
		!strings.EqualFold(filepath.Ext(path), ".md") || strings.EqualFold(filepath.Base(path), ".md") {
		return false
	}
	_, err := filepath.Localize(path)
	return err == nil
}

func readablePrompt(root *os.Root, path string) error {
	for parent := filepath.Dir(path); parent != "."; parent = filepath.Dir(parent) {
		info, err := root.Lstat(parent)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&fs.ModeIrregular != 0 {
			return fs.ErrInvalid
		}
	}
	info, err := root.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fs.ErrInvalid
	}
	file, err := root.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() {
		return fs.ErrInvalid
	}
	return nil
}

func changeFailure(code manager.ErrorCode, message string) manager.Result[manager.LibraryChange] {
	return manager.Result[manager.LibraryChange]{Error: &manager.Failure{Code: code, Message: message}}
}

func folderFailure(err error) manager.Result[manager.LibraryChange] {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return changeFailure(manager.ErrorPermissionDenied, "无法写入所选文件夹，请选择可写入的文件夹并重试。")
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrInvalid):
		return changeFailure(manager.ErrorInvalidPath, "所选位置已失效，或根目录中的默认元提示词不是可读取的文件。请选择有效的文件夹。")
	default:
		return changeFailure(manager.ErrorIO, "无法在所选文件夹中准备默认元提示词，请检查文件夹和文件权限后重试。")
	}
}
