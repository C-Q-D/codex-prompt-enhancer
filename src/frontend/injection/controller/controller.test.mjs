import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import test from "node:test";
import ts from "typescript";
function compile(relativePath) {
  return ts.transpileModule(readFileSync(new URL(relativePath, import.meta.url), "utf8"), {
    compilerOptions: { target: ts.ScriptTarget.ES2023, module: ts.ModuleKind.CommonJS },
  }).outputText;
}

const code = compile("./index.ts");
const progressCode = compile("./progress.ts");
const progressModel = {};
runInNewContext(compile("../progress/model.ts"), { exports: progressModel });
const writer = {};
// The real snapshot comparison is pure. Native editor and schema access stay
// with the E04 writer tests.
runInNewContext(compile("../write/index.ts"), { exports: writer, require: () => ({}) });

const snapshot = (body, attachmentStamp = '') => ({
  body, hasText: !!body, snapshot: { type: 'doc', text: body }, attachmentStamp,
  references: [], codeBlocks: [],
});
const guard = draft => ({ doc: draft.snapshot, attachmentStamp: draft.attachmentStamp });

function setup(initialDraft) {
  let id = 0;
  let active;
  let onSession;
  let onHost;
  let blockedType;
  let restoreFailures = 0;
  let now = 0, nextTimer = 0;
  const views = [];
  const timers = new Map(), frames = new Map();
  const document = new EventTarget();
  const env = {
    document, performance: { now: () => now },
    requestAnimationFrame(fn) { frames.set(++nextTimer, fn); return nextTimer; },
    cancelAnimationFrame: id => frames.delete(id),
    window: {
      setTimeout(fn, delay) { timers.set(++nextTimer, { fn, at: now + delay }); return nextTimer; },
      clearTimeout: id => timers.delete(id),
    },
  };
  function tick(ms = 0) {
    now += ms;
    for (const [id, timer] of timers) if (timer.at <= now) {
      timers.delete(id);
      timer.fn();
    }
    for (const [id, fn] of [...frames]) {
      frames.delete(id);
      fn(now);
    }
  }
  const events = [];
  const watches = new Map();
  const notifyDraft = editor => {
    for (const callback of watches.get(editor) ?? []) callback(editor.draft);
  };
  const addSession = (sessionID, editorDraft) => {
    const anchor = {};
    const editor = {
      draft: editorDraft, isConnected: true, nativeReady: true,
      nativeView: { state: { doc: editorDraft.snapshot } },
    };
    const root = { anchor, isConnected: true };
    return { composer: { root, editor }, binding: { session: { kind: 'thread', id: sessionID }, composer: { root, editor } } };
  };
  const a = addSession('a', initialDraft);
  const b = addSession('b', snapshot('second draft'));
  const edit = (session, value) => {
    const { editor } = session.binding.composer;
    editor.draft = value;
    if (editor.nativeReady && value) editor.nativeView.state.doc = value.snapshot;
    notifyDraft(editor);
  };
  const modules = {
    './progress': {},
    '../progress/model': progressModel,
    '../progress/view': {
      createProgressView(composer) {
        const view = {
          composer, element: new EventTarget(), frames: [], closed: false,
          update(frame) { this.frames.push(frame); },
          destroy() { this.closed = true; },
        };
        views.push(view);
        return view;
      },
    },
    '../bridge': { createID: () => 'request-' + (++id) },
    '../button/index': {
      findDictationButton: root => root.anchor,
      mountPromptButton(anchor, actions) {
        anchor.actions = actions;
        return {
          element: anchor.element = Object.assign(new EventTarget(), { isConnected: true, nextElementSibling: anchor }),
          setProgressVisible(visible) { anchor.progressVisible = visible; },
          setState(state) { anchor.state = state; },
          showError(error) {
            anchor.error = error;
            (anchor.errors ??= []).push(error);
          },
          clearError() { anchor.error = null; },
          destroy() {},
        };
      },
    },
    '../session/index': {
      observeSession({ onChange }) {
        onSession = onChange;
        return { current: () => active, owns: binding => active.binding === binding, dispose() {} };
      },
    },
    '../draft/index': {
      watchDraft(editor, callback) {
        const listeners = watches.get(editor) ?? new Set();
        watches.set(editor, listeners);
        listeners.add(callback);
        callback(editor.draft);
        return () => {
          listeners.delete(callback);
          if (!listeners.size) watches.delete(editor);
        };
      },
      readDraft(editor) { now += 2; return editor.draft; },
      getEditorView: editor => editor.nativeReady ? editor.nativeView : null,
    },
    '../write/index': {
      matchesDraft: writer.matchesDraft,
      applyDraft(editor, expected, result) {
        if (!editor.nativeReady) return { status: "deferred", message: "原输入框尚未就绪。" };
        if (!this.matchesDraft(editor.draft, expected)) return { status: 'stale', message: 'changed' };
        editor.draft = snapshot(result, expected.attachmentStamp);
        editor.nativeView.state.doc = editor.draft.snapshot;
        notifyDraft(editor);
        return { status: 'applied', snapshot: guard(editor.draft) };
      },
      restoreDraft(editor, expected, original) {
        if (restoreFailures > 0) {
          restoreFailures--;
          return { status: "failed", message: "无法还原当前草稿。" };
        }
        return this.applyDraft(editor, expected, original.doc.text);
      },
    },
  };
  // TS CommonJS named imports call methods without a receiver.
  for (const name of ['applyDraft', 'restoreDraft']) modules['../write/index'][name] = modules['../write/index'][name].bind(modules['../write/index']);
  const exports = {};
  runInNewContext(progressCode, { ...env, exports: modules['./progress'], require: name => modules[name] });
  runInNewContext(code, {
    ...env,
    exports,
    require(name) { return modules[name]; },
    MutationObserver: class { disconnect() {} observe() {} },
  });
  active = a;
  const controller = exports.installController({
    identity: { windowId: 'window', pageId: 'page' },
    send(event) {
      if (blockedType === event.type) throw Error('disconnected');
      events.push(JSON.parse(JSON.stringify(event)));
    },
    subscribe(listener) { onHost = listener; return () => { onHost = undefined; }; },
  });
  controller.announceSession();
  return {
    a, b, controller, edit, events, views, tick, timers, document, modules,
    host: msg => onHost(msg),
    switchTo(session) { active = session; onSession(active); },
    click(state) {
      const { anchor } = active.composer.root;
      anchor.error = null; // The button clears a previous hint before invoking an action.
      anchor.actions.onAction(state);
    },
    manage() { active.composer.root.anchor.actions.onManage(); },
    isWatching(session) { return watches.has(session.binding.composer.editor); },
    block(type) { blockedType = type; },
    failNextRestore() { restoreFailures++; },
  };
}

