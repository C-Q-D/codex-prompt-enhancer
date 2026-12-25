package browser

import (
	"errors"
	"fmt"

	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

type LibrarySource interface {
	LibraryStatus() manager.Result[manager.LibraryState]
}

type Scanner struct {
	source LibrarySource
}

func NewScanner(source LibrarySource) *Scanner {
	return &Scanner{source: source}
}

func (s *Scanner) ScanLibrary(libraryID manager.LibraryID) manager.Result[manager.LibrarySnapshot] {
	state, failure := s.currentLibrary(libraryID)
	if failure != nil {
		return manager.Result[manager.LibrarySnapshot]{Error: failure}
	}

	result := scan(state.Root)

	// A switch invalidates the whole scan. Reuse the current selection so a
	// concurrent activation on this library cannot publish its old selection.
	state, failure = s.currentLibrary(libraryID)
	if failure != nil {
		return manager.Result[manager.LibrarySnapshot]{Error: failure}
	}
	if result.Value != nil {
		result.Value.Library = *state
	}
	return result
}

func (s *Scanner) currentLibrary(libraryID manager.LibraryID) (*manager.LibraryState, *manager.Failure) {
	status := s.source.LibraryStatus()
	switch {
	case status.Error != nil:
		return nil, status.Error
	case status.Value == nil:
		return nil, &manager.Failure{Code: manager.ErrorNoLibrary, Message: "请先选择提示词库。"}
	case status.Value.LibraryID != libraryID:
		return nil, &manager.Failure{Code: manager.ErrorStaleLibrary, Message: "提示词库已切换，请刷新后重试。"}
	default:
		return status.Value, nil
	}
}

func scan(rootPath string) manager.Result[manager.LibrarySnapshot] {
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return readFailure(".", err)
	}
	defer root.Close()

	snapshot := manager.LibrarySnapshot{
		Directories: []manager.Directory{},
		Prompts:     []manager.PromptCard{},
	}
	files := root.FS()
	var failedPath string
	err = fs.WalkDir(files, ".", func(rel string, entry fs.DirEntry, walkErr error) error {
		failedPath = rel
		if walkErr != nil {
			return walkErr
		}
		if rel == "." {
			return nil
		}

		// On Windows some reparse tags are reported as irregular directories.
		// Skip them before WalkDir traverses the entry.
		if entry.IsDir() && entry.Type()&fs.ModeIrregular != 0 {
			return fs.SkipDir
		}
		if entry.IsDir() {
			snapshot.Directories = append(snapshot.Directories, manager.Directory{Path: rel, Name: entry.Name()})
			return nil
		}

		ext := path.Ext(entry.Name())
		if !entry.Type().IsRegular() || !strings.EqualFold(ext, ".md") {
			return nil
		}

		name := strings.TrimSuffix(entry.Name(), ext)
		snapshot.Prompts = append(snapshot.Prompts, manager.PromptCard{
			Path: rel, Name: name,
		})
		return nil
	})
	if err != nil {
		return readFailure(failedPath, err)
	}
	sort.Slice(snapshot.Directories, func(i, j int) bool {
		left, right := snapshot.Directories[i], snapshot.Directories[j]
		return lessByName(left.Name, left.Path, right.Name, right.Path)
	})
	sort.Slice(snapshot.Prompts, func(i, j int) bool {
		left, right := snapshot.Prompts[i], snapshot.Prompts[j]
		return lessByName(left.Name, left.Path, right.Name, right.Path)
	})
	return manager.Result[manager.LibrarySnapshot]{Value: &snapshot}
}

func lessByName(leftName, leftPath, rightName, rightPath string) bool {
	left, right := strings.ToLower(leftName), strings.ToLower(rightName)
	if left == right {
		return leftPath < rightPath
	}
	return left < right
}

func readFailure(rel string, err error) manager.Result[manager.LibrarySnapshot] {
	item := fmt.Sprintf("「%s」", filepath.ToSlash(rel))
	if rel == "." {
		item = "提示词库根目录"
	}

	failure := manager.Failure{Code: manager.ErrorIO, Message: "无法读取" + item + "，请检查文件夹和文件是否可访问。"}
	switch {
	case errors.Is(err, fs.ErrPermission):
		failure.Code = manager.ErrorPermissionDenied
		failure.Message = "没有权限读取" + item + "，请检查访问权限后重试。"
	case errors.Is(err, fs.ErrNotExist):
		failure.Code = manager.ErrorNotFound
		failure.Message = item + "不存在或已移除，请刷新后重试。"
	}
	return manager.Result[manager.LibrarySnapshot]{Error: &failure}
}
