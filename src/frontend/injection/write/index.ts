import { getEditorView, readDraft } from "../draft/index";
import type { DraftEditorNode, DraftEditorState, DraftEditorView, DraftNodeJSON, DraftSnapshot } from "../draft/index";
import { InvalidDraftOutput, rebuildDraftDocument } from "./document";

export type DraftGuard = { doc: DraftNodeJSON; attachmentStamp: string };

export type DraftWriteResult =
  | { status: "applied"; snapshot: DraftGuard }
  | { status: "stale" | "deferred" | "failed"; message: string };

const unavailable = { status: "deferred", message: "原输入框尚未就绪。" } as const;
const stale = { status: "stale", message: "草稿或附件已变化。" } as const;
const unconfirmed = { status: "failed", message: "Codex 编辑器未接受写入结果。" } as const;
const rollbackFailed = { status: "failed", message: "无法确认草稿已恢复，请检查当前输入框。" } as const;
const writeMeta = "codex-prompt-enhancer.write";

function jsonKeys(record: Record<string, unknown>): string[] {
  // Native editor attrs can have explicit undefined defaults. The JSON bridge
  // omits those object properties when it sends a snapshot back to the page.
  return Object.keys(record).filter((key) => record[key] !== undefined);
}

function sameJSON(left: unknown, right: unknown): boolean {
  if (left === right) return true;
  if (Array.isArray(left) || Array.isArray(right)) {
    return Array.isArray(left) && Array.isArray(right) && left.length === right.length &&
      left.every((value, index) => sameJSON(value, right[index]));
  }
  if (!left || !right || typeof left !== "object" || typeof right !== "object") return false;

  const leftObject = left as Record<string, unknown>;
  const rightObject = right as Record<string, unknown>;
  const leftKeys = jsonKeys(leftObject);
  return leftKeys.length === jsonKeys(rightObject).length && leftKeys.every((key) =>
    Object.hasOwn(rightObject, key) && sameJSON(leftObject[key], rightObject[key]));
}

export function matchesDraft(current: DraftSnapshot | DraftGuard, expected: DraftGuard): boolean {
  const doc = "doc" in current ? current.doc : current.snapshot;
  return current.attachmentStamp === expected.attachmentStamp && sameJSON(doc, expected.doc);
}

function ownsEditor(editor: HTMLElement, view: DraftEditorView): boolean {
  return editor.isConnected && view.dom === editor && !view.isDestroyed && !view.composing &&
    getEditorView(editor) === view;
}

function rollbackWrite(editor: HTMLElement, view: DraftEditorView, before: DraftEditorNode): boolean {
  try {
    if (!ownsEditor(editor, view)) return false;
    const state = view.state;
    if (state.doc.eq(before)) return true;
    const rollback = state.tr.replaceWith(0, state.doc.content.size, before.content)
      .setMeta(writeMeta, true)
      .setMeta("addToHistory", false);
    if (!rollback.doc.eq(before) && "setDocAttribute" in rollback && typeof rollback.setDocAttribute === "function") {
      const currentAttrs = rollback.doc.toJSON().attrs ?? {};
      for (const [key, value] of Object.entries(before.toJSON().attrs ?? {})) {
        if (!sameJSON(currentAttrs[key], value)) rollback.setDocAttribute(key, value);
      }
    }
    if (!rollback.doc.eq(before)) return false;
    view.dispatch(rollback);
  } catch {
    // A native dispatcher can raise an error after applying the transaction.
  }
  try {
    return ownsEditor(editor, view) && view.state.doc.eq(before);
  } catch {
    return false;
  }
}

function writeDraft(
  editor: HTMLElement,
  expected: DraftGuard,
  build: (current: DraftSnapshot, state: DraftEditorState) => DraftNodeJSON,
): DraftWriteResult {
  const view = getEditorView(editor);
  if (!view || !editor.isConnected || view.dom !== editor || view.isDestroyed || view.composing) {
    return unavailable;
  }

  try {
    const state = view.state;
    const current = readDraft(editor);
    if (!current) return { status: "failed", message: "无法读取当前草稿。" };
    if (!matchesDraft(current, expected)) return stale;

    const target = state.schema.nodeFromJSON(build(current, state));
    target.check();
    if (view.state !== state || !ownsEditor(editor, view)) return unavailable;

    if (state.doc.eq(target)) {
      return {
        status: "applied",
        snapshot: { doc: current.snapshot, attachmentStamp: current.attachmentStamp },
      };
    }

    const transaction = state.tr.replaceWith(0, state.doc.content.size, target.content)
      .setMeta(writeMeta, true);
    if (!transaction.doc.eq(target)) {
      return { status: "failed", message: "Codex 编辑器无法保留结果的文档结构。" };
    }
    let failure: DraftWriteResult = unconfirmed;
    try {
      view.dispatch(transaction);
      const written = ownsEditor(editor, view) ? readDraft(editor) : null;
      if (written && sameJSON(written.snapshot, target.toJSON())) {
        if (written.attachmentStamp === current.attachmentStamp) {
          return {
            status: "applied",
            snapshot: { doc: written.snapshot, attachmentStamp: written.attachmentStamp },
          };
        }
        failure = stale;
      }
    } catch {
      // A failed dispatch or readback may still have changed the native document.
    }
    return rollbackWrite(editor, view, state.doc) ? failure : rollbackFailed;
  } catch (error) {
    return {
      status: "failed",
      message: error instanceof InvalidDraftOutput ? error.message : "Codex 编辑器写入失败。",
    };
  }
}

function hardBreakType(state: DraftEditorState): string {
  try {
    state.schema.nodeFromJSON({ type: "hard_break" });
    return "hard_break";
  } catch {
    return "hardBreak";
  }
}

export function applyDraft(editor: HTMLElement, expected: DraftGuard, body: string): DraftWriteResult {
  return writeDraft(editor, expected, (current, state) => rebuildDraftDocument(current, body, hardBreakType(state)));
}

export function restoreDraft(editor: HTMLElement, expected: DraftGuard, original: DraftGuard): DraftWriteResult {
  if (original.attachmentStamp !== expected.attachmentStamp) return stale;
  return writeDraft(editor, expected, () => original.doc);
}
