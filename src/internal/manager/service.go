package manager

// Backend is the shared boundary for the manager. The Wails service promotes
// these methods, so backend implementations and generated bindings share it.
type Backend interface {
	LibraryStatus() Result[LibraryState]
	ChooseLibrary(request LibraryChangeRequest) Result[LibraryChange]
	ScanLibrary(libraryID LibraryID) Result[LibrarySnapshot]
	ReadPrompt(file EntryRef) Result[PromptDocument]
	ReadActivePrompt() Result[PromptDocument]
	CreatePrompt(request CreatePromptRequest) Result[PromptDocument]
	SavePrompt(request SavePromptRequest) Result[PromptDocument]
	SetActivePrompt(file EntryRef) Result[LibraryState]
	CreateDirectory(directory EntryRef, name string) Result[EntryRef]
	MoveEntry(request MoveEntryRequest) Result[EntryRef]
	RecycleEntry(entry EntryRef) Result[EntryRef]
}

type Service struct {
	Backend
}

func success[T any](value T) Result[T] {
	return Result[T]{Value: &value}
}

func failure[T any](code ErrorCode, message string) Result[T] {
	return Result[T]{Error: &Failure{Code: code, Message: message}}
}
