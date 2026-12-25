package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
	winplatform "github.com/C-Q-D/codex-prompt-enhancer/internal/platform/windows"
)

func (m *Manager) RecycleEntry(entry manager.EntryRef) manager.Result[manager.EntryRef] {
	m.mu.Lock()
	defer m.mu.Unlock()
	if problem := m.load(); problem != nil {
		return manager.Result[manager.EntryRef]{Error: problem}
	}
	if m.selection == nil {
		return recycleFailure(manager.ErrorNoLibrary, "请先选择提示词库。")
	}
	if entry.LibraryID != m.id {
		return recycleFailure(manager.ErrorStaleLibrary, "提示词库已更换，请重新选择要删除的项目。")
	}
	if entry.Path == "" || entry.Path == "." {
		return recycleFailure(manager.ErrorProtected, "提示词库根目录不能删除。")
	}
	if !fs.ValidPath(entry.Path) || strings.ContainsAny(entry.Path, "\\:") {
		return invalidRecyclePath()
	}
	relative, err := filepath.Localize(entry.Path)
	if err != nil {
		return invalidRecyclePath()
	}
	rootPath, err := filepath.EvalSymlinks(m.selection.LibraryRoot)
	if err != nil {
		return recycleEntryError(err)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return recycleEntryError(err)
	}
	defer root.Close()

	// Validate every component before passing an absolute path to the Shell.
	var target fs.FileInfo
	var prefix string
	for _, component := range strings.Split(entry.Path, "/") {
		if strings.HasSuffix(component, ".") || strings.HasSuffix(component, " ") {
			return invalidRecyclePath()
		}
		prefix = filepath.Join(prefix, component)
		target, err = root.Lstat(prefix)
		if err != nil {
			return recycleEntryError(err)
		}
		if target.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || prefix != relative && !target.IsDir() {
			return invalidRecyclePath()
		}
	}
	if !target.IsDir() && !(target.Mode().IsRegular() && validPromptPath(entry.Path)) {
		return invalidRecyclePath()
	}

	if protected := recycleProtection(root, target, entry.Path, m.selection.ActivePrompt); protected != "" {
		return recycleFailure(manager.ErrorProtected, protected)
	}
	path := filepath.Join(rootPath, relative)
	if err := winplatform.Recycle(path); err != nil {
		if errors.Is(err, winplatform.ErrRecycleCancelled) {
			return recycleFailure(manager.ErrorRecycle, "Windows 已取消回收。")
		}
		return recycleFailure(manager.ErrorRecycle, "无法移入 Windows 回收站，请检查此位置及文件权限后重试。")
	}
	return manager.Result[manager.EntryRef]{Value: &entry}
}

func recycleProtection(root *os.Root, target fs.FileInfo, entry, active string) string {
	if active == "" {
		return ""
	}
	active = filepath.FromSlash(active)
	if !target.IsDir() {
		if strings.EqualFold(filepath.FromSlash(entry), active) || sameRecycleEntry(root, active, target) {
			return "此元提示词正在使用，请先切换到另一份元提示词。"
		}
		return ""
	}

	// A missing document can still have existing ancestors. File identities
	// also match Windows short names and the resolved locations of links.
	const protectedFolder = "包含使用中的元提示词，请先切换到此文件夹之外的元提示词。"
	for ancestor := filepath.Dir(active); ancestor != "."; ancestor = filepath.Dir(ancestor) {
		if strings.EqualFold(entry, filepath.ToSlash(ancestor)) || sameRecycleEntry(root, ancestor, target) {
			return protectedFolder
		}
		abs := filepath.Join(root.Name(), ancestor)
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil || resolved == abs {
			continue
		}
		relative, err := filepath.Rel(root.Name(), resolved)
		if err != nil || !filepath.IsLocal(relative) {
			continue
		}
		for folder := filepath.Dir(relative); folder != "."; folder = filepath.Dir(folder) {
			if sameRecycleEntry(root, folder, target) {
				return protectedFolder
			}
		}
	}
	return ""
}

func sameRecycleEntry(root *os.Root, path string, target fs.FileInfo) bool {
	info, err := root.Stat(path)
	return err == nil && os.SameFile(target, info)
}

func invalidRecyclePath() manager.Result[manager.EntryRef] {
	return recycleFailure(manager.ErrorInvalidPath, "请选择提示词库内的元提示词或普通文件夹。")
}

func recycleEntryError(err error) manager.Result[manager.EntryRef] {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return recycleFailure(manager.ErrorNotFound, "要删除的项目已不存在，请刷新提示词库。")
	case errors.Is(err, fs.ErrPermission):
		return recycleFailure(manager.ErrorPermissionDenied, "没有访问此项目的权限，请检查权限后重试。")
	default:
		return recycleFailure(manager.ErrorIO, "无法读取要删除的项目。")
	}
}

func recycleFailure(code manager.ErrorCode, message string) manager.Result[manager.EntryRef] {
	return manager.Result[manager.EntryRef]{Error: &manager.Failure{Code: code, Message: message}}
}
