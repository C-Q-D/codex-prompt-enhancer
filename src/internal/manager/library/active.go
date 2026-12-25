package library

import "github.com/C-Q-D/codex-prompt-enhancer/internal/manager"

func (m *Manager) SetActivePrompt(file manager.EntryRef) manager.Result[manager.LibraryState] {
	return m.CommitActivePrompt(file)
}

// ReadActivePrompt resolves the committed selection once and passes it to the
// same disk reader used to open a saved document. The editor's draft is local
// to the window and does not participate in this operation.
func (m *Manager) ReadActivePrompt(readPrompt func(manager.EntryRef) manager.Result[manager.PromptDocument]) manager.Result[manager.PromptDocument] {
	m.mu.Lock()
	status := m.libraryStatusLocked()
	saved := m.selection
	m.mu.Unlock()
	if status.Error != nil {
		return manager.Result[manager.PromptDocument]{Error: status.Error}
	}
	if status.Value == nil {
		return activeReadFailure(manager.ErrorNoLibrary, "请先选择提示词库。")
	}
	selection := status.Value.Active
	switch selection.Status {
	case manager.ActiveNone:
		return activeReadFailure(manager.ErrorNoLibrary, "尚未启用元提示词，请右键文件设为当前。")
	case manager.ActiveMissing:
		return missingActivePrompt()
	}

	result := readPrompt(manager.EntryRef{LibraryID: status.Value.LibraryID, Path: selection.Path})
	m.mu.Lock()
	defer m.mu.Unlock()
	// The reader may have refreshed state while resolving the library, or
	// another caller may have observed the same selection disappear.
	if m.selection != nil && m.id == status.Value.LibraryID && m.selection.ActivePrompt == selection.Path &&
		(m.selection.ActivePromptMissing || m.activeLossPending) {
		return missingActivePrompt()
	}
	if result.Error != nil {
		switch result.Error.Code {
		case manager.ErrorNotFound, manager.ErrorInvalidPath:
			// Do not invalidate a selection explicitly committed after this
			// read started, even if the user picked the same pathname again.
			if m.selection == saved {
				if err := m.rememberActiveLoss(); err != nil {
					return manager.Result[manager.PromptDocument]{Error: activeFileFailure(err).Error}
				}
			}
			return missingActivePrompt()
		case manager.ErrorConflict:
			return activeReadFailure(manager.ErrorConflict, "读取时当前元提示词发生变化，请重试。")
		}
	}
	return result
}

func missingActivePrompt() manager.Result[manager.PromptDocument] {
	return activeReadFailure(manager.ErrorNotFound, "当前元提示词已失效，请右键文件重新选择。")
}

func activeReadFailure(code manager.ErrorCode, message string) manager.Result[manager.PromptDocument] {
	return manager.Result[manager.PromptDocument]{Error: &manager.Failure{Code: code, Message: message}}
}
