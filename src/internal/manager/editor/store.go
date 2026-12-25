package editor

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/manager"
)

var (
	errInvalidPath = errors.New("invalid library path")
	errConflict    = errors.New("prompt revision changed")
	errEncoding    = errors.New("invalid UTF-8")
	errNonRegular  = errors.New("not a regular file")
)

// Store reads and writes prompts in the active library. The caller serializes
// its mutations with other manager mutations, including changing libraries.
type Store struct {
	status  func() manager.Result[manager.LibraryState]
	replace func(root *os.Root, from, to string) error
	mu      sync.Mutex
}

func New(status func() manager.Result[manager.LibraryState]) *Store {
	return &Store{status: status, replace: (*os.Root).Rename}
}

func (s *Store) ReadPrompt(ref manager.EntryRef) manager.Result[manager.PromptDocument] {
	dir, name, err := splitPromptPath(ref.Path)
	if err != nil {
		return failed(manager.ErrorInvalidPath, "元提示词路径无效")
	}
	root, failure := s.openDirectory(ref.LibraryID, dir)
	if failure != nil {
		return manager.Result[manager.PromptDocument]{Error: failure}
	}
	defer root.Close()
	document, _, err := readDocument(root, name, ref)
	if err != nil {
		return fileFailure(err, "读取")
	}
	return manager.Result[manager.PromptDocument]{Value: &document}
}

func (s *Store) CreatePrompt(request manager.CreatePromptRequest) manager.Result[manager.PromptDocument] {
	s.mu.Lock()
	defer s.mu.Unlock()

	name, valid := PromptFileName(request.Name)
	if !valid {
		return failed(manager.ErrorInvalidName, "请输入有效的元提示词名称")
	}
	root, failure := s.openDirectory(request.Directory.LibraryID, request.Directory.Path)
	if failure != nil {
		return manager.Result[manager.PromptDocument]{Error: failure}
	}
	defer root.Close()

	// Windows directories can opt into case-sensitive names. Keep the
	// manager's case-insensitive duplicate rule even in those directories.
	folder, err := root.Open(".")
	if err != nil {
		return fileFailure(err, "新建")
	}
	names, err := folder.Readdirnames(-1)
	folder.Close()
	if err != nil {
		return fileFailure(err, "新建")
	}
	for _, existing := range names {
		if strings.EqualFold(existing, name) {
			return fileFailure(fs.ErrExist, "新建")
		}
	}

	ref := manager.EntryRef{LibraryID: request.Directory.LibraryID, Path: path.Join(request.Directory.Path, name)}
	version, err := writeNew(root, name, request.Markdown, 0666)
	if err != nil {
		return fileFailure(err, "新建")
	}
	return manager.Result[manager.PromptDocument]{Value: &manager.PromptDocument{
		File: ref, Markdown: request.Markdown, Version: version,
	}}
}

func (s *Store) SavePrompt(request manager.SavePromptRequest) manager.Result[manager.PromptDocument] {
	s.mu.Lock()
	defer s.mu.Unlock()

	dir, name, err := splitPromptPath(request.File.Path)
	if err != nil {
		return failed(manager.ErrorInvalidPath, "元提示词路径无效")
	}
	root, failure := s.openDirectory(request.File.LibraryID, dir)
	if failure != nil {
		if failure.Code == manager.ErrorNotFound {
			return fileFailure(errConflict, "保存")
		}
		return manager.Result[manager.PromptDocument]{Error: failure}
	}
	defer root.Close()

	original, info, err := readForSave(root, name, request)
	if err != nil {
		return fileFailure(err, "保存")
	}
	if original.Markdown == request.Markdown {
		return manager.Result[manager.PromptDocument]{Value: &original}
	}
	if info.Mode().Perm()&0222 == 0 {
		return fileFailure(fs.ErrPermission, "保存")
	}

	temporaryName := ".prompt-" + rand.Text() + ".tmp"
	version, err := writeNew(root, temporaryName, request.Markdown, info.Mode().Perm())
	if err != nil {
		return fileFailure(err, "保存")
	}
	defer root.Remove(temporaryName)

	latest, latestInfo, unlock, err := readLockedRevision(root, name, request.File)
	if err != nil {
		return fileFailure(saveReadError(err), "保存")
	}
	defer unlock()
	if latest.Version != request.ExpectedVersion || !os.SameFile(info, latestInfo) {
		return fileFailure(errConflict, "保存")
	}

	// Windows requires delete sharing to replace the destination and its
	// atomic rename cannot compare a target identity. Recheck the name as
	// close as possible to commit to catch external path replacements.
	named, err := root.Lstat(name)
	if err != nil {
		return fileFailure(saveReadError(err), "保存")
	}
	if !os.SameFile(latestInfo, named) {
		return fileFailure(errConflict, "保存")
	}
	if err := s.replace(root, temporaryName, name); err != nil {
		return fileFailure(err, "保存")
	}
	return manager.Result[manager.PromptDocument]{Value: &manager.PromptDocument{
		File: request.File, Markdown: request.Markdown, Version: version,
	}}
}

