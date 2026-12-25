package manager

import "testing"

func TestExampleReadFlow(t *testing.T) {
	service := Service{Backend: ExampleBackend{}}

	status := service.LibraryStatus()
	if status.Error != nil || status.Value == nil {
		t.Fatalf("library status failed: %+v", status)
	}
	if status.Value.Active.Status != ActiveReady {
		t.Fatalf("active status = %q, want %q", status.Value.Active.Status, ActiveReady)
	}

	snapshot := service.ScanLibrary(status.Value.LibraryID)
	if snapshot.Error != nil || snapshot.Value == nil {
		t.Fatalf("scan failed: %+v", snapshot)
	}
	if snapshot.Value.Library != *status.Value || len(snapshot.Value.Prompts) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snapshot.Value)
	}

	file := EntryRef{LibraryID: status.Value.LibraryID, Path: status.Value.Active.Path}
	read := service.ReadPrompt(file)
	if read.Error != nil || read.Value == nil {
		t.Fatalf("read failed: %+v", read)
	}
	if read.Value.File != file || read.Value.Markdown != exampleMarkdown || read.Value.Version == "" {
		t.Fatalf("unexpected document: %+v", read.Value)
	}

	save := service.SavePrompt(SavePromptRequest{
		File: file, Markdown: "changed", ExpectedVersion: read.Value.Version,
	})
	if save.Value != nil || save.Error == nil || save.Error.Code != ErrorUnavailable {
		t.Fatalf("example accepted a write: %+v", save)
	}
	again := service.ReadPrompt(file)
	if again.Value == nil || *again.Value != *read.Value {
		t.Fatalf("read after rejected save changed: %+v", again)
	}
}

func TestExampleRejectsStaleLibraryAndUnknownFile(t *testing.T) {
	service := Service{Backend: ExampleBackend{}}

	scan := service.ScanLibrary("old-library")
	if scan.Value != nil || scan.Error == nil || scan.Error.Code != ErrorStaleLibrary {
		t.Fatalf("scan with old library: %+v", scan)
	}

	staleRead := service.ReadPrompt(EntryRef{LibraryID: "old-library", Path: examplePrompt})
	if staleRead.Value != nil || staleRead.Error == nil || staleRead.Error.Code != ErrorStaleLibrary {
		t.Fatalf("read with old library: %+v", staleRead)
	}

	missingRead := service.ReadPrompt(EntryRef{LibraryID: exampleLibrary, Path: "missing.md"})
	if missingRead.Value != nil || missingRead.Error == nil || missingRead.Error.Code != ErrorNotFound {
		t.Fatalf("read missing file: %+v", missingRead)
	}
}
