import assert from "node:assert/strict";
import test from "node:test";
import { Schema } from "@milkdown/kit/prose/model";
import { EditorState, Plugin, TextSelection } from "@milkdown/kit/prose/state";
import { readDraft } from "../draft/index";
import { applyDraft, matchesDraft, restoreDraft } from "./index";

const sourceOffsets = { start: { default: undefined }, end: { default: undefined } };
const schema = new Schema({
  nodes: {
    doc: { content: "block+", attrs: sourceOffsets },
    paragraph: { group: "block", content: "inline*", attrs: sourceOffsets },
    unsupported: { group: "block" },
    code_block: { group: "block", content: "text*", attrs: { language: { default: null } } },
    hard_break: { group: "inline", inline: true },
    atMention: { group: "inline", inline: true, attrs: { path: {}, label: {} } },
    skillMention: { group: "inline", inline: true, attrs: { path: {}, label: {} } },
    text: { group: "inline" },
  },
});

function fixture(attachmentId) {
  const fileA = schema.node("atMention", { path: "F:/workspace/A.go", label: "A.go" });
  const fileB = schema.node("atMention", { path: "F:/workspace/B.go", label: "B.go" });
  const skill = schema.node("skillMention", { path: "F:/skills/draw/SKILL.md", label: "draw" });
  const code = schema.node("code_block", { language: "go" }, schema.text("func f() {\n\tprintln(`ok`)\n}\n"));
  const doc = schema.node("doc", null, [schema.node("paragraph", null, [
    schema.text("保留原文字面【优化1-文件1】比较"), fileA, schema.text("与"), fileB,
    schema.node("hard_break"), schema.text("最后用"), skill,
  ]), schema.node("paragraph"), code]);

  const attachments = [];
  const root = { querySelectorAll: () => attachments };
  const editor = { parentElement: root, isConnected: true, closest: () => root, contains: () => false };
  const transactions = [];
  const view = {
    dom: editor,
    state: EditorState.create({ schema, doc }),
    dispatch(transaction) {
      transactions.push(transaction);
      this.updateState(this.state.apply(transaction));
    },
    updateState(state) { this.state = state; },
  };
  editor.__reactProps$test = { composerController: { view } };
  const attach = (id) => attachments.splice(0, attachments.length, {
    contains: () => false,
    closest: () => root,
    getAttribute: (name) => name === "data-attachment-id" ? id ?? null : null,
    get src() { throw new Error("Writer must not read attachment contents."); },
  });
  attach(attachmentId);

  const source = readDraft(editor);
  const original = { doc: source.snapshot, attachmentStamp: source.attachmentStamp };
  const [a, b, s] = source.references.map((reference) => reference.marker);
  const output = `请用${s}对比${b}和${a}。\n保留字面【优化1-文件1】\n\n${source.codeBlocks[0].markdown}\n\n给出总结。`;
  return { attach, code, doc, editor, fileA, fileB, original, output, skill, source, transactions, view };
}

test("a native transaction moves two files and a Skill and keeps code and attachments", () => {
  const { code, doc, editor, fileA, fileB, original, output, skill, transactions, view } = fixture();
  // Codex's native doc and paragraphs include unset start/end attributes.
  // The Go bridge transports JSON, which omits those undefined properties.
  assert.ok(Object.hasOwn(original.doc.attrs, "start"));
  assert.ok(Object.hasOwn(original.doc.content[0].attrs, "end"));
  assert.equal(original.doc.attrs.start, undefined);
  const wireOriginal = JSON.parse(JSON.stringify(original));
  assert.deepEqual(wireOriginal.doc.attrs, {});
  assert.deepEqual(wireOriginal.doc.content[0].attrs, {});

  const written = applyDraft(editor, wireOriginal, output.replaceAll("\n", "\r\n"));
  assert.equal(written.status, "applied");
  assert.equal(written.snapshot.attachmentStamp, original.attachmentStamp);
  assert.equal(transactions.length, 1);
  assert.equal(transactions[0].steps.length, 1);
  assert.equal(transactions[0].getMeta("codex-prompt-enhancer.write"), true);
  assert.deepEqual(view.state.doc.toJSON(), schema.node("doc", null, [
    schema.node("paragraph", null, [
      schema.text("请用"), skill, schema.text("对比"), fileB, schema.text("和"), fileA,
      schema.text("。"), schema.node("hard_break"), schema.text("保留字面【优化1-文件1】"),
    ]),
    code,
    schema.node("paragraph", null, schema.text("给出总结。")),
  ]).toJSON());

  // A selection-only update does not invalidate the restore guard.
  view.updateState(view.state.apply(view.state.tr.setSelection(TextSelection.create(view.state.doc, 1))));
  const wireWritten = JSON.parse(JSON.stringify(written.snapshot));
  const restored = restoreDraft(editor, wireWritten, wireOriginal);
  assert.equal(restored.status, "applied");
  assert.equal(transactions.length, 2);
  assert.equal(transactions[1].steps.length, 1);
  assert.ok(view.state.doc.eq(doc));
  assert.deepEqual(restored.snapshot.doc, original.doc);
});