const draftOf = session => session.binding.composer.editor.draft;
const buttonOf = session => session.composer.root.anchor;
const ofType = (world, type) => world.events.filter(event => event.type === type).at(-1);
const scope = event => ({ session: event.session, draftVersion: event.draftVersion, requestId: event.requestId });
const first = snapshot('original');

test("defers backfill to its own session and restores the original", () => {
  const world = setup(first);
  assert.equal(world.events.length, 1);
  world.click('optimize');
  assert.equal(buttonOf(world.a).state, 'cancel');
  const a = ofType(world, 'optimization.start');
  world.switchTo(world.b);
  world.click('optimize');
  const b = ofType(world, 'optimization.start');
  world.click('cancel');
  assert.equal(buttonOf(world.b).state, 'optimize');
  world.host({ type: 'draft.apply', ...scope(b), snapshot: b.snapshot, body: 'must not overwrite B' });
  assert.equal(ofType(world, 'draft.writeAck').status, 'stale');
  world.host({ type: 'draft.apply', ...scope(a), snapshot: a.snapshot, body: 'updated A' });
  assert.equal(ofType(world, 'draft.writeAck').status, 'deferred');
  assert.equal(draftOf(world.a).body, 'original');
  world.switchTo(world.a);
  world.host({ type: 'optimization.state', status: 'running', ...scope(a), snapshot: a.snapshot });
  world.host({ type: 'draft.apply', ...scope(a), snapshot: a.snapshot, body: 'updated A' });
  assert.equal(buttonOf(world.a).state, 'restore');
  assert.equal(draftOf(world.a).body, 'updated A');
  assert.equal(draftOf(world.b).body, 'second draft');
  assert.equal(ofType(world, 'draft.changed'), undefined, 'own transaction must not invalidate');
  const applied = ofType(world, 'draft.writeAck');
  world.click('restore');
  const restore = ofType(world, 'restore.request');
  assert.equal(restore.draftVersion, applied.writtenVersion);
  world.host({ type: 'draft.restore', ...scope(restore), expectedSnapshot: applied.snapshot, snapshot: a.snapshot });
  assert.equal(draftOf(world.a).body, 'original');
  assert.equal(buttonOf(world.a).state, 'optimize');
  world.controller.dispose();
});
test("rejects the result after the user changes text and then puts it back", () => {
  const world = setup(first);
  world.click('optimize');
  const start = ofType(world, 'optimization.start');
  world.edit(world.a, snapshot('user edit'));
  world.edit(world.a, first);
  world.host({ type: 'draft.apply', ...scope(start), snapshot: start.snapshot, body: 'must not overwrite' });
  assert.equal(ofType(world, 'draft.writeAck').status, 'stale');
  assert.equal(draftOf(world.a).body, 'original');
  assert.equal(buttonOf(world.a).state, 'optimize');
  world.controller.dispose();
});
test("rehydrates restore state and retries its acknowledgement on reconnect", () => {
  const optimized = snapshot('already optimized');
  const world = setup(optimized);
  const session = ofType(world, 'session.changed');
  world.host({ type: 'optimization.state', ...scope(session), requestId: 'previous-page', status: 'restorable', expectedSnapshot: guard(optimized) });
  assert.equal(buttonOf(world.a).state, 'restore');
  world.click('restore');
  const restore = ofType(world, 'restore.request');
  world.block('draft.writeAck');
  world.host({ type: 'draft.restore', ...scope(restore), expectedSnapshot: guard(optimized), snapshot: guard(first) });
  assert.equal(draftOf(world.a).body, 'original');
  assert.equal(ofType(world, 'draft.writeAck'), undefined);
  world.block(undefined);
  world.controller.announceSession();
  assert.equal(ofType(world, 'draft.writeAck').status, 'applied');
  world.controller.dispose();
});
test("keeps the draft usable when sending a request fails", () => {
  const world = setup(first);
  world.block('optimization.start');
  world.click('optimize');
  assert.equal(buttonOf(world.a).state, 'optimize');
  assert.ok(buttonOf(world.a).error);
  assert.equal(draftOf(world.a).body, 'original');
  world.controller.dispose();
});


