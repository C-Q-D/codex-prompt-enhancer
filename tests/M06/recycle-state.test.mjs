import assert from "node:assert/strict";
import test from "node:test";
import { useRecycleEntry } from "../../src/frontend/src/manager/recycle/useRecycleEntry.ts";

const entry = { libraryId: "test", path: "分类" };

function setup(overrides = {}) {
  const state = useRecycleEntry({
    libraryId: () => entry.libraryId,
    activePath: () => "分类备份/当前.md",
    editedFile: () => ({ ...entry, path: "分类/文档.md" }),
    checkCanRecycle: async () => true,
    recycleEntry: async () => assert.fail("unexpected recycle"),
    afterRecycle: async () => assert.fail("unexpected refresh"),
    notify() {},
    ...overrides,
  });
  return { state, request: () => state.request(entry, "directory", entry.path) };
}

test("保护根目录、当前文件及其父目录，允许同前缀的相邻目录", async () => {
  const path = "分类/当前.md";
  const { state, request } = setup({ activePath: () => path });
  assert.ok(state.protection({ ...entry, path: "" }, "directory"));
  assert.ok(state.protection({ ...entry, path }, "file"));
  assert.ok(state.protection(entry, "directory"));
  await request();
  assert.equal(state.pending.value, null);
  assert.equal(setup().state.protection(entry, "directory"), "");
});

test("编辑器拒绝、切库或取消时不回收", async () => {
  let library = entry.libraryId;
  let allow = false;
  const { state, request } = setup({
    libraryId: () => library,
    checkCanRecycle: async () => allow,
  });
  await request();
  assert.equal(state.pending.value, null);
  allow = true;
  await request();
  assert.ok(state.pending.value);
  state.cancel();
  await state.confirm();
  assert.equal(state.pending.value, null);
  const waiting = request();
  library = "other";
  await waiting;
  assert.equal(state.pending.value, null);
  assert.equal(state.busy.value, false);
  assert.equal(state.error.value, "");
});

test("失败保留确认框，重试时连续确认只回收一次", async () => {
  const requests = [];
  const completed = [];
  const { state, request } = setup({
    recycleEntry: async (target) => {
      requests.push(target);
      return requests.length === 1
        ? { error: { message: "Windows 回收失败" }, value: null }
        : { error: null, value: target };
    },
    afterRecycle: async (...args) => completed.push(args),
  });
  await request();
  await state.confirm();
  assert.ok(state.pending.value);
  assert.equal(state.error.value, "Windows 回收失败");
  assert.deepEqual(completed, []);
  await Promise.all([state.confirm(), state.confirm()]);
  assert.equal(state.pending.value, null);
  assert.equal(state.error.value, "");
  assert.deepEqual(requests, [entry, entry]);
  assert.deepEqual(completed, [[entry, true]]);
});
