import assert from "node:assert/strict";
import { test } from "node:test";
import { useLibrarySync } from "../../src/frontend/src/manager/sync/useLibrarySync.ts";

test("M07-AC02 an older scan cannot refresh the editor after a newer scan", async () => {
  const oldScan = Promise.withResolvers();
  const scans = [oldScan.promise, Promise.resolve(true)];
  const editorReads = [];
  const sync = useLibrarySync({
    browser: { libraryId: { value: "library" }, refresh: () => scans.shift() },
    editor: {
      async refreshCleanDocument(id, stillCurrent) {
        assert.ok(stillCurrent());
        editorReads.push(id);
      },
    },
  });

  const old = sync.refresh("library");
  assert.equal(await sync.refresh("library"), true);
  oldScan.resolve(true);
  assert.equal(await old, false);
  assert.deepEqual(editorReads, ["library"]);
});

test("M07-AC02 a committed library switch invalidates a pending document read", async () => {
  const oldRead = Promise.withResolvers();
  const readStarted = Promise.withResolvers();
  const libraryId = { value: "before" };
  const editorUpdates = [];
  const sync = useLibrarySync({
    browser: { libraryId, refresh: async () => true },
    editor: {
      async refreshCleanDocument(id, stillCurrent) {
        if (id === "before") {
          readStarted.resolve();
          await oldRead.promise;
        }
        if (stillCurrent()) editorUpdates.push(id);
      },
    },
  });

  const old = sync.refresh("before");
  await readStarted.promise;
  sync.invalidate();
  libraryId.value = "after";
  assert.equal(await sync.refresh("after"), true);
  oldRead.resolve();
  assert.equal(await old, false);
  assert.deepEqual(editorUpdates, ["after"]);
});

test("M07-AC06 a failed scan leaves the editor alone", async () => {
  const sync = useLibrarySync({
    browser: { libraryId: { value: "library" }, refresh: async () => false },
    editor: { refreshCleanDocument: () => assert.fail("unexpected editor refresh") },
  });
  assert.equal(await sync.refresh("library"), false);
});

test("A mutation refresh commits only the tree", async () => {
  const sync = useLibrarySync({
    browser: { libraryId: { value: "library" }, refresh: async () => true },
    editor: { refreshCleanDocument: () => assert.fail("unexpected editor refresh") },
  });
  assert.equal(await sync.refresh("library", { refreshDocument: false }), true);
});

test("a mutation scan completes the pending focus refresh of a clean document", async () => {
  const firstScan = Promise.withResolvers();
  let scanCount = 0;
  let editorReads = 0;
  const sync = useLibrarySync({
    browser: {
      libraryId: { value: "library" },
      refresh: async () => ++scanCount === 1 ? firstScan.promise : true,
    },
    editor: {
      async refreshCleanDocument(id, stillCurrent) {
        assert.equal(id, "library");
        assert.ok(stillCurrent());
        editorReads++;
      },
    },
  });

  const focus = sync.refresh("library");
  assert.equal(await sync.refresh("library", { refreshDocument: false }), true);
  firstScan.resolve(true);
  assert.equal(await focus, false);
  assert.equal(editorReads, 1);
  await sync.refresh("library", { refreshDocument: false });
  assert.equal(editorReads, 1);
});

test("a mutation replaces an in-flight document read without losing the update", async () => {
  const firstRead = Promise.withResolvers();
  const firstReadStarted = Promise.withResolvers();
  let reads = 0;
  const accepted = [];
  const sync = useLibrarySync({
    browser: { libraryId: { value: "library" }, refresh: async () => true },
    editor: {
      async refreshCleanDocument(_id, stillCurrent) {
        const revision = ++reads;
        if (revision === 1) {
          firstReadStarted.resolve();
          await firstRead.promise;
        }
        if (stillCurrent()) accepted.push(revision);
      },
    },
  });

  const focus = sync.refresh("library");
  await firstReadStarted.promise;
  assert.equal(await sync.refresh("library", { refreshDocument: false }), true);
  firstRead.resolve();
  assert.equal(await focus, false);
  assert.deepEqual(accepted, [2]);
});