test("keeps attachment metadata observation while an original editor remains mounted", () => {
  const attached = snapshot("original", "preview-a:1");
  const world = setup(attached);
  world.click("optimize");
  const start = ofType(world, "optimization.start");
  world.switchTo(world.b);
  assert.equal(world.isWatching(world.a), true);
  world.edit(world.a, snapshot("original", "preview-a:2"));
  world.switchTo(world.a);
  assert.equal(ofType(world, "draft.changed").session.id, "a");
  world.host({ type: "draft.apply", ...scope(start), snapshot: start.snapshot, body: "must not overwrite" });
  assert.equal(ofType(world, "draft.writeAck").status, "stale");
  assert.equal(draftOf(world.a).body, "original");
  world.controller.dispose();
});
test("keeps the request running when optional native attributes disappear on the bridge", () => {
  const native = snapshot("original");
  native.snapshot.attrs = { start: undefined, end: undefined };
  const world = setup(native);
  world.click("optimize");
  const start = ofType(world, "optimization.start");
  assert.deepEqual(start.snapshot.doc.attrs, {});
  // The Go running state echoes the snapshot from the original request.
  world.host({ type: "optimization.state", ...scope(start), snapshot: start.snapshot, status: "running" });
  assert.equal(buttonOf(world.a).state, "cancel");
  assert.equal(ofType(world, "draft.changed"), undefined);
  world.controller.dispose();
});
test("reports failed management navigation to the button without interrupting optimization", () => {
  const world = setup(first);
  world.click("optimize");
  const running = ofType(world, "optimization.start");
  world.block("management.open");
  // C04 catches this error in invoke() and displays its management hint.
  assert.throws(() => world.manage());
  assert.equal(buttonOf(world.a).state, "cancel");
  assert.equal(draftOf(world.a).body, "original");
  assert.equal(ofType(world, "optimization.cancel"), undefined);
  world.block(undefined);
  world.manage();
  assert.equal(ofType(world, "management.open").type, "management.open");
  world.click("cancel");
  assert.equal(ofType(world, "optimization.cancel").requestId, running.requestId);
  world.controller.dispose();
});

