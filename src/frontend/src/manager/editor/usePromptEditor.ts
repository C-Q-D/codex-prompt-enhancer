import { computed, onScopeDispose, ref, shallowRef } from "vue";
import {
  CreatePrompt,
  ReadPrompt,
  SavePrompt,
} from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/service";
import { ErrorCode } from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";
import type {
  EntryRef,
  LibraryID,
  PromptDocument,
} from "../../../bindings/github.com/C-Q-D/codex-prompt-enhancer/internal/manager/models";
import type { CheckCanLeave } from "../leave";

interface EditorView {
  getMarkdown: () => string;
  isComposing: () => boolean;
  setReadonly: (value: boolean) => void;
}

interface EditorSession {
  id: number;
  markdown: string;
  resetScroll: boolean;
}

type LeaveChoice = "cancel" | "discard" | "save";
type OpenIntent = "navigate" | "locate-active";

interface PromptEditorOptions {
  notify: (message: string, error?: boolean) => void;
  onCreated?: (file: EntryRef) => void;
}

export function usePromptEditor({ notify, onCreated }: PromptEditorOptions) {
  const document = shallowRef<PromptDocument | null>(null);
  const session = shallowRef<EditorSession | null>(null);
  const draft = ref("");
  const ready = ref(false);
  const saving = ref(false);
  const opening = ref(false);
  const createDialog = shallowRef<{ directory: EntryRef; label: string } | null>(null);
  const createName = ref("");
  const creating = ref(false);
  const leaveDialog = ref(false);

  let view: EditorView | null = null;
  let pendingLeave: ((allow: boolean) => void) | undefined;
  let deciding = false;
  let disposed = false;
  let sessionId = 0;
  let refreshId = 0;

  const dirty = computed(() => document.value !== null && document.value.markdown !== draft.value);
  const title = computed(() => document.value ? displayName(document.value.file.path) : "");
  const busy = computed(() => opening.value || saving.value || creating.value);

  function show(value: PromptDocument) {
    const previous = document.value?.file;
    view = null;
    ready.value = false;
    draft.value = value.markdown;
    session.value = {
      id: ++sessionId,
      markdown: value.markdown,
      resetScroll: previous?.libraryId !== value.file.libraryId || previous?.path !== value.file.path,
    };
    document.value = value;
  }

  function attachView(owner: EditorSession, editorView: EditorView) {
    if (session.value !== owner) return;
    view = editorView;
    if (opening.value) editorView.setReadonly(true);
    ready.value = true;
  }

  function updateDraft(owner: EditorSession, markdown: string) {
    if (session.value === owner) draft.value = markdown;
  }

  function dismiss() {
    view = null;
    ready.value = false;
    document.value = null;
    session.value = null;
    draft.value = "";
    closeCreate();
  }

  function relocateEntry(before: EntryRef, after: EntryRef) {
    const current = document.value;
    if (!current || current.file.libraryId !== before.libraryId ||
      before.libraryId !== after.libraryId || !before.path || !after.path ||
      before.path === after.path) return false;
    if (current.file.path !== before.path && !current.file.path.startsWith(before.path + "/")) return false;

    document.value = {
      ...current,
      file: { ...after, path: after.path + current.file.path.slice(before.path.length) },
    };
    return true;
  }

  async function open(file: EntryRef, intent: OpenIntent = "navigate") {
    if (busy.value || createDialog.value || leaveDialog.value || disposed) return false;
    const current = document.value?.file;
    if (current?.path === file.path && current.libraryId === file.libraryId) return true;
    if (!(await checkCanLeave(intent)) || busy.value || createDialog.value || disposed) return false;

    opening.value = true;
    try {
      view?.setReadonly(true);
      const result = await ReadPrompt(file);
      if (disposed) return false;
      if (result.error || !result.value) {
        notify(result.error?.message ?? "无法打开元提示词", true);
        return false;
      }
      show(result.value);
      return true;
    } catch {
      if (!disposed) notify("无法连接到元提示词管理服务，请重试", true);
      return false;
    } finally {
      opening.value = false;
      if (!disposed) view?.setReadonly(false);
    }
  }

  async function beginCreate(directory: EntryRef, label: string) {
    if (busy.value || createDialog.value || leaveDialog.value || disposed) return false;
    if (!(await checkCanLeave("navigate")) || busy.value || createDialog.value || disposed) return false;
    createName.value = "";
    createDialog.value = { directory, label };
    return true;
  }

  function closeCreate() {
    if (creating.value) return;
    createDialog.value = null;
    createName.value = "";
  }

  async function create() {
    const target = createDialog.value;
    if (!target || busy.value || disposed) return false;
    creating.value = true;
    let created: PromptDocument;
    try {
      const name = displayName(createName.value.trim()).trim();
      // The prototype opens a new document with its name as the first heading.
      // Escape Markdown punctuation so the heading shows the literal filename.
      const heading = name.replace(/[\\!#$%&'()+,;=@\[\]^`{}_~.\-]/g, "\\$&");
      const result = await CreatePrompt({
        directory: target.directory,
        name: createName.value,
        markdown: "# " + heading + "\n",
      });
      if (disposed) return false;
      if (result.error || !result.value) {
        notify(result.error?.message ?? "无法新建元提示词", true);
        return false;
      }
      createDialog.value = null;
      createName.value = "";
      created = result.value;
      show(created);
    } catch {
      if (!disposed) notify("无法连接到元提示词管理服务，请重试", true);
      return false;
    } finally {
      creating.value = false;
    }
    onCreated?.(created.file);
    return true;
  }

  function captureDraft() {
    if (view?.isComposing()) {
      notify("请先完成当前输入，再继续操作", true);
      return false;
    }
    try {
      if (view) draft.value = view.getMarkdown();
      return true;
    } catch {
      notify("无法导出 Markdown，编辑内容仍保留在当前页面", true);
      return false;
    }
  }

  async function save() {
    const current = document.value;
    const owner = session.value;
    const editorView = view;
    if (!current || !editorView || busy.value || !captureDraft()) return false;

    const markdown = draft.value;
    saving.value = true;
    try {
      editorView.setReadonly(true);
      const result = await SavePrompt({
        file: current.file,
        expectedVersion: current.version,
        markdown,
      });
      if (disposed) return false;
      if (result.error || !result.value) {
        notify(result.error?.message ?? "无法保存元提示词", true);
        return false;
      }
      if (session.value !== owner || !document.value) return false;
      document.value = { ...result.value, file: document.value.file };
      return true;
    } catch {
      if (!disposed) notify("保存失败，编辑内容仍保留在当前页面", true);
      return false;
    } finally {
      if (!disposed && view === editorView) editorView.setReadonly(false);
      saving.value = false;
    }
  }

  const checkCanLeave: CheckCanLeave = async (reason) => {
    if (disposed || busy.value || leaveDialog.value) return false;
    if (createDialog.value) {
      if (reason !== "close-window") return false;
      closeCreate();
    }
    if (!captureDraft()) return false;
    if (!dirty.value) return true;

    leaveDialog.value = true;
    return new Promise<boolean>((resolve) => {
      pendingLeave = resolve;
    });
  };

  async function chooseLeave(choice: LeaveChoice) {
    const request = pendingLeave;
    if (deciding || !request) return;
    deciding = true;
    // Only the successful navigation or mutation replaces the document.
    let allow = choice === "discard";
    try {
      if (choice === "save") allow = (await save()) && !dirty.value;
    } finally {
      deciding = false;
      leaveDialog.value = false;
      pendingLeave = undefined;
      request(allow);
    }
  }

  async function refreshCleanDocument(expectedLibraryId?: LibraryID, stillCurrent = () => true) {
    const initial = document.value;
    const editorView = view;
    if (!initial || !editorView || (expectedLibraryId !== undefined && initial.file.libraryId !== expectedLibraryId)) return;

    const canRefresh = () => !disposed && !busy.value && !leaveDialog.value && !createDialog.value &&
      document.value === initial && view === editorView && !dirty.value && !editorView.isComposing() && stillCurrent();

    if (!canRefresh()) return;
    const id = ++refreshId;

    try {
      const result = await ReadPrompt(initial.file);
      if (id !== refreshId || !canRefresh() || editorView.getMarkdown() !== initial.markdown) return;

      if (result.error?.code === ErrorCode.ErrorNotFound) {
        dismiss();
        notify("正在编辑的元提示词已不存在，请从文件树重新选择", true);
        return;
      }
      if (result.error || !result.value) {
        notify(result.error?.message ?? "无法刷新正在编辑的元提示词", true);
        return;
      }
      if (result.value.version === initial.version) return;
      if (result.value.markdown === initial.markdown) {
        document.value = result.value;
      } else {
        show(result.value);
      }
    } catch {
      if (id === refreshId && canRefresh()) notify("无法刷新正在编辑的元提示词，请重试", true);
    }
  }

  onScopeDispose(() => {
    disposed = true;
    pendingLeave?.(false);
  });

  return {
    document, session, ready, dirty, busy, saving, title, createDialog, createName, creating, leaveDialog,
    attachView, updateDraft, open, beginCreate, closeCreate, create, dismiss, relocateEntry, save, checkCanLeave,
    chooseLeave, refreshCleanDocument,
  };
}

function displayName(path: string) {
  return (path.split("/").at(-1) ?? "").replace(/\.md$/i, "");
}

export type PromptEditor = ReturnType<typeof usePromptEditor>;
