import type { DraftEditorView } from "./types";

interface ReactFiber {
  memoizedProps?: unknown;
  memoizedState?: unknown;
  return?: ReactFiber | null;
}

function object(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === "object" ? value as Record<string, unknown> : undefined;
}

function matchingView(candidate: unknown, editor: HTMLElement): DraftEditorView | undefined {
  const view = object(candidate);
  const state = object(view?.state);
  const doc = object(state?.doc);
  const schema = object(state?.schema);
  if (view?.dom !== editor || view.isDestroyed === true || typeof doc?.toJSON !== "function"
      || typeof doc.eq !== "function" || typeof doc.check !== "function" || typeof schema?.nodeFromJSON !== "function"
      || typeof view.dispatch !== "function"
      || typeof view.updateState !== "function") {
    return undefined;
  }
  return candidate as DraftEditorView;
}

// React owns the controller. Look only at current props and hook values associated
// with the composer, and verify the native view has this exact editor DOM node.
export function getEditorView(editor: HTMLElement): DraftEditorView | null {
  if (!editor.isConnected) return null;
  const root = editor.closest("[data-codex-composer-root]");
  if (!root) return null;
  const views = new Set<DraftEditorView>();
  const visitedValues = new Set<object>();

  function inspect(value: unknown, depth: number): void {
    const record = object(value);
    if (!record || visitedValues.has(record)) return;
    const match = matchingView(record, editor);
    if (match) {
      views.add(match);
      return;
    }
    if (depth === 0) return;
    visitedValues.add(record);
    for (const key of ["composerController", "controller", "view", "editorView", "current", "value", "editor", "0"]) {
      inspect(record[key], depth - 1);
    }
  }

  const visitedFibers = new Set<ReactFiber>();
  for (let element: Element | null = editor; element; element = element.parentElement) {
    const propsKey = Object.getOwnPropertyNames(element).find(key => key.startsWith("__reactProps$"));
    if (propsKey) inspect((element as unknown as Record<string, unknown>)[propsKey], 4);
    const fiberKey = Object.getOwnPropertyNames(element).find(key => key.startsWith("__reactFiber$"));
    let fiber: ReactFiber | null | undefined = fiberKey ? (element as unknown as Record<string, ReactFiber>)[fiberKey] : null;
    for (let level = 0; fiber && level < 32 && !visitedFibers.has(fiber); level += 1) {
      visitedFibers.add(fiber);
      inspect(fiber.memoizedProps, 4);
      let hook = object(fiber.memoizedState);
      for (let slot = 0; hook && slot < 80; slot += 1) {
        inspect(hook.memoizedState, 4);
        hook = object(hook.next);
      }
      fiber = fiber.return;
    }
    if (element === root) break;
  }
  return views.size === 1 ? views.values().next().value ?? null : null;
}