test("shows a fresh hint on every failed restore retry", () => {
  const optimized = snapshot("already optimized");
  const world = setup(optimized);
  const session = ofType(world, "session.changed");
  world.host({
    type: "optimization.state", ...scope(session), requestId: "previous-page", status: "restorable",
    expectedSnapshot: guard(optimized),
  });
  world.block("restore.request");

  world.click("restore");
  const anchor = buttonOf(world.a);
  assert.ok(anchor.error);

  world.click("restore");
  assert.equal(anchor.errors.length, 2, "retry while the previous hint is visible");

  anchor.error = null; // Simulate the button's auto-hide timer.
  world.click("restore");
  assert.equal(anchor.errors.length, 3, "retry after the hint automatically disappeared");
  assert.ok(anchor.error);
  assert.equal(anchor.state, "restore");
  assert.equal(draftOf(world.a).body, "already optimized");
  world.controller.dispose();
});
test("invalidates an optimization after an unsupported edit is undone", () => {
  const world = setup(first);
  world.click("optimize");
  const request = ofType(world, "optimization.start");

  world.edit(world.a, null);
  assert.equal(ofType(world, "draft.changed")?.session.id, "a");
  world.edit(world.a, first);

  world.host({ type: "draft.apply", ...scope(request), snapshot: request.snapshot, body: "must not overwrite" });
  assert.equal(ofType(world, "draft.writeAck").status, "stale");
  assert.equal(buttonOf(world.a).state, "optimize");
  assert.equal(draftOf(world.a).body, "original");
  world.controller.dispose();
});

test("clears the restore opportunity after an unsupported edit is undone", () => {
  const optimized = snapshot("already optimized");
  const world = setup(optimized);
  const session = ofType(world, "session.changed");
  const request = { ...scope(session), requestId: "previous-page" };
  world.host({ type: "optimization.state", ...request, status: "restorable", expectedSnapshot: guard(optimized) });
  assert.equal(buttonOf(world.a).state, "restore");

  world.edit(world.a, null);
  world.edit(world.a, optimized);

  world.host({ type: "draft.restore", ...request, snapshot: guard(first), expectedSnapshot: guard(optimized) });
  assert.equal(ofType(world, "draft.writeAck").status, "stale");
  assert.equal(buttonOf(world.a).state, "optimize");
  assert.equal(draftOf(world.a).body, "already optimized");
  world.controller.dispose();
});

test("defers while a replacement editor has not acquired a native view", () => {
  const world = setup(first);
  world.click("optimize");
  const request = ofType(world, "optimization.start");
  world.switchTo(world.b);
  world.a.binding.composer.editor.nativeReady = false;
  world.edit(world.a, null);
  world.switchTo(world.a);

  world.host({ type: "draft.apply", ...scope(request), snapshot: request.snapshot, body: "updated" });
  assert.equal(ofType(world, "draft.writeAck").status, "deferred");
  assert.equal(ofType(world, "draft.changed"), undefined);

  world.a.binding.composer.editor.nativeView = { state: { doc: first.snapshot } };
  world.a.binding.composer.editor.nativeReady = true;
  world.edit(world.a, first);
  world.host({ type: "draft.apply", ...scope(request), snapshot: request.snapshot, body: "updated" });
  assert.equal(ofType(world, "draft.writeAck").status, "applied");
  assert.equal(draftOf(world.a).body, "updated");
  world.controller.dispose();
});

