import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { test } from "node:test";
import { Schema } from "prosemirror-model";
import { EditorState } from "prosemirror-state";

// The injection's Vite entry accepts extensionless TS imports.
const hook = registerHooks({
  resolve(specifier, context, nextResolve) {
    if (context.parentURL?.endsWith(".ts") && specifier.startsWith("./") && !specifier.endsWith(".ts")) {
      return nextResolve(specifier + ".ts", context);
    }
    return nextResolve(specifier, context);
  },
});
const { getEditorView, readDraft, watchDraft } = await import("./index.ts");
const { serializeDraft } = await import("./serialize.ts");
hook.deregister();

const text = value => ({ type: "text", text: value });
const paragraph = (...content) => ({ type: "paragraph", content });
const doc = (...content) => ({ type: "doc", content });
const ref = (type, path) => ({ type, attrs: { path, label: "source" } });
const schema = new Schema({
  nodes: {
    doc: { content: "paragraph+" },
    paragraph: { content: "text*" },
    text: {},
  },
});

test("builds one body, native snapshot and ordered path-only reference mapping", () => {
  const file = ref("atMention", "F:/test/user file.go");
  const skill = ref("skillMention", "F:/test/tool/SKILL.md");
  const code = {
    type: "code_block",
    attrs: { language: "go" },
    content: [text("  code\n\n")],
  };
  const original = doc(
    paragraph(text("原文【优化"), { ...text("1-文件1】 "), marks: [{ type: "strong" }] }, file, text(" 和 "), skill,
      { type: "hard_break" }, text("下一行 ````"), file),
    paragraph(),
    code,
    paragraph(text("尾段")),
  );
  const result = serializeDraft(original);
  const block = "`````go\n  code\n\n\n`````";
  assert.equal(result.body, "原文【优化1-文件1】 【优化2-文件1】 和 【优化2-技能1】\n下一行 ````【优化2-文件2】\n\n\n\n"
    + block + "\n\n尾段");
  assert.deepEqual(result.references, [
    { marker: "【优化2-文件1】", kind: "file", path: file.attrs.path, node: file },
    { marker: "【优化2-技能1】", kind: "skill", path: skill.attrs.path, node: skill },
    { marker: "【优化2-文件2】", kind: "file", path: file.attrs.path, node: file },
  ]);
  assert.deepEqual(result.codeBlocks, [{ markdown: block, node: code }]);
  assert.deepEqual(result.snapshot, original);
  assert.equal(result.hasText, true);
  assert.equal(result.markerPrefix, "【优化2-");
});

test("keeps empty, whitespace, reference-only and protected-code-only drafts unavailable", () => {
  for (const original of [
    doc(paragraph()),
    doc(paragraph(text(" \t\u200B"))),
    doc(paragraph(ref("atMention", "F:/test/only.go"))),
    doc({ type: "codeBlock", content: [text("  code\r\n")] }),
  ]) {
    assert.equal(serializeDraft(original).hasText, false);
  }
});

test("refuses unsupported document atoms and malformed paths", () => {
  assert.equal(serializeDraft(doc(paragraph(text("不能改写"), { type: "image", attrs: { src: "data:example" } }))), null);
  assert.equal(serializeDraft(doc(paragraph(ref("skillMention", "broken\npath")))), null);
});

class TestObserver {
  static latest;
  records = [];
  constructor(callback) {
    this.callback = callback;
    TestObserver.latest = this;
  }
  observe() {}
  disconnect() { this.disconnected = true; }
  takeRecords() { return this.records.splice(0); }
}

function mockComposer(value) {
  const previews = [];
  const root = { querySelectorAll: () => previews };
  const editor = {
    parentElement: root,
    isConnected: true,
    closest: () => root,
    contains: target => target === editor,
    addEventListener() {},
    removeEventListener() {},
  };
  const view = {
    dom: editor,
    state: EditorState.create({ doc: schema.nodeFromJSON(doc(paragraph(text(value)))) }),
    dispatch(transaction) { this.updateState(this.state.apply(transaction)); },
    updateState(state) { this.state = state; },
  };
  editor.__reactFiber$sample = {
    memoizedState: { memoizedState: { current: { composerController: { view } } } },
  };
  return { editor, previews, root, view };
}

test("observes each native content change including a synchronous edit and revert", () => {
  const { editor, view } = mockComposer("first");
  const originalDispatch = view.dispatch;
  const originalUpdateState = view.updateState;
  assert.equal(getEditorView(editor), view);
  assert.equal(readDraft(editor).body, "first");
  const callbacks = [];
  globalThis.MutationObserver = TestObserver;
  const stop = watchDraft(editor, draft => callbacks.push(draft.body));

  view.dispatch(view.state.tr.setMeta("test-no-content-change", true));
  view.dispatch(view.state.tr.insertText("second", 1, 6));
  view.dispatch(view.state.tr.insertText("first", 1, 7));
  assert.deepEqual(callbacks, ["first", "second", "first"]);

  const snapshot = readDraft(editor);
  snapshot.snapshot.content[0].content[0].text = "tampered";
  assert.equal(view.state.doc.textContent, "first");

  stop();
  assert.equal(view.dispatch, originalDispatch);
  assert.equal(view.updateState, originalUpdateState);
  assert.equal(TestObserver.latest.disconnected, true);
  view.dispatch(view.state.tr.insertText("third", 1, 6));
  assert.equal(callbacks.length, 3);
});

