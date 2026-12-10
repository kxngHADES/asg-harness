"use strict";
const test = require("node:test");
const assert = require("node:assert");
const R = require("../dist/artifacts/registry.js");

const noop = () => ({});

test("register and resolve by type and format", () => {
  const r = R.register({ id: "t.one", type: "testtype", formats: ["a", "b"], render: noop });
  assert.strictEqual(R.resolve("testtype", "a").id, "t.one");
  assert.strictEqual(R.resolve("testtype", "b", "1.2").id, "t.one");
  assert.deepStrictEqual(r.modes, ["inline", "sidepanel"]); // defaults filled
  assert.strictEqual(r.payload, 1);
  R.unregister("t.one");
  assert.strictEqual(R.resolve("testtype", "a"), R.FALLBACK);
});

test("wildcard formats and overriding a renderer", () => {
  R.register({ id: "t.any", type: "wild", formats: ["*"], render: noop });
  R.register({ id: "t.exact", type: "wild", formats: ["x"], render: noop });
  assert.strictEqual(R.resolve("wild", "x").id, "t.exact");
  assert.strictEqual(R.resolve("wild", "other").id, "t.any");
  R.register({ id: "t.exact2", type: "wild", formats: ["x"], render: noop });
  assert.strictEqual(R.resolve("wild", "x").id, "t.exact2");
  for (const id of ["t.any", "t.exact", "t.exact2"]) R.unregister(id);
});

test("unknown formats and other major versions use the fallback", () => {
  R.register({ id: "t.v1", type: "ver", formats: ["f"], render: noop });
  assert.strictEqual(R.resolve("nope", "nope"), R.FALLBACK);
  assert.strictEqual(R.resolve("ver", "f", "2.0"), R.FALLBACK);
  R.unregister("t.v1");
});

test("invalid renderers are refused with a clear error", () => {
  assert.throws(() => R.register(null), /must be an object/);
  assert.throws(() => R.register({ id: "x", type: "t", formats: [], render: noop }), /formats/);
  assert.throws(() => R.register({ id: "x", type: "t", formats: ["f"] }), /render must be a function/);
  assert.throws(() => R.register({ id: "x", type: "t", formats: ["f"], render: noop, modes: ["popup"] }), /unknown mode/);
  assert.throws(() => R.register({ id: "x", type: "t", formats: ["f"], render: noop, actions: ["run"] }), /unknown action/);
  assert.throws(() => R.register({ id: "x", type: "t", formats: ["f"], render: noop, exports: [{ format: "png" }] }), /export/);
});

test("registered renderers are frozen and listed", () => {
  const r = R.register({ id: "t.frozen", type: "fz", formats: ["f"], render: noop });
  assert.ok(Object.isFrozen(r));
  assert.ok(R.list().some((x) => x.id === "t.frozen"));
  R.unregister("t.frozen");
});

// A minimal DOM for the fallback renderer.
function fakeEl(tag = "div") {
  return { tag, children: [], textContent: "", className: "", appendChild(c) { this.children.push(c); return c; }, replaceChildren(...c) { this.children = c; } };
}
global.document = { createElement: fakeEl };

test("renderInto falls back when a renderer throws, rejects or hangs", async () => {
  const view = { type: "boom", format: "f", text: "source text" };
  for (const [id, render] of [
    ["t.throw", () => { throw new Error("kaboom"); }],
    ["t.reject", async () => { throw new Error("async kaboom"); }],
  ]) {
    R.register({ id, type: "boom", formats: ["f"], render });
    const el = fakeEl();
    const out = await R.renderInto(el, view);
    assert.strictEqual(out.renderer, R.FALLBACK, id);
    assert.match(String(out.error), /kaboom/);
    assert.strictEqual(out.failed.id, id);
    assert.strictEqual(el.children[0].textContent, "source text");
    R.unregister(id);
  }
});

test("renderInto uses a newly registered renderer with no other changes", async () => {
  R.register({ id: "t.ok", type: "fresh", formats: ["f"], render: (el, v) => { el.appendChild({ textContent: "drew " + v.title }); return { copyText: () => "c" }; } });
  const el = fakeEl();
  const out = await R.renderInto(el, { type: "fresh", format: "f", title: "T" });
  assert.strictEqual(out.renderer.id, "t.ok");
  assert.strictEqual(el.children[0].textContent, "drew T");
  assert.strictEqual(out.handle.copyText(), "c");
  R.unregister("t.ok");
});

test("renderInto abandons a renderer that runs past the time limit", async () => {
  globalThis.ASGSafe = require("../dist/artifacts/safe.js");
  const saved = ASGSafe.LIMITS.renderMs;
  ASGSafe.LIMITS.renderMs = 30;
  ASGSafe.pre = (text) => ({ textContent: text });
  R.register({ id: "t.hang", type: "slow", formats: ["f"], render: () => new Promise(() => {}) });
  const el = fakeEl();
  const out = await R.renderInto(el, { type: "slow", format: "f", text: "src" });
  assert.strictEqual(out.renderer, R.FALLBACK);
  assert.match(String(out.error), /longer than/);
  assert.strictEqual(el.children[0].textContent, "src");
  ASGSafe.LIMITS.renderMs = saved;
  R.unregister("t.hang");
  delete globalThis.ASGSafe;
});