const progress = (sequence, length, phase = "running") =>
  ({ sequence, phase, durationsUs: Array(length).fill(1000) });

test("coalesces scoped progress on the next frame and ignores stale messages and retired jobs", () => {
  const world = setup(first);
  world.click("optimize");
  const start = ofType(world, "optimization.start");
  assert.equal(start.readUs, 2000);
  const event = { type: "optimization.progress", ...scope(start) };
  world.host({ ...event, progress: progress(2, 4) });
  world.host({ ...event, progress: progress(5, 8) });
  world.host({ ...event, progress: progress(4, 6) });
  world.host({ ...event, draftVersion: start.draftVersion + 1, progress: progress(6, 9) });
  world.host({ ...event, requestId: "other", progress: progress(6, 9) });
  assert.equal(world.views.length, 0);
  world.tick();
  const view = world.views[0];
  assert.equal(view.frames.length, 1);
  assert.equal(view.frames[0].current, 7);
  world.tick(100);
  assert.equal(view.frames.at(-1).elapsedMs, 108);
  assert.equal(world.events.length, 2, "the local clock must not poll the bridge");
  world.click("cancel");
  assert.equal(buttonOf(world.a).state, "optimize");
  world.host({ ...event, progress: progress(8, 10) });
  world.tick();
  const cancelled = view.frames.at(-1);
  assert.equal(cancelled.status, "cancelled");
  assert.equal(cancelled.current, 7);
  assert.equal(cancelled.groups[3].status, "halt");
  assert.equal(cancelled.elapsedMs, 110);
  view.element.dispatchEvent(new Event("pointerenter"));
  world.tick(900);
  assert.equal(view.frames.at(-1).elapsedMs, 110);
  assert.equal(view.closed, false);
  world.tick(100);
  assert.equal(view.closed, true);
  assert.equal(world.views.length, 1);
  assert.equal(world.timers.size, 0);
  world.controller.dispose();
});

test("editing or starting a new request dismisses manual cancellation immediately", () => {
  const world = setup(first);
  world.click("optimize");
  world.click("cancel");
  world.tick();
  assert.equal(world.views[0].frames[0].status, "cancelled");
  world.edit(world.a, snapshot("new draft"));
  assert.equal(world.views[0].closed, true);
  world.click("optimize");
  const start = ofType(world, "optimization.start");
  world.click("cancel");
  world.tick();
  world.click("optimize");
  assert.equal(world.views[1].closed, true);
  world.host({ type: "optimization.progress", ...scope(start), progress: progress(8, 10) });
  world.tick(1100);
  assert.equal(world.views[2].frames[0].status, "running");
  assert.equal(world.views[2].frames[0].current, 1);
  assert.equal(world.views[2].closed, false);
  world.controller.dispose();
});

test("keeps progress isolated across sessions, sleeps when hidden and freezes waiting time", () => {
  const world = setup(first);
  world.click("optimize");
  const start = ofType(world, "optimization.start");
  world.tick();
  assert.equal(world.views[0].frames[0].current, 1);
  world.document.hidden = true;
  world.document.dispatchEvent(new Event("visibilitychange"));
  world.tick();
  assert.equal(world.timers.size, 0);
  world.document.hidden = false;
  world.document.dispatchEvent(new Event("visibilitychange"));
  world.tick();
  assert.equal(world.views.length, 2);
  world.switchTo(world.b);
  world.host({ type: "optimization.progress", ...scope(start), progress: progress(7, 10, "waiting") });
  world.tick(30000);
  assert.equal(world.views.at(-1).closed, true);
  world.switchTo(world.a);
  world.tick();
  const resumed = world.views.at(-1);
  assert.equal(resumed.frames[0].status, "waiting");
  assert.equal(resumed.frames[0].elapsedMs, 10);
  assert.equal(world.timers.size, 0);
  world.edit(world.a, snapshot("edit"));
  assert.equal(resumed.closed, true);
  world.controller.dispose();
});

