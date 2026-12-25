import { attachmentAttributes, attachmentStamp } from "./attachments";
import { getEditorView } from "./editor";
import { serializeDraft } from "./serialize";
import type { DraftEditorNode, DraftEditorView, DraftSnapshot } from "./types";

export { getEditorView } from "./editor";
export type {
  DraftCodeBlock,
  DraftEditorNode,
  DraftEditorState,
  DraftEditorTransaction,
  DraftEditorView,
  DraftNodeJSON,
  DraftReference,
  DraftSnapshot,
} from "./types";

type DraftListener = (draft: DraftSnapshot | null) => void;

interface DraftWatcher {
  read(): DraftSnapshot | null;
  subscribe(listener: DraftListener): () => void;
}

const watchers = new WeakMap<HTMLElement, DraftWatcher>();

function snapshot(view: DraftEditorView | null, stamp: string): DraftSnapshot | null {
  if (!view) return null;
  try {
    // Native toJSON can share attribute objects with the live document.
    return serializeDraft(structuredClone(view.state.doc.toJSON()), stamp);
  } catch {
    return null;
  }
}

export function readDraft(editor: HTMLElement): DraftSnapshot | null {
  const watcher = watchers.get(editor);
  if (watcher) return watcher.read();
  const root = editor.closest("[data-codex-composer-root]");
  return root ? snapshot(getEditorView(editor), attachmentStamp(root, editor, [])) : null;
}

function observeView(view: DraftEditorView, onChange: () => void): () => void {
  const restorers: (() => void)[] = [];

  function wrap<T extends "dispatch" | "updateState">(name: T): void {
    const original = view[name];
    const descriptor = Object.getOwnPropertyDescriptor(view, name);
    const wrapper = function(this: DraftEditorView, value: Parameters<DraftEditorView[T]>[0]) {
      // Each wrapper delegates its own unmodified argument to the method it wraps.
      Reflect.apply(original, this, [value]);
      onChange();
    } as DraftEditorView[T];
    try {
      view[name] = wrapper;
    } catch {
      // The MutationObserver and input events cover read-only native methods.
      return;
    }
    restorers.push(() => {
      if (view[name] !== wrapper) return;
      if (descriptor) Object.defineProperty(view, name, descriptor);
      else delete (view as Partial<DraftEditorView>)[name];
    });
  }

  wrap("updateState");
  wrap("dispatch");
  return () => restorers.forEach(restore => restore());
}

function createWatcher(editor: HTMLElement, root: Element): DraftWatcher {
  const listeners = new Set<DraftListener>();
  let view: DraftEditorView | null = null;
  let stopView: (() => void) | undefined;
  let lastDoc: DraftEditorNode | null = null;
  let lastStamp: string | undefined;
  let current: DraftSnapshot | null = null;

  function publish(mutations: MutationRecord[] = [], refreshView = false): DraftSnapshot | null {
    if (refreshView || view?.isDestroyed || !editor.isConnected) {
      const nextView = editor.closest("[data-codex-composer-root]") === root ? getEditorView(editor) : null;
      if (nextView !== view) {
        stopView?.();
        view = nextView;
        stopView = view ? observeView(view, () => publish(observer.takeRecords())) : undefined;
      }
    }
    const stamp = attachmentStamp(root, editor, mutations);
    const doc = view?.state.doc ?? null;
    if (stamp !== lastStamp || !(doc === lastDoc || (doc && lastDoc && doc.eq(lastDoc)))) {
      lastDoc = doc;
      lastStamp = stamp;
      current = snapshot(view, stamp);
      for (const listener of [...listeners]) listener(current);
    }
    return current;
  }

  const observer = new MutationObserver(mutations => publish(mutations, true));
  observer.observe(root, {
    subtree: true,
    childList: true,
    characterData: true,
    attributes: true,
    attributeFilter: attachmentAttributes,
  });

  const onInput = () => queueMicrotask(() => {
    if (listeners.size) publish(observer.takeRecords(), true);
  });
  editor.addEventListener("input", onInput);
  editor.addEventListener("compositionend", onInput);
  publish([], true);

  return {
    read: () => {
      const nativeView = editor.closest("[data-codex-composer-root]") === root ? getEditorView(editor) : null;
      const stamp = attachmentStamp(root, editor, observer.takeRecords());
      // Keep listener delivery separate from this synchronous guard read.
      if (stamp !== lastStamp) queueMicrotask(() => {
        if (listeners.size) publish(observer.takeRecords(), true);
      });
      return snapshot(nativeView, stamp);
    },
    subscribe(listener) {
      listeners.add(listener);
      listener(current);
      return () => {
        listeners.delete(listener);
        if (listeners.size) return;
        observer.disconnect();
        stopView?.();
        editor.removeEventListener("input", onInput);
        editor.removeEventListener("compositionend", onInput);
        if (watchers.get(editor) === this) watchers.delete(editor);
      };
    },
  };
}

export function watchDraft(editor: HTMLElement, onChange: DraftListener): () => void {
  let watcher = watchers.get(editor);
  if (!watcher) {
    const root = editor.closest("[data-codex-composer-root]");
    if (!root) {
      onChange(null);
      return () => {};
    }
    watcher = createWatcher(editor, root);
    watchers.set(editor, watcher);
  }
  return watcher.subscribe(onChange);
}
