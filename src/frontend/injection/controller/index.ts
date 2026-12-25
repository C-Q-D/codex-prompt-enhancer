import { createID } from "../bridge";
import type { Bridge, HostMessage, PageMessage, ProgressSnapshot } from "../bridge";
import { findDictationButton, mountPromptButton } from "../button/index";
import type { PromptButton } from "../button/index";
import { getEditorView, readDraft, watchDraft } from "../draft/index";
import type { DraftEditorNode, DraftEditorView, DraftSnapshot } from "../draft/index";
import { observeSession } from "../session/index";
import type { SessionBinding, SessionState } from "../session/index";
import { applyDraft, matchesDraft, restoreDraft } from "../write/index";
import type { DraftGuard, DraftWriteResult } from "../write/index";
import { createProgressDisplay } from "./progress";
import type { TimedProgress } from "./progress";

type AppliedAck = Extract<PageMessage, { type: "draft.writeAck" }> & { status: "applied" };

type RequestState = {
  id: string;
  phase: "running" | "restorable";
};

type DraftError = { message: string };

type SessionDraft = {
  version: number;
  guard: DraftGuard | null;
  request: RequestState | null;
  retired: string | null;
  error: DraftError | null;
  pendingAck: AppliedAck | null;
  progress?: TimedProgress;
};

type WriteMessage = Extract<HostMessage, { type: "draft.apply" | "draft.restore" }>;

function key(session: SessionBinding["session"]): string {
  return `${session.kind}:${session.id}`;
}

function guard(draft: DraftSnapshot): DraftGuard {
  return { doc: draft.snapshot, attachmentStamp: draft.attachmentStamp };
}

function elapsedUs(start: number): number {
  return Math.round((performance.now() - start) * 1000);
}

function track(record: SessionDraft, requestId: string, snapshot: ProgressSnapshot, message?: string): void {
  const previous = record.progress;
  if (previous?.requestId === requestId && previous.snapshot.sequence >= snapshot.sequence) return;
  record.progress = { requestId, snapshot, receivedAt: performance.now(), message };
}