test("acknowledges write timing, receives final snapshot and replays it on restore hover", () => {
  const world = setup(first);
  world.click("optimize");
  const start = ofType(world, "optimization.start");
  world.tick();
  world.host({ type: "draft.apply", ...scope(start), snapshot: start.snapshot, body: "ready" });
  const ack = ofType(world, "draft.writeAck");
  assert.equal(ack.writeUs, 2000);
  const final = {
    type: "optimization.state", ...scope(start), status: "restorable", draftVersion: ack.writtenVersion,
    expectedSnapshot: ack.snapshot, progress: progress(11, 10, "completed"),
  };
  world.host(final);
  world.host({ type: "optimization.progress", ...scope(final), progress: progress(12, 7) });
  world.tick();
  const view = world.views.at(-1);
  assert.equal(world.views.length, 1, "writeback and completion should share the same panel");
  assert.equal(view.frames.at(-1).status, "completed");
  assert.equal(view.frames.at(-1).elapsedMs, 10);
  world.tick(1500);
  world.host(final);
  world.tick(500);
  assert.equal(view.closed, true, "a replay must not restart the auto-hide timeout");
  const button = buttonOf(world.a);
  button.element.dispatchEvent(new Event("pointerenter"));
  world.tick();
  const replay = world.views.at(-1);
  assert.equal(replay.closed, false);
  button.element.dispatchEvent(new Event("pointerleave"));
  replay.element.dispatchEvent(new Event("pointerenter"));
  world.tick(800);
  assert.equal(replay.closed, false);
  replay.element.dispatchEvent(new Event("pointerleave"));
  world.tick();
  world.tick(260);
  assert.equal(replay.closed, true);
  assert.equal(button.state, "restore");
  world.controller.dispose();
});

test("does not leave a running timer on screen when the write acknowledgement is lost", () => {
  const world = setup(first);
  world.click("optimize");
  const start = ofType(world, "optimization.start");
  world.tick();
  world.block("draft.writeAck");
  world.host({ type: "draft.apply", ...scope(start), snapshot: start.snapshot, body: "ready" });
  world.tick(300);
  assert.equal(world.views[0].closed, true);
  assert.equal(world.timers.size, 0);
  assert.equal(buttonOf(world.a).state, "restore");
  world.controller.dispose();
});

test("restoring a prior session exposes completion only on hover", () => {
  const world = setup(first);
  const binding = ofType(world, "session.changed");
  world.host({ type: "optimization.state", status: "restorable", ...scope(binding), requestId: "prior",
    expectedSnapshot: guard(first), progress: progress(10, 10, "completed") });
  world.tick();
  assert.equal(world.views.length, 0);
  buttonOf(world.a).element.dispatchEvent(new Event("pointerenter"));
  world.tick();
  assert.equal(world.views[0].frames[0].status, "completed");
  world.switchTo(world.b);
  world.switchTo(world.a);
  world.tick();
  assert.equal(world.views.length, 1);
  assert.equal(world.views[0].closed, true);
  world.controller.dispose();
});

test("keeps writeback functional even if constructing the progress view fails", () => {
  const world = setup(first);
  world.modules["../progress/view"].createProgressView = () => { throw Error("No canvas"); };
  world.click("optimize");
  world.tick();
  const start = ofType(world, "optimization.start");
  world.host({ type: "draft.apply", ...scope(start), snapshot: start.snapshot, body: "ready" });
  assert.equal(ofType(world, "draft.writeAck").status, "applied");
  assert.equal(draftOf(world.a).body, "ready");
  assert.equal(world.timers.size, 0);
  world.controller.dispose();
});

