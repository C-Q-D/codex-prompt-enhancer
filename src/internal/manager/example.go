package manager

import "strings"

const (
	exampleLibrary  = "example"
	examplePrompt   = "示例/写作检查.md"
	exampleMarkdown = "# 写作检查\n\n保留原文要点，并列出需要核实的事实。\n"
)

// ExampleBackend supplies in-memory data for the foundation sample window.
type ExampleBackend struct{}

var _ Backend = ExampleBackend{}

func (ExampleBackend) LibraryStatus() Result[LibraryState] {
	return success(LibraryState{
		LibraryID: exampleLibrary,
		Root:      "C:/ExamplePromptLibrary",
		Active:    ActiveSelection{Status: ActiveReady, Path: examplePrompt},
	})
}

func (example ExampleBackend) ScanLibrary(libraryID LibraryID) Result[LibrarySnapshot] {
	if libraryID != exampleLibrary {
		return failure[LibrarySnapshot](ErrorStaleLibrary, "提示词库已切换，请刷新后重试。")
	}
	return success(LibrarySnapshot{
		Library:     *example.LibraryStatus().Value,
		Directories: []Directory{{Path: "示例", Name: "示例"}},
		Prompts:     []PromptCard{{Path: examplePrompt, Name: "写作检查", Preview: strings.TrimSpace(exampleMarkdown)}},
	})
}

func (ExampleBackend) ReadPrompt(file EntryRef) Result[PromptDocument] {
	if file.LibraryID != exampleLibrary {
		return failure[PromptDocument](ErrorStaleLibrary, "提示词库已切换，请刷新后重试。")
	}
	if file.Path != examplePrompt {
		return failure[PromptDocument](ErrorNotFound, "找不到该示例文件。")
	}
	return success(PromptDocument{File: file, Markdown: exampleMarkdown, Version: "example-1"})
}

func (example ExampleBackend) ReadActivePrompt() Result[PromptDocument] {
	return example.ReadPrompt(EntryRef{LibraryID: exampleLibrary, Path: examplePrompt})
}

const readOnlyExample = "工程示例只提供读取。"

func (ExampleBackend) ChooseLibrary(LibraryChangeRequest) Result[LibraryChange] {
	return failure[LibraryChange](ErrorUnavailable, readOnlyExample)
}

func (ExampleBackend) CreatePrompt(CreatePromptRequest) Result[PromptDocument] {
	return failure[PromptDocument](ErrorUnavailable, readOnlyExample)
}

func (ExampleBackend) SavePrompt(SavePromptRequest) Result[PromptDocument] {
	return failure[PromptDocument](ErrorUnavailable, readOnlyExample)
}

func (ExampleBackend) SetActivePrompt(EntryRef) Result[LibraryState] {
	return failure[LibraryState](ErrorUnavailable, readOnlyExample)
}

func (ExampleBackend) CreateDirectory(EntryRef, string) Result[EntryRef] {
	return failure[EntryRef](ErrorUnavailable, readOnlyExample)
}

func (ExampleBackend) MoveEntry(MoveEntryRequest) Result[EntryRef] {
	return failure[EntryRef](ErrorUnavailable, readOnlyExample)
}

func (ExampleBackend) RecycleEntry(EntryRef) Result[EntryRef] {
	return failure[EntryRef](ErrorUnavailable, readOnlyExample)
}
