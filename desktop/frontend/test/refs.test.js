"use strict";
const test = require("node:test");
const assert = require("node:assert");
const R = require("../dist/artifacts/refs.js");

const tool = (refs) => ({ type: "tool", tool: { name: "artifact.create", done: true, refs } });

test("plan places refs after the tool call that made them", () => {
  const items = [
    { type: "user", text: "old" }, { type: "assistant", text: "old answer" }, // historical message without refs
    { type: "user", text: "draw" },
    tool([{ id: "art_a", revision: 1, title: "A" }]),
    tool([{ id: "art_b", revision: 1, title: "B" }, { id: "art_c", revision: 1, title: "C" }]), // two in one call group
    { type: "assistant", text: "done" },
  ];
  const p = R.plan(items);
  assert.deepStrictEqual([...p.keys()], [3, 4]);
  assert.deepStrictEqual(p.get(4).map((e) => e.ref.id), ["art_b", "art_c"]);
  assert.ok(p.get(4).every((e) => e.latest));
});

test("an updated artifact is drawn at its latest reference only", () => {
  const items = [tool([{ id: "art_a", revision: 1, title: "A" }]), { type: "assistant", text: "x" }, tool([{ id: "art_a", revision: 2, title: "A" }])];
  const p = R.plan(items);
  assert.strictEqual(p.get(0)[0].latest, false);
  assert.strictEqual(p.get(2)[0].latest, true);
  assert.match(R.slotHTML("s", p.get(0)[0]), /artifact-later/);
  assert.match(R.slotHTML("s", p.get(2)[0]), /class="artifact-slot"/);
});

test("plan ignores items without refs and malformed refs", () => {
  assert.strictEqual(R.plan([{ type: "tool", tool: {} }, { type: "tool", tool: { refs: [null, {}] } }, null]).size, 0);
  assert.strictEqual(R.plan(undefined).size, 0);
});

test("slotHTML escapes reference fields", () => {
  const html = R.slotHTML(`s"><x`, { ref: { id: `art_"><img>`, title: "<b>", revision: 1 }, latest: true });
  assert.doesNotMatch(html, /<img>|<b>|"><x/);
});

test("resolve caches views and reloads newer revisions; missing records resolve to a state", async () => {
  let calls = 0;
  const load = async (sid, id) => { calls++; return id === "art_gone" ? { id, state: "missing", message: "gone" } : { id, state: "ok", revision: calls }; };
  const v1 = await R.resolve("s", { id: "art_a", revision: 1 }, load);
  const v2 = await R.resolve("s", { id: "art_a", revision: 1 }, load);
  assert.strictEqual(v1, v2);
  assert.strictEqual(calls, 1);
  await R.resolve("s", { id: "art_a", revision: 2 }, load);
  assert.strictEqual(calls, 2);
  const gone = await R.resolve("s", { id: "art_gone", revision: 1 }, load);
  assert.strictEqual(gone.state, "missing");
  const failed = await R.resolve("s", { id: "art_err", revision: 1 }, async () => { throw new Error("bridge down"); });
  assert.strictEqual(failed.state, "error");
  assert.match(failed.message, /bridge down/);
  R.forget("s");
  assert.strictEqual(R._views.size, 0);
});