test("retains failed write details without reactivating a retired request", () => {
  const world = setup(first);
  world.modules["../write/index"].applyDraft = () => ({ status: "failed", message: "写入失败" });
  world.click("optimize");
  const start = ofType(world, "optimization.start");
  world.host({ type: "draft.apply", ...scope(start), snapshot: start.snapshot, body: "ready" });
  assert.equal(ofType(world, "draft.writeAck").writeUs, 0);
  world.host({ type: "optimization.state", ...scope(start), status: "failed",
    message: "后端写入失败", progress: progress(11, 10, "failed") });
  world.tick();
  assert.equal(world.views[0].frames[0].message, "写入失败");
  assert.equal(buttonOf(world.a).state, "optimize");
  assert.equal(draftOf(world.a).body, "original");
  world.controller.dispose();
});
test("retains restore after a write failure and clears the error on successful retry", () => {
  const optimized = snapshot("already optimized");
  const world = setup(optimized);
  const session = ofType(world, "session.changed");
  const request = { ...scope(session), requestId: "previous-page" };
  world.host({ type: "optimization.state", ...request, status: "restorable", expectedSnapshot: guard(optimized) });
  const restore = {
    type: "draft.restore", ...request, snapshot: guard(first), expectedSnapshot: guard(optimized),
  };
  world.failNextRestore();
  world.click("restore");
  world.host(restore);

  assert.equal(ofType(world, "draft.writeAck").status, "failed");
  assert.equal(buttonOf(world.a).state, "restore");
  assert.equal(buttonOf(world.a).error, "无法还原当前草稿。");
  assert.equal(draftOf(world.a).body, "already optimized");

  world.click("restore");
  assert.equal(world.events.filter(event => event.type === "restore.request").length, 2);
  world.host(restore);
  assert.equal(ofType(world, "draft.writeAck").status, "applied");
  assert.equal(buttonOf(world.a).state, "optimize");
  assert.equal(buttonOf(world.a).error, null);
  assert.equal(draftOf(world.a).body, "original");
  world.controller.dispose();
});
test("reports an oversized restore and preserves its retry across state replay", () => {
  const optimized = snapshot("already optimized");
  const world = setup(optimized);
  const session = ofType(world, "session.changed");
  const request = { ...scope(session), requestId: "previous-page" };
  const ready = { type: "optimization.state", ...request, status: "restorable", expectedSnapshot: guard(optimized) };
  const oversized = {
    type: "optimization.state", ...request, status: "restorable", message: "草稿过大，无法发送还原请求。",
  };
  world.host(ready);
  world.click("restore");
  world.switchTo(world.b);
  world.host(oversized);
  assert.equal(buttonOf(world.b).error ?? null, null);

  world.switchTo(world.a);
  world.host(ready);
  const anchor = buttonOf(world.a);
  assert.equal(anchor.state, "restore");
  assert.equal(anchor.error, oversized.message);
  assert.equal(draftOf(world.a).body, "already optimized");

  world.click("restore");
  assert.equal(world.events.filter(event => event.type === "restore.request").length, 2);
  world.host(oversized);
  assert.equal(anchor.errors.length, 2);
  assert.equal(anchor.error, oversized.message);

  world.edit(world.a, snapshot("updated by user"));
  world.host(oversized);
  assert.equal(anchor.state, "optimize");
  assert.equal(anchor.error, null);
  assert.equal(draftOf(world.a).body, "updated by user");
  world.controller.dispose();
});
for (const phase of ["running", "restorable"]) {
  test("keeps " + phase + " through a temporary gap in the same active native editor", () => {
    const original = snapshot("original", "stable-attachment");
    const optimized = snapshot("optimized", "stable-attachment");
    const current = phase === "running" ? original : optimized;
    const world = setup(current);
    let request;
    if (phase === "running") {
      world.click("optimize");
      request = scope(ofType(world, "optimization.start"));
    } else {
      request = { ...scope(ofType(world, "session.changed")), requestId: "previous-page" };
      world.host({
        type: "optimization.state", ...request, status: "restorable", expectedSnapshot: guard(optimized),
      });
    }
    const write = phase === "running"
      ? { type: "draft.apply", ...request, snapshot: guard(original), body: optimized.body }
      : { type: "draft.restore", ...request, snapshot: guard(original), expectedSnapshot: guard(optimized) };
    const editor = world.a.binding.composer.editor;
    editor.nativeReady = false;
    world.edit(world.a, null);
    world.host(write);
    assert.equal(ofType(world, "draft.writeAck").status, "deferred");
    assert.equal(ofType(world, "draft.changed"), undefined);

    editor.nativeReady = true;
    world.edit(world.a, current);
    assert.equal(buttonOf(world.a).state, phase === "running" ? "cancel" : "restore");
    world.host(write);
    assert.equal(ofType(world, "draft.writeAck").status, "applied");
    assert.equal(draftOf(world.a).body, phase === "running" ? optimized.body : original.body);
    world.controller.dispose();
  });
}

