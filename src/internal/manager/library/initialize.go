package library

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/C-Q-D/codex-prompt-enhancer/assets/prompts"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/config"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

func (m *Manager) initialize(path string) manager.Result[manager.LibraryChange] {
	if !filepath.IsAbs(path) {
		return changeFailure(manager.ErrorInvalidPath, "请选择一个有效的本地文件夹。")
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return folderFailure(err)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return folderFailure(err)
	}
	defer root.Close()

	name, err := defaultName(root)
	if err != nil {
		return folderFailure(err)
	}
	selection := config.Selection{LibraryRoot: filepath.Clean(path), ActivePrompt: name}
	staged, err := m.store.Stage(selection)
	if err != nil {
		return configWriteFailure()
	}
	defer staged.Discard()

	created, backup, err := ensureDefaultPrompt(root, name)
	if err != nil {
		return folderFailure(err)
	}
	if err := staged.Commit(m.selection); err != nil {
		if backup != "" {
			if restoreErr := root.Rename(backup, name); restoreErr != nil {
				return changeFailure(manager.ErrorConfigWrite, "配置保存失败。请从所选目录中的 "+backup+" 恢复原默认元提示词。")
			}
		}
		if errors.Is(err, config.ErrChanged) {
			return changeFailure(manager.ErrorConfigWrite, configChangedMessage)
		}
		if m.selection == nil && errors.Is(err, fs.ErrExist) {
			if saved, readErr := m.store.Load(); readErr == nil && saved != nil {
				m.loaded = false
				return changeFailure(manager.ErrorStaleLibrary, "已从另一个窗口选择存储目录，请重新打开管理界面。")
			}
		}
		if created {
			return changeFailure(manager.ErrorConfigWrite, "默认元提示词已写入所选文件夹，但配置无法保存。请将程序移到可写位置后重试。")
		}
		return configWriteFailure()
	}
	if backup != "" {
		if err := root.Remove(backup); err != nil {
			log.Printf("无法清理默认元提示词回滚副本 %s: %v", backup, err)
		}
	}
	m.selection = &selection
	m.activeLossPending = false
	m.id = rand.Text()
	state := manager.LibraryState{
		LibraryID: m.id,
		Root:      selection.LibraryRoot,
		Active:    manager.ActiveSelection{Path: name, Status: manager.ActiveReady},
	}
	return manager.Result[manager.LibraryChange]{Value: &manager.LibraryChange{State: &state}}
}

// defaultName preserves the actual spelling when Windows resolves an existing
// case variant of the default filename.
func defaultName(root *os.Root) (string, error) {
	name := prompts.DefaultName
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return name, nil
	} else if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fs.ErrInvalid
	}
	dir, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(64)
		for _, existing := range names {
			if existing == name {
				return name, nil
			}
			if strings.EqualFold(existing, name) {
				if variant, statErr := root.Lstat(existing); statErr == nil && os.SameFile(info, variant) {
					return existing, nil
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return "", fs.ErrNotExist
		}
		if err != nil {
			return "", err
		}
	}
}

func ensureDefaultPrompt(root *os.Root, name string) (created bool, backup string, err error) {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
	if err == nil {
		if err := writeDefault(file); err != nil {
			return false, "", errors.Join(err, root.Remove(name))
		}
		return true, "", readablePrompt(root, name)
	}
	if !errors.Is(err, fs.ErrExist) {
		return false, "", err
	}
	if err := readablePrompt(root, name); err != nil {
		return false, "", err
	}
	info, err := root.Lstat(name)
	if err != nil {
		return false, "", err
	}
	if !info.Mode().IsRegular() {
		return false, "", fs.ErrInvalid
	}

	// Keep the writable-directory check even when preserving an existing template.
	tmp := ".library-" + rand.Text() + ".tmp"
	file, err = root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
	if err != nil {
		return false, "", err
	}
	if info.Size() == int64(len(prompts.DefaultMarkdown)) || !info.ModTime().Before(prompts.DefaultVersionTime()) {
		return false, "", errors.Join(file.Close(), root.Remove(tmp))
	}
	if err := writeDefault(file); err != nil {
		return false, "", errors.Join(err, root.Remove(tmp))
	}
	// Keep the original in place until atomic replacement, even on volumes without hard links.
	backup = ".library-" + rand.Text() + ".bak"
	if err := copyForRollback(root, name, backup, info); err != nil {
		return false, "", errors.Join(err, root.Remove(tmp))
	}
	current, err := root.Lstat(name)
	if err == nil && (!os.SameFile(info, current) || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime())) {
		err = fs.ErrInvalid
	}
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		return false, "", errors.Join(err, root.Remove(tmp), root.Remove(backup))
	}
	return false, backup, nil
}

// The metadata decision is final. Copy bytes only for rollback on config failure.
func copyForRollback(root *os.Root, name, backup string, info fs.FileInfo) error {
	src, err := root.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	current, err := src.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) {
		return fs.ErrInvalid
	}
	dst, err := root.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(dst, src)
	if err == nil && n != info.Size() {
		err = fs.ErrInvalid
	}
	if err == nil {
		err = dst.Sync()
	}
	err = errors.Join(err, dst.Close())
	if err == nil {
		err = root.Chtimes(backup, info.ModTime(), info.ModTime())
	}
	if err != nil {
		return errors.Join(err, root.Remove(backup))
	}
	return nil
}

func writeDefault(file *os.File) error {
	_, err := file.WriteString(prompts.DefaultMarkdown)
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

const (
	configWriteMessage   = "无法把配置写入程序所在文件夹。请将程序移到可写位置后重试。"
	configChangedMessage = "程序旁的 config.json 已变化，请重启程序后重试。"
)

func configWriteFailure() manager.Result[manager.LibraryChange] {
	return changeFailure(manager.ErrorConfigWrite, configWriteMessage)
}
