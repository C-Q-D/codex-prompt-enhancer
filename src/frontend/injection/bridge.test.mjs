import assert from "node:assert/strict";
import test from "node:test";
import { createBridge, createID } from "./bridge.ts";

const identity = { windowId: "window-1", pageId: "-123.456" };
const session = { kind: "thread", id: "thread-a" };
const snapshot = { doc: { type: "doc", content: [] }, attachmentStamp: "" };
const request = { version: 1, ...identity, session, requestId: "request-1", draftVersion: 0 };

test("outgoing message includes the injected page identity and keeps revision zero", () => {
  const received = [];
  const bridge = createBridge(identity, (raw) => received.push(JSON.parse(raw)));
  bridge.send({ type: "page.ready" });
  bridge.send({
    type: "optimization.start",
    session,
    requestId: "request-1",
    draftVersion: 0,
    body: "我的草稿",
    snapshot,
    references: [],
    codeBlocks: [],
  });
  assert.deepEqual(received[0], { version: 1, ...identity, type: "page.ready" });
  assert.deepEqual(received[1], {
    ...request,
    type: "optimization.start",
    body: "我的草稿",
    snapshot,
    references: [],
    codeBlocks: [],
  });
  assert.throws(() => bridge.send({ type: "optimization.start", body: "字".repeat(3_000_000) }), /too large/u);
  assert.equal(received.length, 2);
  assert.notEqual(createID(), createID());
});

test("receives valid apply, restore and state messages only for its page", () => {
  const received = [];
  const bridge = createBridge(identity, () => {});
  const unsubscribe = bridge.subscribe((message) => received.push(message));
  const apply = { ...request, type: "draft.apply", body: "改写草稿", snapshot };
  const restore = { ...request, type: "draft.restore", snapshot, expectedSnapshot: snapshot };
  const state = { ...request, type: "optimization.state", status: "restorable", expectedSnapshot: snapshot };

  assert.equal(bridge.receive(apply), true);
  assert.equal(bridge.receive(restore), true);
  assert.equal(bridge.receive(state), true);
  assert.equal(received.length, 3);
  assert.equal(received[0].draftVersion, 0);
  assert.equal(received[0].windowId, undefined);
  unsubscribe();
  assert.equal(bridge.receive(apply), false);
});

test("passes optional feedback through while keeping restorable status", () => {
  const received = [];
  const bridge = createBridge(identity, () => {});
  bridge.subscribe((message) => received.push(message));
  const feedback = "原始草稿太大，暂时无法还原。";
  const state = { ...request, type: "optimization.state", status: "restorable" };

  assert.equal(bridge.receive({ ...state, message: feedback }), true);
  assert.equal(bridge.receive({ ...state, expectedSnapshot: snapshot, message: feedback }), true);
  assert.equal(bridge.receive({ ...state, message: null }), false);
  assert.equal(bridge.receive({ ...state, message: " " }), false);
  assert.equal(bridge.receive({ ...state, message: "字".repeat(1025) }), false);
  assert.equal(bridge.receive({ ...state, status: "idle", message: feedback }), false);
  assert.deepEqual(received.map(({ status, message }) => ({ status, message })), [
    { status: "restorable", message: feedback },
    { status: "restorable", message: feedback },
  ]);
});

test("does not deliver invalid source, version, scope or payload", () => {
  const bridge = createBridge(identity, () => {});
  bridge.subscribe(() => assert.fail("invalid message reached controller"));
  const apply = { ...request, type: "draft.apply", body: "改写草稿", snapshot };
  const ref = { marker: "【优化1-技能1】", kind: "skill", path: "F:/skill/SKILL.md" };

  for (const message of [
    null,
    { ...apply, version: 2 },
    { ...apply, windowId: "window-2" },
    { ...apply, pageId: "-123.789" },
    { ...apply, draftVersion: -1 },
    { ...apply, draftVersion: Number.MAX_SAFE_INTEGER + 1 },
    { ...apply, requestId: "" },
    { ...apply, session: { kind: "thread", id: "local:thread" } },
    { ...apply, body: "  " },
    { ...apply, snapshot: { doc: { type: "paragraph" }, attachmentStamp: "" } },
    { ...apply, references: [ref, ref] },
    { ...apply, attachments: [] },
    { ...request, type: "optimization.state", status: "failed" },
    { ...request, type: "optimization.state", status: "idle", snapshot },
    { ...request, type: "management.open" },
  ]) {
    assert.equal(bridge.receive(message), false);
  }
});

test("progress rejects extra data, wrong phases and wrong route lengths", () => {
  const bridge = createBridge(identity, () => {});
  bridge.subscribe(() => {});
  const progress = { sequence: 1, phase: "running", durationsUs: [20, 5] };
  const update = { ...request, type: "optimization.progress", progress };
  assert.equal(bridge.receive(update), true);
  for (const bad of [{sequence: 0}, {durationsUs: [-1]}, {durationsUs: [null]},
      {durationsUs: Array(11).fill(1)}, {phase: "failed"}, {body: "x"}]) {
    assert.equal(bridge.receive({...update, progress:{...progress,...bad}}), false);
  }
  const complete = {...update, type: "optimization.state", status: "restorable",
    progress:{sequence:5, phase:"completed", durationsUs:Array(10).fill(1)}};
  assert.equal(bridge.receive(complete), true);
  assert.equal(bridge.receive({...complete, session:{kind:"new",id:"tmp"}}), false);
  assert.equal(bridge.receive({...complete, status:"running"}), false);
});
