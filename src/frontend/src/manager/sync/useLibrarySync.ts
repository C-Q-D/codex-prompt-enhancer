import type { LibraryID } from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";

interface LibrarySyncOptions {
  browser: {
    libraryId: { readonly value: LibraryID };
    refresh: (libraryId: LibraryID) => Promise<boolean>;
  };
  editor: {
    refreshCleanDocument: (libraryId: LibraryID, stillCurrent: () => boolean) => Promise<void>;
  };
}

export function useLibrarySync({ browser, editor }: LibrarySyncOptions) {
  let refreshSequence = 0;
  let pendingDocumentLibrary: LibraryID | undefined;

  // The workspace resets the browser separately when a library switch commits.
  function invalidate() {
    refreshSequence++;
    pendingDocumentLibrary = undefined;
  }

  async function refresh(libraryId: LibraryID, { refreshDocument = true } = {}): Promise<boolean> {
    if (!libraryId) return false;
    if (refreshDocument) pendingDocumentLibrary = libraryId;

    const sequence = ++refreshSequence;
    const stillCurrent = () => sequence === refreshSequence && browser.libraryId.value === libraryId;

    if (!(await browser.refresh(libraryId)) || !stillCurrent()) return false;
    // A mutation can replace the scan or the document read started on focus.
    // Keep the document refresh pending until the latest batch finishes it.
    if (pendingDocumentLibrary === libraryId) {
      await editor.refreshCleanDocument(libraryId, stillCurrent);
      if (stillCurrent()) pendingDocumentLibrary = undefined;
    }
    return stillCurrent();
  }

  return { refresh, invalidate };
}