test("requires exact editor ownership and rejects destroyed views", () => {
  const a = mockComposer("first");
  const b = mockComposer("second");
  a.editor.__reactFiber$sample.memoizedProps = { composerController: { view: b.view } };
  assert.equal(getEditorView(a.editor), a.view);
  a.view.isDestroyed = true;
  assert.equal(readDraft(a.editor), null);
});

test("detects an attachment preview change without reading its URL or content", async () => {
  const { editor, root, view, previews } = mockComposer("草稿");
  const preview = {
    closest: () => root,
    contains: target => target === preview,
    getAttribute: () => null,
    get src() { throw new Error("Attachment bytes were read"); },
  };
  previews.push(preview);
  const callbacks = [];
  globalThis.MutationObserver = TestObserver;
  const stop = watchDraft(editor, draft => callbacks.push(draft));
  const before = readDraft(editor);
  assert.ok(before.attachmentStamp);
  assert.equal(before.body, "草稿");
  assert.deepEqual(before.snapshot, view.state.doc.toJSON());

  TestObserver.latest.records.push({ target: preview, type: "attributes", attributeName: "src" });
  const after = readDraft(editor);
  assert.notEqual(after.attachmentStamp, before.attachmentStamp);
  assert.equal(readDraft(editor).attachmentStamp, after.attachmentStamp);
  await Promise.resolve();
  assert.equal(callbacks.length, 2);
  assert.equal(callbacks[1].attachmentStamp, after.attachmentStamp);

  previews.pop();
  TestObserver.latest.callback([{ target: root, type: "childList" }]);
  assert.equal(callbacks.at(-1).attachmentStamp, "");
  stop();
});

test("stable native attachment IDs survive remounts and renderer reconstruction", () => {
  function render(ids) {
    const { editor, root, previews } = mockComposer("有附件的草稿");
    for (const id of ids) {
      const chip = {
        closest: () => root,
        contains: target => target === chip || target === image,
        getAttribute: name => name === "data-attachment-id" ? id : null,
      };
      const image = {
        closest: () => root,
        contains: target => target === image,
        getAttribute(name) {
          assert.equal(name, "data-attachment-id");
          return null;
        },
      };
      previews.push(chip, image);
    }
    return { editor, previews };
  }

  const initial = render(["photo-1", "photo-2"]);
  const replacement = render(["photo-1", "photo-2"]);
  const stamp = readDraft(initial.editor).attachmentStamp;
  assert.equal(stamp, JSON.stringify([["id", "photo-1"], ["id", "photo-2"]]));
  assert.equal(readDraft(replacement.editor).attachmentStamp, stamp);
  assert.notEqual(readDraft(render(["photo-1", "photo-3"]).editor).attachmentStamp, stamp);
  assert.notEqual(readDraft(render(["photo-2", "photo-1"]).editor).attachmentStamp, stamp);
  assert.notEqual(readDraft(render(["photo-1"]).editor).attachmentStamp, stamp);

  const callbacks = [];
  globalThis.MutationObserver = TestObserver;
  const stop = watchDraft(initial.editor, draft => callbacks.push(draft));
  const root = initial.editor.closest();
  for (const preview of replacement.previews) preview.closest = () => root;
  initial.previews.splice(0, initial.previews.length, ...replacement.previews);
  TestObserver.latest.callback([{ type: "childList", target: initial.editor.closest() }]);
  assert.equal(callbacks.length, 1);
  assert.equal(readDraft(initial.editor).attachmentStamp, stamp);
  stop();
});

function imageEntries(id) {
  return {
    id,
    get src() { throw new Error("Image data was read"); },
    get localPath() { throw new Error("Image path was read"); },
  };
}

function connectFiberChildren(parent, children) {
  parent.child = children[0];
  children.forEach((child, index) => {
    child.return = parent;
    child.sibling = children[index + 1];
  });
}

function renderNativeImages(ids) {
  const composer = mockComposer("带图片的草稿");
  const host = { stateNode: {} };
  host.stateNode.current = host;
  const active = { stateNode: composer.root, return: host };
  const owner = {
    memoizedProps: { imageAttachments: ids.map(imageEntries) },
    return: active,
  };
  for (const id of ids) {
    const image = {
      tagName: "IMG",
      closest: () => composer.root,
      contains: target => target === image,
      getAttribute(name) {
        assert.equal(name, "data-attachment-id");
        return null;
      },
    };
    image.__reactFiber$fixture = { stateNode: image, return: owner };
    composer.previews.push(image);
  }
  connectFiberChildren(host, [active]);
  connectFiberChildren(active, [owner]);
  connectFiberChildren(owner, composer.previews.map(image => image.__reactFiber$fixture));
  return { ...composer, active, host, owner };
}

