package library

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/config"
	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

var errMigrationMismatch = errors.New("migration contents changed")

// migrate runs under m.mu, after the picker returns and the request's
// library ID has been checked. Only a verified copy can publish a new root.
func (m *Manager) migrate(picked string) manager.Result[manager.LibraryChange] {
	if !filepath.IsAbs(picked) {
		return changeFailure(manager.ErrorInvalidPath, "请选择一个有效的空文件夹。")
	}
	targetPath, err := filepath.EvalSymlinks(picked)
	if err != nil {
		return migrationFailure("无法访问所选文件夹。", err, false)
	}
	source, err := os.OpenRoot(m.selection.LibraryRoot)
	if err != nil {
		return migrationFailure("无法访问原提示词库。", err, false)
	}
	defer source.Close()
	target, err := os.OpenRoot(targetPath)
	if err != nil {
		return migrationFailure("无法打开所选文件夹。", err, false)
	}
	defer target.Close()

	inside, err := targetInsideSource(source, targetPath)
	if err != nil {
		return migrationFailure("无法核对目标文件夹位置。", err, false)
	}
	if inside {
		return changeFailure(manager.ErrorInvalidPath, "不能选用原提示词库或其中的文件夹。请改选或新建一个空文件夹。")
	}
	if err := checkEmptyTarget(target); errors.Is(err, fs.ErrExist) {
		return changeFailure(manager.ErrorTargetNotEmpty, "此文件夹不为空，请重新选择或新建一个空文件夹。")
	} else if err != nil {
		return migrationFailure("无法检查所选文件夹是否为空。", err, false)
	}

	sourceState, err := m.state()
	if err != nil {
		if errors.Is(err, errRecordActiveLoss) {
			return manager.Result[manager.LibraryChange]{Error: activeFileFailure(err).Error}
		}
		return migrationFailure("无法核对当前使用的元提示词。", err, false)
	}

	entries, err := migrationEntries(source, false)
	if err != nil {
		return migrationFailure("无法读取原提示词库。", err, false)
	}
	wrote, err := copyMigrationEntries(source, target, entries)
	if err != nil {
		return migrationFailure("复制失败。", err, wrote)
	}
	if err := verifyMigration(source, target, entries); err != nil {
		return migrationFailure("未能核对完整副本。", err, wrote)
	}

	active := sourceState.Active
	if active.Status == manager.ActiveReady {
		activePath, _ := filepath.Localize(active.Path)
		err := readablePrompt(target, activePath)
		switch {
		case err == nil:
			active.Status = manager.ActiveReady
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrInvalid):
			active.Status = manager.ActiveMissing
		default:
			return migrationFailure("无法核对当前使用的元提示词。", err, wrote)
		}
	}
	next := config.Selection{
		LibraryRoot: targetPath, ActivePrompt: active.Path,
		ActivePromptMissing: active.Status == manager.ActiveMissing,
	}
	staged, err := m.store.Stage(next)
	if err != nil {
		return migrationConfigFailure(configWriteMessage, wrote)
	}
	defer staged.Discard()
	if err := staged.Commit(m.selection); errors.Is(err, config.ErrChanged) {
		return migrationConfigFailure(configChangedMessage, wrote)
	} else if err != nil {
		return migrationConfigFailure(configWriteMessage, wrote)
	}
	m.selection = &next
	m.activeLossPending = false
	m.id = rand.Text()
	state := manager.LibraryState{LibraryID: m.id, Root: next.LibraryRoot, Active: active}
	return manager.Result[manager.LibraryChange]{Value: &manager.LibraryChange{State: &state}}
}

func targetInsideSource(source *os.Root, targetPath string) (bool, error) {
	sourceInfo, err := source.Stat(".")
	if err != nil {
		return false, err
	}
	// Compare directory identity to account for alternate Windows path
	// spellings and aliases after resolving the selected path's links.
	for dir := targetPath; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			return false, err
		}
		if os.SameFile(sourceInfo, info) {
			return true, nil
		}
		if filepath.Dir(dir) == dir {
			return false, nil
		}
	}
}

func checkEmptyTarget(target *os.Root) error {
	dir, err := target.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(1)
	if len(names) != 0 {
		return fs.ErrExist
	}
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func migrationFailure(message string, err error, wrote bool) manager.Result[manager.LibraryChange] {
	code := manager.ErrorIO
	switch {
	case errors.Is(err, fs.ErrPermission):
		code = manager.ErrorPermissionDenied
		message += "请检查文件夹及文件权限。"
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrInvalid):
		code = manager.ErrorInvalidPath
		message += "请检查目录或文件是否仍可访问。"
	case errors.Is(err, fs.ErrExist), errors.Is(err, errMigrationMismatch):
		message += "复制期间目录或文件发生变化，请改选空文件夹后重试。"
	default:
		message += "请检查文件是否被占用及目标磁盘的可用空间。"
	}
	var pathError *fs.PathError
	if errors.As(err, &pathError) && pathError.Path != "." {
		message += fmt.Sprintf("涉及位置「%s」。", pathError.Path)
	}
	return changeFailure(code, message+migrationRecoveryMessage(wrote))
}

func migrationConfigFailure(message string, wrote bool) manager.Result[manager.LibraryChange] {
	if wrote {
		message += "目标文件夹中保留已核对的副本。"
	}
	return changeFailure(manager.ErrorConfigWrite, message+"仍使用原提示词库。")
}

func migrationRecoveryMessage(wrote bool) string {
	if wrote {
		return "仍使用原提示词库，目标文件夹中保留已写入的副本，可能不完整。"
	}
	return "仍使用原提示词库，未向目标文件夹写入副本。"
}
