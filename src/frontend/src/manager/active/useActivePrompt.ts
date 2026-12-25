import { ref } from "vue";
import type {
  EntryRef, LibraryState, Result,
} from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager";
import type { LibraryBrowser } from "../browser/useLibraryBrowser";

interface ActivePromptOptions {
  browser: LibraryBrowser;
  setActivePrompt: (entry: EntryRef) => Promise<Result<LibraryState>>;
  onChanged?: (state: LibraryState) => void;
  notify: (message: string, error?: boolean) => void;
}

type OpenForLocation = (entry: EntryRef, intent: "locate-active") => Promise<boolean>;

const enableError = "无法设为当前元提示词，请重试。";
const missingMessage = "当前元提示词已失效，请右键文件重新选择。";

export function useActivePrompt({ browser, setActivePrompt, onChanged, notify }: ActivePromptOptions) {
  const pending = ref<EntryRef>();

  function isActive(entry: EntryRef): boolean {
    const active = browser.activeCard.value;
    return entry.libraryId === browser.libraryId.value && !!active &&
      browser.findPrompt(entry.path)?.path === active.path;
  }

  async function activate(entry: EntryRef): Promise<boolean> {
    if (entry.libraryId !== browser.libraryId.value || pending.value?.libraryId === entry.libraryId || isActive(entry)) {
      return false;
    }
    pending.value = entry;
    try {
      const result = await setActivePrompt(entry);
      if (entry.libraryId !== browser.libraryId.value) return false;
      if (result.error || !result.value || result.value.libraryId !== entry.libraryId) {
        notify(result.error?.message ?? enableError, true);
        return false;
      }

      browser.applyActiveState(result.value);
      onChanged?.(result.value);
      const name = browser.activeCard.value?.name ?? entry.path.split("/").at(-1)?.replace(/\.md$/i, "");
      notify(`已启用「${name}」`);
      return true;
    } catch {
      if (entry.libraryId === browser.libraryId.value) notify(enableError, true);
      return false;
    } finally {
      if (pending.value?.libraryId === entry.libraryId) pending.value = undefined;
    }
  }

  function menuItem(entry: EntryRef) {
    const inUse = isActive(entry);
    return {
      label: inUse ? "使用中" : "设为当前",
      inUse,
      icon: "activate" as const,
      disabled: inUse || pending.value?.libraryId === entry.libraryId,
      action: () => { void activate(entry); },
    };
  }

  function showMissing() {
    notify(missingMessage, true);
  }

  async function locate(entry: EntryRef, open: OpenForLocation): Promise<boolean> {
    if (entry.libraryId !== browser.libraryId.value) return false;
    if (!isActive(entry)) {
      showMissing();
      return false;
    }
    // Opening runs the editor's leave check before any sidebar change.
    if (!await open(entry, "locate-active") || entry.libraryId !== browser.libraryId.value) return false;
    return browser.locate(entry.path);
  }

  return { activate, isActive, locate, menuItem, showMissing };
}