for (const changed of ["view", "document"]) {
  test("rejects a late write if the native " + changed + " changed during a view gap", () => {
    const world = setup(first);
    world.click("optimize");
    const request = scope(ofType(world, "optimization.start"));
    const editor = world.a.binding.composer.editor;

    editor.nativeReady = false;
    world.edit(world.a, null);
    assert.equal(ofType(world, "draft.changed"), undefined);
    if (changed === "view") editor.nativeView = { state: { doc: first.snapshot } };
    editor.nativeReady = true;
    world.edit(world.a, changed === "document" ? snapshot(first.body) : first);

    assert.equal(ofType(world, "draft.changed").session.id, "a");
    world.host({ type: "draft.apply", ...request, snapshot: guard(first), body: "must not overwrite" });
    assert.equal(ofType(world, "draft.writeAck").status, "stale");
    assert.equal(draftOf(world.a).body, "original");
    world.controller.dispose();
  });
}
for (const phase of ["running", "restorable"]) {
  test("rejects " + phase + " delivery after a writer-only gap with a replacement document", () => {
    const optimized = snapshot("optimized");
    const current = phase === "running" ? first : optimized;
    const world = setup(current);
    let request;
    if (phase === "running") {
      world.click("optimize");
      request = scope(ofType(world, "optimization.start"));
    } else {
      request = { ...scope(ofType(world, "session.changed")), requestId: "previous-page" };
      world.host({
        type: "optimization.state", ...request, status: "restorable", expectedSnapshot: guard(optimized),
      });
    }
    const write = phase === "running"
      ? { type: "draft.apply", ...request, snapshot: guard(first), body: optimized.body }
      : { type: "draft.restore", ...request, snapshot: guard(first), expectedSnapshot: guard(optimized) };
    const editor = world.a.binding.composer.editor;

    editor.nativeReady = false;
    world.host(write);
    assert.equal(ofType(world, "draft.writeAck").status, "deferred");

    // No watcher callback detected the gap or the replacement. A redelivered
    // write must still check native identity, even though the JSON matches.
    editor.nativeReady = true;
    editor.draft = snapshot(current.body);
    editor.nativeView.state.doc = editor.draft.snapshot;
    world.host(write);

    assert.equal(ofType(world, "draft.writeAck").status, "stale");
    assert.equal(draftOf(world.a).body, current.body);
    assert.equal(buttonOf(world.a).state, "optimize");
    world.controller.dispose();
  });
}
test("retries a writer-only gap when the original view and document come back", () => {
  const world = setup(first);
  world.click("optimize");
  const request = ofType(world, "optimization.start");
  const write = { type: "draft.apply", ...scope(request), snapshot: request.snapshot, body: "updated" };
  const editor = world.a.binding.composer.editor;

  editor.nativeReady = false;
  world.host(write);
  assert.equal(ofType(world, "draft.writeAck").status, "deferred");

  editor.nativeReady = true;
  world.host(write);
  assert.equal(ofType(world, "draft.writeAck").status, "applied");
  assert.equal(ofType(world, "draft.changed"), undefined);
  assert.equal(draftOf(world.a).body, "updated");
  world.controller.dispose();
});