test("rejects blank output and missing, duplicate, unknown, or damaged references or code", () => {
  const { doc, editor, original, output, source, transactions, view } = fixture();
  const marker = source.references[0].marker;
  const code = source.codeBlocks[0].markdown;
  const invalidResults = [
    " \n ",
    output.replace(marker, ""),
    output + marker,
    output + `${source.markerPrefix}文件99】`,
    output + `${source.markerPrefix}文件1`,
    output.replace(code, ""),
    output.replace("println", "print"),
    output + "\n\n" + code,
  ];
  for (const invalid of invalidResults) {
    assert.equal(applyDraft(editor, original, invalid).status, "failed", invalid);
    assert.ok(view.state.doc.eq(doc));
  }
  assert.equal(transactions.length, 0);
});

test("defer during composition or detach and refuse changed draft or attachment guards", () => {
  const { attach, editor, original, output, transactions, view } = fixture();
  view.composing = true;
  assert.equal(applyDraft(editor, original, output).status, "deferred");
  view.composing = false;
  editor.isConnected = false;
  assert.equal(applyDraft(editor, original, output).status, "deferred");
  editor.isConnected = true;

  const written = applyDraft(editor, original, output);
  assert.equal(written.status, "applied");
  assert.equal(applyDraft(editor, original, output).status, "stale");
  view.updateState(view.state.apply(view.state.tr.insertText("继续编辑", 1)));
  assert.equal(restoreDraft(editor, written.snapshot, original).status, "stale");
  assert.match(view.state.doc.textContent, /^继续编辑/);
  assert.equal(transactions.length, 1);

  const fresh = fixture();
  fresh.attach();
  assert.equal(applyDraft(fresh.editor, fresh.original, fresh.output).status, "stale");
  assert.equal(fresh.transactions.length, 0);
});

test("snapshot comparison ignores JSON property order; identical output needs no dispatch", () => {
  const { editor, original, source, transactions } = fixture();
  const serialized = JSON.stringify(original, (_, value) => {
    if (!value || typeof value !== "object" || Array.isArray(value)) return value;
    return Object.fromEntries(Object.entries(value).reverse());
  });
  const wireGuard = JSON.parse(serialized);
  assert.ok(matchesDraft(source, wireGuard));
  assert.ok(matchesDraft(original, wireGuard));
  assert.equal(matchesDraft(source, { ...wireGuard, doc: { ...wireGuard.doc, attrs: { start: null } } }), false);
  assert.equal(matchesDraft(source, { ...wireGuard, doc: { ...wireGuard.doc, attrs: { start: 0 } } }), false);
  assert.equal(applyDraft(editor, wireGuard, source.body).status, "applied");
  assert.equal(transactions.length, 0);
});