const firstImage = "66666666-6e66-4d66-9666-666666666666";
const secondImage = "77777777-7f77-4d77-a777-777777777777";

test("uses only committed Codex image attachment IDs for multiple remounted previews", () => {
  const ids = [firstImage, secondImage];
  const instance = renderNativeImages(ids);
  const stamp = readDraft(instance.editor).attachmentStamp;
  assert.equal(stamp, JSON.stringify(ids.map(id => ["image", id])));
  assert.equal(readDraft(renderNativeImages(ids).editor).attachmentStamp, stamp);
  assert.notEqual(readDraft(renderNativeImages(ids.toReversed()).editor).attachmentStamp, stamp);
  assert.notEqual(readDraft(renderNativeImages([firstImage]).editor).attachmentStamp, stamp);

  // React may retain an older host Fiber on an existing DOM node after a commit.
  const staleRoot = instance.host;
  const committedRoot = { stateNode: staleRoot.stateNode };
  committedRoot.stateNode.current = committedRoot;
  const committedOwner = {
    memoizedProps: { imageAttachments: ids.toReversed().map(imageEntries) },
    return: { stateNode: instance.root, return: committedRoot },
  };
  connectFiberChildren(committedRoot, [committedOwner.return]);
  connectFiberChildren(committedOwner.return, [committedOwner]);
  const alternateImages = instance.previews.map(image => {
    const alternate = { stateNode: image };
    image.__reactFiber$fixture.alternate = alternate;
    return alternate;
  });
  connectFiberChildren(committedOwner, alternateImages);
  assert.equal(readDraft(instance.editor).attachmentStamp, JSON.stringify(ids.toReversed().map(id => ["image", id])));
});

test("falls back to preview identity for ambiguous or out-of-scope image catalogs", () => {
  const instance = renderNativeImages([firstImage, secondImage]);
  const expected = readDraft(instance.editor).attachmentStamp;
  instance.owner.memoizedProps.imageAttachments = [imageEntries(firstImage)];
  assert.notEqual(readDraft(instance.editor).attachmentStamp, expected);
  assert.equal(JSON.parse(readDraft(instance.editor).attachmentStamp)[0][0], "preview");

  const foreign = renderNativeImages([firstImage]);
  foreign.active.stateNode = {};
  assert.equal(JSON.parse(readDraft(foreign.editor).attachmentStamp)[0][0], "preview");

  const duplicated = renderNativeImages([firstImage, firstImage]);
  assert.equal(JSON.parse(readDraft(duplicated.editor).attachmentStamp)[0][0], "preview");
});

test("reads IDs through a committed parent that reused its old image Fiber", () => {
  const instance = renderNativeImages([firstImage]);
  const committedRoot = { stateNode: instance.host.stateNode };
  const committedComposer = { stateNode: instance.root };
  const committedOwner = { memoizedProps: { imageAttachments: [imageEntries(secondImage)] } };
  const imageFiber = instance.previews[0].__reactFiber$fixture;
  committedRoot.stateNode.current = committedRoot;
  connectFiberChildren(committedRoot, [committedComposer]);
  connectFiberChildren(committedComposer, [committedOwner]);
  committedOwner.child = imageFiber;
  instance.owner.alternate = committedOwner;
  assert.equal(imageFiber.return, instance.owner);
  assert.equal(readDraft(instance.editor).attachmentStamp, JSON.stringify([["image", secondImage]]));
});

test("agrees across all in-composer catalogs or falls back to preview identity", () => {
  const ids = [firstImage, secondImage];
  const instance = renderNativeImages(ids);
  const expected = readDraft(instance.editor).attachmentStamp;
  const outer = { memoizedProps: { imageAttachments: ids.map(imageEntries) } };
  connectFiberChildren(instance.active, [outer]);
  connectFiberChildren(outer, [instance.owner]);

  assert.equal(readDraft(instance.editor).attachmentStamp, expected);
  outer.memoizedProps.imageAttachments = [firstImage, "88888888-8888-4888-8888-888888888888"].map(imageEntries);
  assert.deepEqual(JSON.parse(readDraft(instance.editor).attachmentStamp).map(([kind]) => kind), ["preview", "preview"]);

  outer.memoizedProps.imageAttachments = ids.toReversed().map(imageEntries);
  assert.deepEqual(JSON.parse(readDraft(instance.editor).attachmentStamp).map(([kind]) => kind), ["preview", "preview"]);

  outer.memoizedProps.imageAttachments = ids.map(imageEntries);
  instance.active.memoizedProps = { imageAttachments: ids.toReversed().map(imageEntries) };
  assert.equal(readDraft(instance.editor).attachmentStamp, expected);
});

test("finds the current React root beyond the Codex provider tree", () => {
  const instance = renderNativeImages([firstImage]);
  let parent = instance.host;
  for (let level = 0; level < 420; level += 1) {
    const provider = {};
    connectFiberChildren(parent, [provider]);
    parent = provider;
  }
  connectFiberChildren(parent, [instance.active]);
  assert.equal(readDraft(instance.editor).attachmentStamp, JSON.stringify([["image", firstImage]]));
});
