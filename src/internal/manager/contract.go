package manager

// LibraryID identifies one activation of a library. It changes after each
// successful switch, including switching away and back to the same folder.
type LibraryID = string

// RelativePath uses slash-delimited names. The empty path denotes the root
// directory. Every path must be validated against the current root in Go.
type RelativePath = string

type EntryRef struct {
	LibraryID LibraryID    `json:"libraryId"`
	Path      RelativePath `json:"path"`
}

type LibraryState struct {
	LibraryID LibraryID       `json:"libraryId"`
	Root      string          `json:"root"`
	Active    ActiveSelection `json:"active"`
}

type ActiveStatus string

const (
	ActiveNone    ActiveStatus = "none"
	ActiveReady   ActiveStatus = "ready"
	ActiveMissing ActiveStatus = "missing"
)

type ActiveSelection struct {
	Status ActiveStatus `json:"status"`
	Path   RelativePath `json:"path"`
}

type Directory struct {
	Path RelativePath `json:"path"`
	Name string       `json:"name"`
}

type PromptCard struct {
	Path    RelativePath `json:"path"`
	Name    string       `json:"name"`
	Preview string       `json:"preview"`
}

type LibrarySnapshot struct {
	Library     LibraryState `json:"library"`
	Directories []Directory  `json:"directories"`
	Prompts     []PromptCard `json:"prompts"`
}

// PromptDocument is a saved revision. Version is an opaque, nonempty revision
// token. The backend compares it with the latest on-disk revision before saving.
type PromptDocument struct {
	File     EntryRef `json:"file"`
	Markdown string   `json:"markdown"`
	Version  string   `json:"version"`
}

type CreatePromptRequest struct {
	Directory EntryRef `json:"directory"`
	Name      string   `json:"name"`
	Markdown  string   `json:"markdown"`
}

type SavePromptRequest struct {
	File            EntryRef `json:"file"`
	Markdown        string   `json:"markdown"`
	ExpectedVersion string   `json:"expectedVersion"`
}

type MoveEntryRequest struct {
	Entry   EntryRef     `json:"entry"`
	NewPath RelativePath `json:"newPath"`
}

type LibraryChangeMode string

const (
	LibraryInitialize LibraryChangeMode = "initialize"
	LibraryNew        LibraryChangeMode = "new"
	LibraryMigrate    LibraryChangeMode = "migrate"
)

type LibraryChangeRequest struct {
	LibraryID LibraryID         `json:"libraryId"`
	Mode      LibraryChangeMode `json:"mode"`
}

// LibraryChange reports the native picker outcome. State is present after a
// successful change. Cancelled means the configured library was untouched.
type LibraryChange struct {
	Cancelled bool          `json:"cancelled"`
	State     *LibraryState `json:"state"`
}

type ErrorCode string

const (
	ErrorNoLibrary        ErrorCode = "no_library"
	ErrorStaleLibrary     ErrorCode = "stale_library"
	ErrorInvalidPath      ErrorCode = "invalid_path"
	ErrorInvalidName      ErrorCode = "invalid_name"
	ErrorNotFound         ErrorCode = "not_found"
	ErrorAlreadyExists    ErrorCode = "already_exists"
	ErrorPermissionDenied ErrorCode = "permission_denied"
	ErrorConfigWrite      ErrorCode = "config_write_failed"
	ErrorConflict         ErrorCode = "revision_conflict"
	ErrorProtected        ErrorCode = "protected_entry"
	ErrorRecycle          ErrorCode = "recycle_failed"
	ErrorTargetNotEmpty   ErrorCode = "target_not_empty"
	ErrorIO               ErrorCode = "io_failed"
	ErrorUnavailable      ErrorCode = "unavailable"
)

type Failure struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

// Result carries a domain failure or a successful value. A successful status
// may have a null value before the first library is picked.
type Result[T any] struct {
	Value *T       `json:"value"`
	Error *Failure `json:"error"`
}

type RefreshReason string

const (
	RefreshOnOpen        RefreshReason = "window_open"
	RefreshOnFocus       RefreshReason = "window_focus"
	RefreshMutation      RefreshReason = "mutation"
	RefreshLibraryChange RefreshReason = "library_change"
)

const RefreshEvent = "manager:refresh"

type RefreshNotice struct {
	LibraryID LibraryID     `json:"libraryId"`
	Reason    RefreshReason `json:"reason"`
}