test("a literal open Markdown fence in prose does not consume a later native code block", () => {
  const { code, editor, source, transactions, view } = fixture();
  const literal = schema.node("paragraph", null, [
    schema.text("普通正文"), schema.node("hard_break"), schema.text("```"),
  ]);
  const draft = schema.node("doc", null, [literal, code]);
  view.updateState(EditorState.create({ schema, doc: draft }));
  const current = readDraft(editor);
  const output = `改写正文\n\`\`\`\n\n${current.codeBlocks[0].markdown}\n\n末段。`;
  const result = applyDraft(editor, { doc: current.snapshot, attachmentStamp: source.attachmentStamp }, output);
  assert.equal(result.status, "applied");
  assert.equal(view.state.doc.child(0).lastChild.text, "```");
  assert.ok(view.state.doc.child(1).eq(code));
  assert.equal(transactions.length, 1);
});

function alterWrite(transform) {
  return new Plugin({
    appendTransaction(transactions, _previous, state) {
      if (transactions.some((transaction) => transaction.getMeta("codex-prompt-enhancer.write") &&
        transaction.getMeta("addToHistory") !== false)) {
        return transform(state);
      }
      return null;
    },
  });
}

test("a native transformation after write rolls back to the exact original document", () => {
  const { doc, editor, original, output, transactions, view } = fixture();
  view.updateState(view.state.reconfigure({ plugins: [alterWrite((state) =>
    state.tr.insertText("native", 1).setDocAttribute("start", 12))] }));
  assert.equal(applyDraft(editor, original, output).status, "failed");
  assert.ok(view.state.doc.eq(doc));
  assert.equal(transactions.length, 2);
  assert.equal(transactions[1].getMeta("addToHistory"), false);
});

test("an unreadable result or a changed attachment rolls back only the editor document", () => {
  const unreadable = fixture();
  unreadable.view.updateState(unreadable.view.state.reconfigure({ plugins: [alterWrite((state) =>
    state.tr.insert(0, schema.node("unsupported")))] }));
  assert.equal(applyDraft(unreadable.editor, unreadable.original, unreadable.output).status, "failed");
  assert.ok(unreadable.view.state.doc.eq(unreadable.doc));

  const changed = fixture();
  const dispatch = changed.view.dispatch;
  changed.view.dispatch = function (transaction) {
    dispatch.call(this, transaction);
    if (changed.transactions.length === 1) changed.attach();
  };
  assert.equal(applyDraft(changed.editor, changed.original, changed.output).status, "stale");
  assert.ok(changed.view.state.doc.eq(changed.doc));
  assert.notEqual(readDraft(changed.editor).attachmentStamp, changed.original.attachmentStamp);
  assert.equal(changed.transactions.length, 2);
});

test("if restore is transformed, rollback retains the optimized draft", () => {
  const { editor, original, output, transactions, view } = fixture();
  const written = applyDraft(editor, original, output);
  assert.equal(written.status, "applied");
  const optimized = view.state.doc;
  view.updateState(view.state.reconfigure({ plugins: [alterWrite((state) => state.tr.insertText("native", 1))] }));
  assert.equal(restoreDraft(editor, written.snapshot, original).status, "failed");
  assert.ok(view.state.doc.eq(optimized));
  assert.equal(transactions.length, 3);
});

test("recreated attachment previews with the same ID allow write and restore", () => {
  const { attach, doc, editor, original, output, transactions, view } = fixture("attachment-one");
  const dispatch = view.dispatch;
  view.dispatch = function (transaction) {
    dispatch.call(this, transaction);
    attach("attachment-one");
  };
  const written = applyDraft(editor, original, output);
  assert.equal(written.status, "applied");
  assert.equal(transactions.length, 1);

  const replaced = fixture("attachment-other");
  replaced.view.updateState(EditorState.create({ schema, doc: view.state.doc }));
  assert.equal(restoreDraft(replaced.editor, written.snapshot, original).status, "stale");
  assert.equal(replaced.transactions.length, 0);

  const reopened = fixture("attachment-one");
  reopened.view.updateState(EditorState.create({ schema, doc: view.state.doc }));
  assert.equal(restoreDraft(reopened.editor, written.snapshot, original).status, "applied");
  assert.ok(reopened.view.state.doc.eq(doc));
  assert.equal(reopened.transactions.length, 1);
});
