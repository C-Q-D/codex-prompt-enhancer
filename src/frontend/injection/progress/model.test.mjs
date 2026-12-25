import test from "node:test";
import assert from "node:assert/strict";
import { createProgressFrame } from "./model.ts";

for (const [kind, counts] of [["thread", [2,2,3,1,1,1]], ["new", [2,2,3,2,2,1]]]) {
  test(kind + " preserves all timings across coalesced updates and deferred writes", () => {
    const total = counts.reduce((n, k) => n+k, 0);
    const durationsUs = Array.from({length:total}, (_, i) => (i+1)*1000);
    const frame = (phase, n) => createProgressFrame(kind,
      {sequence: 5, phase, durationsUs: durationsUs.slice(0, n)}, 7000);
    const running = frame("running", 6);
    assert.deepEqual(running.groups.map(g => g.items.length), counts);
    assert.deepEqual(running.groups.map(g => g.status), ["done","done","now","wait","wait","wait"]);
    assert.equal(running.groups[2].ms, 7011);
    assert.equal(running.elapsedMs, 7021);
    const failed = frame("failed", 6);
    assert.equal(failed.groups[2].items[1].status, "fail");
    assert.equal(failed.elapsedMs, 21);
    const completed = frame("completed", total);
    assert.ok(completed.groups.every(g => g.status === "done"));
    assert.equal(completed.elapsedMs, total*(total+1)/2);
    const waiting = frame("waiting", total);
    assert.equal(waiting.elapsedMs, completed.elapsedMs);
    assert.equal(waiting.groups[5].status, "now");
    assert.equal(waiting.groups[5].items[0].label, "写回输入框");
    const cancelled = createProgressFrame(kind, { sequence: 8, phase: "waiting", durationsUs }, 7000, undefined, true);
    assert.equal(cancelled.status, "cancelled");
    assert.equal(cancelled.elapsedMs, waiting.elapsedMs);
    assert.equal(cancelled.groups[5].status, "halt");
    assert.equal(cancelled.groups[5].items[0].status, "halt");
  });
}
