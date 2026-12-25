package library

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/config"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

func (m *Manager) CreateDirectory(parent manager.EntryRef, name string) manager.Result[manager.EntryRef] {
	m.mu.Lock()
	defer m.mu.Unlock()

	name = strings.TrimSpace(name)
	if !validOrganizeName(name) {
		return entryFailure(manager.ErrorInvalidName, "请输入有效的文件夹名称。")
	}
	if !validLibraryPath(parent.Path, true) {
		return entryFailure(manager.ErrorInvalidPath, "请选择提示词库内的文件夹。")
	}
	root, problem := m.openOrganizeRoot(parent.LibraryID)
	if problem != nil {
		return manager.Result[manager.EntryRef]{Error: problem}
	}
	defer root.Close()

	dir, err := openLibraryDirectory(root, parent.Path)
	if err != nil {
		return organizeFailure(err, "新建文件夹", "此处已有同名项，请更换名称。")
	}
	defer dir.Close()
	if err := checkOrganizeConflict(dir, name, ""); err != nil {
		return organizeFailure(err, "新建文件夹", "此处已有同名项，请更换名称。")
	}
	if err := dir.Mkdir(name, 0777); err != nil {
		return organizeFailure(err, "新建文件夹", "此处已有同名项，请更换名称。")
	}
	return entrySuccess(manager.EntryRef{LibraryID: parent.LibraryID, Path: path.Join(parent.Path, name)})
}

func (m *Manager) MoveEntry(request manager.MoveEntryRequest) manager.Result[manager.EntryRef] {
	m.mu.Lock()
	defer m.mu.Unlock()

	before := request.Entry
	after := manager.EntryRef{LibraryID: before.LibraryID, Path: request.NewPath}
	if !validLibraryPath(before.Path, false) || !validLibraryPath(after.Path, false) {
		return entryFailure(manager.ErrorInvalidPath, "请选择提示词库内的有效路径。")
	}
	fromParent, fromName := splitOrganizePath(before.Path)
	toParent, toName := splitOrganizePath(after.Path)
	root, problem := m.openOrganizeRoot(before.LibraryID)
	if problem != nil {
		return manager.Result[manager.EntryRef]{Error: problem}
	}
	defer root.Close()

	const conflict = "目标位置已有同名项，请更换名称或文件夹。"
	source, err := openLibraryDirectory(root, fromParent)
	if err != nil {
		return organizeFailure(err, "整理", conflict)
	}
	defer source.Close()
	info, err := source.Lstat(fromName)
	if err != nil {
		return organizeFailure(err, "整理", conflict)
	}
	switch {
	case info.IsDir():
		if _, contained := organizeSuffix(toParent, before.Path); contained {
			return entryFailure(manager.ErrorInvalidPath, "不能将文件夹移动到自身或其子文件夹。")
		}
	case info.Mode().IsRegular() && validPromptPath(before.Path):
		if !validPromptPath(after.Path) || strings.EqualFold(toName, ".md") {
			return entryFailure(manager.ErrorInvalidName, "请输入有效的元提示词名称。")
		}
	default:
		return entryFailure(manager.ErrorInvalidPath, "只能整理普通文件夹和 Markdown 文件。")
	}
	if before.Path == after.Path {
		return entrySuccess(after)
	}
	if fromName != toName {
		stem := toName
		if !info.IsDir() {
			stem = strings.TrimSuffix(toName, path.Ext(toName))
		}
		if !validOrganizeName(stem) {
			return entryFailure(manager.ErrorInvalidName, "请输入有效的名称。")
		}
	}
	destination, err := openLibraryDirectory(root, toParent)
	if err != nil {
		return organizeFailure(err, "整理", conflict)
	}
	defer destination.Close()
	ignore := ""
	if fromParent == toParent {
		ignore = fromName
	}
	if err := checkOrganizeConflict(destination, toName, ignore); err != nil {
		return organizeFailure(err, "整理", conflict)
	}

	move, err := openOrganizeMove(source, fromName, info)
	if err != nil {
		return organizeFailure(err, "整理", conflict)
	}
	defer move.Close()

	newActive, problem := m.organizedActivePath(root.Lstat, before.Path, after.Path, info)
	if problem != nil {
		return manager.Result[manager.EntryRef]{Error: problem}
	}
	var staged *config.PendingWrite
	next := *m.selection
	if newActive != "" {
		next.ActivePrompt = newActive
		staged, err = m.store.Stage(next)
		if err != nil {
			return entryFailure(manager.ErrorConfigWrite, configWriteMessage)
		}
		defer staged.Discard()
	}
	if err := move.Rename(destination, toName); err != nil {
		return organizeFailure(err, "整理", conflict)
	}
	if staged == nil {
		return entrySuccess(after)
	}
	if err := staged.Commit(m.selection); err != nil {
		if move.Rename(source, fromName) != nil {
			result := entryFailure(manager.ErrorConfigWrite, "无法保存当前元提示词路径，也无法恢复原位置。请核对「"+before.Path+"」和「"+after.Path+"」，并重新设置当前使用的元提示词。")
			if current, err := root.Lstat(after.Path); err == nil && os.SameFile(info, current) {
				result.Value = &after
			}
			return result
		}
		if errors.Is(err, config.ErrChanged) {
			return entryFailure(manager.ErrorConfigWrite, "配置已被其他进程修改，原位置已恢复。请重启程序后重试。")
		}
		return entryFailure(manager.ErrorConfigWrite, "无法保存当前元提示词路径，原位置已恢复。请检查程序目录的写入权限。")
	}
	m.selection = &next
	return entrySuccess(after)
}