func readForSave(root *os.Root, name string, request manager.SavePromptRequest) (manager.PromptDocument, fs.FileInfo, error) {
	latest, info, err := readDocument(root, name, request.File)
	if err == nil && latest.Version != request.ExpectedVersion {
		err = errConflict
	}
	return latest, info, saveReadError(err)
}

func saveReadError(err error) error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNonRegular) || errors.Is(err, errEncoding) {
		return errConflict
	}
	return err
}

func readDocument(root *os.Root, name string, ref manager.EntryRef) (manager.PromptDocument, fs.FileInfo, error) {
	file, before, err := openDocument(root, name)
	if err != nil {
		return manager.PromptDocument{}, nil, err
	}
	defer file.Close()
	return readOpenedDocument(file, before, ref)
}

func openDocument(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, errNonRegular
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	return file, before, nil
}

func readLockedRevision(root *os.Root, name string, ref manager.EntryRef) (manager.PromptDocument, fs.FileInfo, func(), error) {
	file, before, err := openDocument(root, name)
	if err != nil {
		return manager.PromptDocument{}, nil, nil, err
	}
	defer file.Close()

	// Hold the lock on volumes that can replace an open destination. The
	// temporary read handle always closes before the caller replaces it.
	unlock, err := lockPromptWrites(file)
	if err != nil {
		return manager.PromptDocument{}, nil, nil, err
	}
	latest, latestInfo, err := readOpenedDocument(file, before, ref)
	if err != nil {
		unlock()
	}
	return latest, latestInfo, unlock, err
}

func readOpenedDocument(file *os.File, before fs.FileInfo, ref manager.EntryRef) (manager.PromptDocument, fs.FileInfo, error) {
	var document manager.PromptDocument
	info, err := file.Stat()
	if err != nil {
		return document, nil, err
	}
	if !os.SameFile(before, info) || !info.Mode().IsRegular() {
		return document, nil, errConflict
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return document, nil, err
	}
	after, err := file.Stat()
	if err != nil {
		return document, nil, err
	}
	if !info.ModTime().Equal(after.ModTime()) || int64(len(content)) != after.Size() {
		return document, nil, errConflict
	}
	if !utf8.Valid(content) {
		return document, nil, errEncoding
	}
	document = manager.PromptDocument{File: ref, Markdown: string(content), Version: revision(content, after)}
	return document, after, nil
}

func writeNew(root *os.Root, name, markdown string, mode fs.FileMode) (string, error) {
	if !utf8.ValidString(markdown) {
		return "", errEncoding
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return "", err
	}
	if _, err = io.WriteString(file, markdown); err == nil {
		err = file.Sync()
	}
	// Windows records the final last-write time when the write handle closes.
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = root.Remove(name)
		return "", err
	}
	info, err := root.Lstat(name)
	if err != nil {
		_ = root.Remove(name)
		return "", err
	}
	return revision([]byte(markdown), info), nil
}

func revision(content []byte, info fs.FileInfo) string {
	return fmt.Sprintf("%x-%d", sha256.Sum256(content), info.ModTime().UnixNano())
}