export function installController(bridge: Bridge): { dispose(): void; announceSession(): void } {
  const drafts = new Map<string, SessionDraft>();
  const inactiveAttachmentWatches = new Map<SessionDraft, { editor: HTMLElement; stop(): void }>();
  let revision = 0;
  let started = false;
  let disposed = false;
  let active: SessionBinding | null = null;
  let composer: HTMLElement | null = null;
  let draft: DraftSnapshot | null = null;
  let nativeDraft: { view: DraftEditorView; doc: DraftEditorNode } | null = null;
  let stopDraft: (() => void) | null = null;
  let button: PromptButton | null = null;
  let dictation: HTMLButtonElement | null = null;
  let shownError: DraftError | null = null;
  let announced: SessionBinding | null | undefined;
  let writing = false;
  const progress = createProgressDisplay();

  function send(message: PageMessage): boolean {
    if (!started || disposed) return false;
    try {
      bridge.send(message);
      return true;
    } catch {
      return false;
    }
  }

  function currentRecord(): SessionDraft | undefined {
    return active ? drafts.get(key(active.session)) : undefined;
  }

  function syncProgress(): void {
    const record = draft ? currentRecord() : undefined;
    const details = record?.progress;
    const restoringFailed = record?.error && details?.snapshot.phase === "completed";
    const completing = record?.pendingAck?.operation === "apply" ? record.pendingAck.requestId : undefined;
    progress.sync(composer, button, active?.session.kind, restoringFailed ? undefined : details, completing);
  }

  function render(): void {
    syncProgress();
    if (!button) return;
    const record = currentRecord();
    const phase = draft ? record?.request?.phase : undefined;
    button.setState(
      phase === "running" ? "cancel" :
      phase === "restorable" ? "restore" :
      draft?.hasText ? "optimize" : "disabled",
    );
    const error = draft ? record?.error ?? null : null;
    if (error !== shownError) {
      shownError = error;
      if (error) button.showError(error.message);
      else button.clearError();
    }
  }

  function refreshButton(): void {
    const anchor = composer ? findDictationButton(composer) : null;
    if (anchor === dictation && button?.element.isConnected && button.element.nextElementSibling === anchor) return;
    button?.destroy();
    dictation = anchor;
    shownError = null;
    button = anchor ? mountPromptButton(anchor, {
      onAction: requested => action(requested, anchor),
      onManage: () => {
        if (!send({ type: "management.open" })) throw new Error("Management request could not be sent");
      },
    }) : null;
    render();
  }

  const buttonObserver = new MutationObserver(refreshButton);

  function publishSession(force = false): void {
    if (!started || disposed) return;
    const binding = draft && active && session.owns(active) ? active : null;
    if (!force && binding === announced) return;
    announced = binding;
    const record = binding ? drafts.get(key(binding.session)) : undefined;
    const sent = binding && record
      ? send({ type: "session.changed", session: binding.session, draftVersion: record.version })
      : send({ type: "session.changed" });
    if (!sent) announced = undefined;
  }

  function stopInactiveWatch(record: SessionDraft): void {
    inactiveAttachmentWatches.get(record)?.stop();
    inactiveAttachmentWatches.delete(record);
  }

  function retire(record: SessionDraft): void {
    stopInactiveWatch(record);
    if (record.request) record.retired = record.request.id;
    record.request = null;
    record.progress = undefined;
  }

  function invalidate(binding: SessionBinding, record: SessionDraft): void {
    retire(record);
    record.error = null;
    record.pendingAck = null;
    record.version = ++revision;
    send({ type: "draft.changed", session: binding.session, draftVersion: record.version });
  }

  function refreshDraft(binding: SessionBinding, next: DraftSnapshot | null): void {
    if (writing || binding !== active || !session.owns(binding)) return;
    const record = currentRecord();
    if (!record) return;
    const beforeGap = draft === null ? nativeDraft : null;
    const view = getEditorView(binding.composer.editor);
    draft = view ? next : null;
    if (view && next) {
      const previous = record.guard;
      // During a view gap the transaction observer may be unplugged. Matching
      // JSON alone would accept an edit and undo that happened in that window.
      const changedDuringGap = beforeGap && (beforeGap.view !== view || beforeGap.doc !== view.state.doc);
      nativeDraft = { view, doc: view.state.doc };
      record.guard = guard(next);
      if (previous && (changedDuringGap || !matchesDraft(next, previous))) invalidate(binding, record);
    } else if (view) {
      nativeDraft = null;
      if (record.guard) {
        // A live view with an unreadable document can be an unsupported edit.
        record.guard = null;
        invalidate(binding, record);
      }
    }
    render();
    publishSession();
  }

  function onCompositionEnd(event: Event): void {
    if (active?.composer.editor.contains(event.target as Node)) {
      queueMicrotask(() => {
        if (!disposed && active && session.owns(active)) {
          refreshDraft(active, readDraft(active.composer.editor));
          publishSession(true);
        }
      });
    }
  }

  function refreshSession(state: SessionState): void {
    if (disposed) return;
    const root = state.composer?.root ?? null;
    if (composer !== root) {
      buttonObserver.disconnect();
      composer = root;
      if (composer) buttonObserver.observe(composer, { childList: true, subtree: true });
      refreshButton();
    }
    if (state.binding === active) {
      render();
      return;
    }

    const previous = active;
    const previousRecord = currentRecord();
    // Continue tracking attachment previews on a retained editor. Its inactive
    // binding cannot authorize a write or classify an edit as coming from the user.
    if (stopDraft && previous?.composer.editor.isConnected &&
        previousRecord?.request && previousRecord.guard?.attachmentStamp) {
      inactiveAttachmentWatches.set(previousRecord, { editor: previous.composer.editor, stop: stopDraft });
    } else {
      stopDraft?.();
    }
    stopDraft = null;
    for (const [record, watcher] of inactiveAttachmentWatches) {
      if (!watcher.editor.isConnected) stopInactiveWatch(record);
    }
    active = state.binding;
    draft = null;
    nativeDraft = null;
    if (previous && (!active || key(previous.session) !== key(active.session))) {
      const previousDraft = drafts.get(key(previous.session));
      if (previousDraft?.progress?.snapshot.phase === "completed") previousDraft.progress.replayOnly = true;
      if (!previousDraft?.request && !previousDraft?.error && !previousDraft?.pendingAck) drafts.delete(key(previous.session));
    }
    if (active) {
      const binding = active;
      const sessionKey = key(binding.session);
      if (!drafts.has(sessionKey)) {
        drafts.set(sessionKey, { version: ++revision, guard: null, request: null, retired: null, error: null, pendingAck: null });
      }
      stopDraft = watchDraft(binding.composer.editor, next => refreshDraft(binding, next));
      const record = drafts.get(sessionKey);
      if (record) stopInactiveWatch(record);
    }
    render();
    publishSession();
  }

  const session = observeSession({
    page: bridge.identity,
    document,
    onChange: refreshSession,
  });

  function recheckDraft(): SessionDraft | undefined {
    refreshSession(session.current());
    if (!active || !session.owns(active)) return undefined;
    refreshDraft(active, readDraft(active.composer.editor));
    return draft ? currentRecord() : undefined;
  }

  function action(requested: "optimize" | "cancel" | "restore", anchor: HTMLButtonElement): void {
    const readStart = performance.now();
    const record = recheckDraft();
    if (!record || !active || !draft || anchor !== dictation) return;
    const target = { session: active.session, draftVersion: record.version };
    if (requested === "cancel" && record.request?.phase === "running") {
      const requestId = record.request.id;
      const lastProgress = record.progress;
      retire(record);
      // Keep only the final local visual state. The request is already retired.
      if (lastProgress) record.progress = { ...lastProgress, cancelledAt: performance.now() };
      // Invalidate an in-flight delivery even if the cancellation cannot cross CDP.
      record.version = ++revision;
      render();
      send({ type: "optimization.cancel", ...target, requestId });
      return;
    }
    if (requested === "restore" && record.request?.phase === "restorable") {
      const sent = send({ type: "restore.request", ...target, requestId: record.request.id });
      if (!sent) {
        record.error = { message: "无法请求还原，请重新连接增强工具后重试。" };
        render();
      }
      return;
    }
    if (requested !== "optimize" || record.request || !draft.hasText) return;
    const readUs = elapsedUs(readStart);
    const requestId = createID();
    record.request = { id: requestId, phase: "running" };
    record.error = null;
    track(record, requestId, { sequence: 0, phase: "running", durationsUs: [readUs, 0] });
    render();
    const sent = send({
      type: "optimization.start",
      ...target,
      requestId,
      readUs,
      body: draft.body,
      snapshot: guard(draft),
      references: draft.references.map(({ marker, kind, path }) => ({ marker, kind, path })),
      codeBlocks: draft.codeBlocks.map(({ markdown }) => markdown),
    });
    if (!sent) {
      retire(record);
      record.error = { message: "无法发起优化，请缩短草稿或重新连接增强工具后重试。" };
      render();
    }
  }

  function receiveProgress(message: Extract<HostMessage, { type: "optimization.progress" }>): void {
    const record = drafts.get(key(message.session));
    if (!record || record.version !== message.draftVersion || record.request?.id !== message.requestId ||
        record.request.phase !== "running") return;
    track(record, message.requestId, message.progress);
    if (currentRecord() === record) syncProgress();
  }

  function receiveState(message: Extract<HostMessage, { type: "optimization.state" }>): void {
    const record = drafts.get(key(message.session));
    if (!record || record.version !== message.draftVersion) return;
    const confirmingWrite = record.pendingAck?.requestId === message.requestId;
    if (confirmingWrite && message.status !== "running") {
      record.pendingAck = null;
    }
    if (record.retired === message.requestId) {
      // A local write failure retires the request before the host confirms it.
      // Accept only timing details for that error; never resurrect the request.
      if (!record.request && record.error && message.status === "failed" && message.progress) {
        track(record, message.requestId, message.progress, record.error.message);
        if (currentRecord() === record) syncProgress();
      }
      return;
    }
    if (record.request && record.request.id !== message.requestId) return;
    if (message.status === "failed" || message.status === "idle") {
      if (record.request?.id !== message.requestId) return;
      retire(record);
      record.error = message.status === "failed" ? { message: message.message } : null;
      if (message.progress && record.error) track(record, message.requestId, message.progress, record.error.message);
      render();
      return;
    }

    if (message.status === "restorable" && "message" in message && typeof message.message === "string") {
      if (record.request?.phase !== "restorable") return;
      record.error = { message: message.message };
      render();
      return;
    }

    if (record.request?.phase === "restorable" && message.status === "running") return;
    if (!active || key(active.session) !== key(message.session) || !session.owns(active) || !draft) return;
    const expected = message.status === "running" ? message.snapshot : message.expectedSnapshot;
    if (expected && !matchesDraft(draft, expected)) {
      invalidate(active, record);
      render();
      return;
    }
    if (!expected && !record.request) return;
    if (record.request?.phase !== message.status) record.error = null;
    record.request = { id: message.requestId, phase: message.status };
    if (message.progress) track(record, message.requestId, message.progress);
    else if (message.status === "restorable") record.progress = undefined;
    // Restoring a session must not announce old results as fresh completions.
    if (!confirmingWrite && message.status === "restorable" && record.progress) record.progress.replayOnly = true;
    render();
  }

  function write(message: WriteMessage): void {
    const operation = message.type === "draft.apply" ? "apply" : "restore";
    const scope = { session: message.session, draftVersion: message.draftVersion, requestId: message.requestId };
    const acknowledge = (status: "deferred" | "stale" | "failed") =>
      send({ type: "draft.writeAck", ...scope, operation, status });

    const record = drafts.get(key(message.session));
    if (record && (
      record.version !== message.draftVersion || record.retired === message.requestId ||
      (record.request && record.request.id !== message.requestId)
    )) {
      acknowledge("stale");
      return;
    }

    const binding = active;
    if (!binding || key(binding.session) !== key(message.session) || !session.owns(binding)) {
      acknowledge("deferred");
      return;
    }
    const editor = binding.composer.editor;
    if (!draft && nativeDraft && record?.request?.id === message.requestId) {
      refreshDraft(binding, readDraft(editor));
      if (record.version !== message.draftVersion) {
        acknowledge("stale");
        return;
      }
    }
    if (!draft) {
      acknowledge("deferred");
      return;
    }
    const phase = operation === "apply" ? "running" : "restorable";
    if (!record || record.request?.id !== message.requestId || record.request.phase !== phase) {
      acknowledge("stale");
      return;
    }

    let result: DraftWriteResult;
    const writeStart = performance.now();
    writing = true;
    try {
      result = message.type === "draft.apply"
        ? applyDraft(editor, message.snapshot, message.body)
        : restoreDraft(editor, message.expectedSnapshot, message.snapshot);
    } catch {
      result = { status: "failed", message: "无法更新当前草稿。" };
    } finally {
      writing = false;
    }
    if (result.status === "deferred") {
      const view = getEditorView(editor);
      if (!view || (nativeDraft && (nativeDraft.view !== view || nativeDraft.doc !== view.state.doc))) {
        // Write can discover a gap before the draft observer sees one.
        draft = null;
      }
      acknowledge("deferred");
      render();
      publishSession();
      return;
    }
    if (result.status !== "applied") {
      if (result.status === "stale" || (operation === "apply" && result.status === "failed")) retire(record);
      if (result.status === "failed") record.error = { message: result.message };
      if (operation === "apply" && result.status === "failed") {
        send({ type: "draft.writeAck", ...scope, operation, status: "failed", writeUs: elapsedUs(writeStart) });
      } else acknowledge(result.status);
      render();
      return;
    }

    record.error = null;
    record.guard = result.snapshot;
    record.version = ++revision;
    if (operation === "restore") retire(record);
    else {
      record.request = { id: message.requestId, phase: "restorable" };
      record.progress = undefined;
    }
    draft = readDraft(editor);
    const view = getEditorView(editor);
    nativeDraft = view ? { view, doc: view.state.doc } : null;
    const ack = {
      type: "draft.writeAck", ...scope, status: "applied", writtenVersion: record.version,
    } as const;
    record.pendingAck = operation === "apply"
      ? { ...ack, operation, snapshot: result.snapshot, writeUs: elapsedUs(writeStart) }
      : { ...ack, operation };
    send(record.pendingAck);
    render();
  }

  const unsubscribe = bridge.subscribe(message => {
    if (!started || disposed) return;
    if (message.type === "optimization.state") receiveState(message);
    else if (message.type === "optimization.progress") receiveProgress(message);
    else write(message);
  });
  document.addEventListener("compositionend", onCompositionEnd, true);

  return {
    announceSession() {
      if (disposed) return;
      const previous = announced;
      for (const record of drafts.values()) {
        if (record.pendingAck) send(record.pendingAck);
      }
      refreshSession(session.current());
      started = true;
      if (announced === previous) publishSession(true);
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      unsubscribe();
      session.dispose();
      stopDraft?.();
      for (const record of inactiveAttachmentWatches.keys()) stopInactiveWatch(record);
      buttonObserver.disconnect();
      document.removeEventListener("compositionend", onCompositionEnd, true);
      progress.dispose();
      button?.destroy();
      drafts.clear();
    },
  };
}