func (m *Manager) organizedActivePath(lstat func(string) (fs.FileInfo, error), source, destination string, sourceInfo fs.FileInfo) (string, *manager.Failure) {
	active := m.selection.ActivePrompt
	suffix, sourceMatches := organizeSuffix(active, source)
	_, destinationMatches := organizeSuffix(active, destination)
	if !sourceMatches && !destinationMatches {
		return "", nil
	}

	state, err := m.state()
	if errors.Is(err, errRecordActiveLoss) {
		return "", activeFileFailure(err).Error
	}
	if err != nil {
		return "", organizeFailure(err, "核对当前元提示词", "").Error
	}
	if destinationMatches && state.Active.Status == manager.ActiveMissing {
		return "", entryFailure(manager.ErrorProtected, "当前元提示词已失效。请先将其他元提示词设为当前使用，再重试。").Error
	}
	if !sourceMatches || state.Active.Status != manager.ActiveReady {
		return "", nil
	}

	activeSource := active[:len(active)-len(suffix)]
	info, err := lstat(activeSource)
	if err != nil {
		return "", organizeFailure(err, "核对当前元提示词", "").Error
	}
	if !os.SameFile(sourceInfo, info) {
		if source == activeSource {
			return "", entryFailure(manager.ErrorConflict, "当前元提示词的位置已变化，请刷新提示词库后重试。").Error
		}
		return "", nil
	}
	return destination + suffix, nil
}

func (m *Manager) openOrganizeRoot(id manager.LibraryID) (*os.Root, *manager.Failure) {
	if problem := m.load(); problem != nil {
		return nil, problem
	}
	if m.selection == nil {
		return nil, entryFailure(manager.ErrorNoLibrary, "请先选择提示词库。").Error
	}
	if id != m.id {
		return nil, entryFailure(manager.ErrorStaleLibrary, "提示词库已更换，请在当前库中重试。").Error
	}
	root, err := os.OpenRoot(m.selection.LibraryRoot)
	if err != nil {
		return nil, organizeFailure(err, "打开提示词库", "").Error
	}
	return root, nil
}

func validLibraryPath(value string, allowRoot bool) bool {
	if value == "" {
		return allowRoot
	}
	if value == "." || !fs.ValidPath(value) {
		return false
	}
	for component := range strings.SplitSeq(value, "/") {
		if !validOrganizeComponent(component) {
			return false
		}
	}
	return true
}

func validOrganizeComponent(name string) bool {
	if name == "" || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	for _, character := range name {
		if character < 32 || strings.ContainsRune(`\/:*?"<>|`, character) {
			return false
		}
	}
	_, err := filepath.Localize(name)
	return err == nil
}

func validOrganizeName(name string) bool {
	return validOrganizeComponent(name) && len(utf16.Encode([]rune(name))) <= 80
}

func splitOrganizePath(value string) (string, string) {
	dir, name := path.Split(value)
	return strings.TrimSuffix(dir, "/"), name
}

func openLibraryDirectory(root *os.Root, relative string) (*os.Root, error) {
	prefix := "."
	if relative != "" {
		for component := range strings.SplitSeq(relative, "/") {
			prefix = path.Join(prefix, component)
			directory, err := root.Lstat(prefix)
			if err != nil {
				return nil, err
			}
			if !directory.IsDir() {
				return nil, fs.ErrInvalid
			}
		}
	}
	return root.OpenRoot(prefix)
}

func checkOrganizeConflict(dir *os.Root, name, omit string) error {
	folder, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer folder.Close()
	for {
		names, err := folder.Readdirnames(64)
		for _, existing := range names {
			if existing != omit && strings.EqualFold(existing, name) {
				return fs.ErrExist
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func organizeSuffix(candidate, base string) (string, bool) {
	// Compare one whole component at a time to handle Windows casing and
	// preserve the displayed suffix. Different casing can have different UTF-8 lengths.
	original := candidate
	for part := range strings.SplitSeq(base, "/") {
		first, tail, _ := strings.Cut(candidate, "/")
		if !strings.EqualFold(first, part) {
			return "", false
		}
		candidate = tail
	}
	if candidate == "" {
		return "", true
	}
	return original[len(original)-len(candidate)-1:], true
}

func entrySuccess(ref manager.EntryRef) manager.Result[manager.EntryRef] {
	return manager.Result[manager.EntryRef]{Value: &ref}
}

func entryFailure(code manager.ErrorCode, message string) manager.Result[manager.EntryRef] {
	return manager.Result[manager.EntryRef]{Error: &manager.Failure{Code: code, Message: message}}
}

func organizeFailure(err error, action, conflict string) manager.Result[manager.EntryRef] {
	switch {
	case errors.Is(err, fs.ErrExist):
		return entryFailure(manager.ErrorAlreadyExists, conflict)
	case errors.Is(err, fs.ErrNotExist):
		return entryFailure(manager.ErrorNotFound, action+"失败，文件或文件夹已不存在。")
	case errors.Is(err, fs.ErrInvalid):
		return entryFailure(manager.ErrorInvalidPath, action+"失败，请选择提示词库内的普通文件或文件夹。")
	case errors.Is(err, fs.ErrPermission):
		return entryFailure(manager.ErrorPermissionDenied, action+"失败，请检查文件是否被占用或缺少权限。")
	default:
		return entryFailure(manager.ErrorIO, action+"失败，请检查文件是否被占用后重试。")
	}
}