func (s *Store) openDirectory(id, relative string) (*os.Root, *manager.Failure) {
	state := s.status()
	if state.Error != nil {
		return nil, state.Error
	}
	if state.Value == nil {
		return nil, failed(manager.ErrorNoLibrary, "请先选择提示词库").Error
	}
	if id == "" || id != state.Value.LibraryID {
		return nil, failed(manager.ErrorStaleLibrary, "提示词库已切换，请在当前库中重试").Error
	}
	if relative != "" && !validPath(relative) {
		return nil, failed(manager.ErrorInvalidPath, "提示词库内的目录路径无效").Error
	}
	root, err := os.OpenRoot(state.Value.Root)
	if err != nil {
		return nil, fileFailure(err, "打开目录").Error
	}
	if relative == "" {
		return root, nil
	}
	defer root.Close()

	// Skip redirected directories just as the browser does. Each lookup
	// remains relative to the open library boundary.
	prefix := ""
	for part := range strings.SplitSeq(relative, "/") {
		prefix = path.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if err != nil {
			return nil, fileFailure(err, "打开目录").Error
		}
		if !info.IsDir() {
			return nil, failed(manager.ErrorInvalidPath, "目标不是提示词库内的普通目录").Error
		}
	}
	subdir, err := root.OpenRoot(relative)
	if err != nil {
		return nil, fileFailure(err, "打开目录").Error
	}
	return subdir, nil
}

func splitPromptPath(relative string) (string, string, error) {
	if !validPath(relative) || !strings.EqualFold(path.Ext(relative), ".md") || strings.EqualFold(path.Base(relative), ".md") {
		return "", "", errInvalidPath
	}
	dir, name := path.Split(relative)
	return strings.TrimSuffix(dir, "/"), name, nil
}

// PromptFileName validates and normalizes a name submitted for creation.
func PromptFileName(raw string) (string, bool) {
	base := strings.TrimSpace(raw)
	if strings.EqualFold(path.Ext(base), ".md") {
		base = strings.TrimSpace(base[:len(base)-3])
	}
	name := base + ".md"
	return name, base != "" && !strings.HasSuffix(base, ".") &&
		len(utf16.Encode([]rune(base))) <= 80 && validComponent(name)
}

func validPath(relative string) bool {
	for part := range strings.SplitSeq(relative, "/") {
		if !validComponent(part) {
			return false
		}
	}
	return relative != ""
}

func validComponent(name string) bool {
	if name == "" || !utf8.ValidString(name) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	for _, character := range name {
		if character < 32 || strings.ContainsRune("\\/:*?\"<>|", character) {
			return false
		}
	}
	device, _, _ := strings.Cut(name, ".")
	switch strings.ToUpper(strings.TrimRight(device, " ")) {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "COM¹", "COM²", "COM³",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9", "LPT¹", "LPT²", "LPT³":
		return false
	}
	return true
}

func failed(code manager.ErrorCode, message string) manager.Result[manager.PromptDocument] {
	return manager.Result[manager.PromptDocument]{Error: &manager.Failure{Code: code, Message: message}}
}

func fileFailure(err error, action string) manager.Result[manager.PromptDocument] {
	switch {
	case errors.Is(err, errConflict):
		return failed(manager.ErrorConflict, "文件已被其他程序修改或移除，草稿仍保留在编辑器中")
	case errors.Is(err, fs.ErrExist):
		return failed(manager.ErrorAlreadyExists, "已有同名文件，请更换名称")
	case errors.Is(err, fs.ErrNotExist):
		return failed(manager.ErrorNotFound, action+"失败，文件或目录已不存在")
	case errors.Is(err, fs.ErrPermission):
		return failed(manager.ErrorPermissionDenied, action+"失败，请检查文件是否只读、被占用或缺少权限")
	case errors.Is(err, errNonRegular):
		return failed(manager.ErrorInvalidPath, "目标不是提示词库内的普通 Markdown 文件")
	case errors.Is(err, errEncoding):
		return failed(manager.ErrorIO, action+"失败，元提示词须使用 UTF-8 编码")
	default:
		return failed(manager.ErrorIO, action+"失败，请检查文件是否被占用或磁盘空间是否充足")
	}
}
