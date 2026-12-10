"use strict";
const test = require("node:test");
const assert = require("node:assert");
const C = require("../dist/artifacts/container.js");
const R = require("../dist/artifacts/registry.js");

const full = R._check({ id: "t.full", type: "x", formats: ["f"], render() {}, actions: ["expand", "sidepanel", "copy", "source", "export", "retry", "zoom"], exports: [{ format: "png", label: "PNG" }] });
const ctx = { openPanel() {}, exportArtifact() {} };
const view = { text: "src", exports: [{ format: "native", label: "Original" }, { format: "png", label: "Server PNG" }] };

test("actions are shown only when the renderer declares them and the host supports them", () => {
  const a = C.actionsFor(full, view, { copyText() {}, zoom() {} }, ctx, "inline");
  assert.deepStrictEqual([a.expand, a.sidepanel, a.copy, a.source, a.export, a.zoom], [true, true, true, true, true, true]);

  const minimal = R._check({ id: "t.min", type: "x", formats: ["f"], render() {}, actions: ["copy"], modes: ["inline"] });
  const b = C.actionsFor(minimal, { text: "" }, {}, ctx, "inline");
  assert.deepStrictEqual([b.expand, b.sidepanel, b.copy, b.source, b.export, b.zoom], [false, false, false, false, false, false]);

  const noHost = C.actionsFor(full, view, {}, {}, "inline");
  assert.strictEqual(noHost.sidepanel, false, "no openPanel in ctx");
  assert.strictEqual(noHost.export, false, "no exportArtifact in ctx");
  assert.strictEqual(noHost.zoom, false, "renderer handle has no zoom");

  const inPanel = C.actionsFor(full, view, {}, ctx, "sidepanel");
  assert.strictEqual(inPanel.expand, false);
  assert.strictEqual(inPanel.sidepanel, false);
});

test("exports merge server and renderer formats without duplicates", () => {
  const e = C.exportsFor(full, view);
  assert.deepStrictEqual(e.map((x) => [x.format, x.client]), [["native", false], ["png", false]]);
  const e2 = C.exportsFor(full, { exports: [] });
  assert.deepStrictEqual(e2.map((x) => [x.format, x.client]), [["png", true]]);
});

test("subtitle names the type, format and revision", () => {
  assert.strictEqual(C.subtitle({ type: "diagram", format: "mermaid", revision: 3 }, {}), "Diagram · mermaid · revision 3");
  assert.strictEqual(C.subtitle({}, { type: "table", format: "csv", revision: 1 }), "Table · csv");
  assert.strictEqual(C.subtitle({}, {}), "Artifact");
});

test("toolbar handlers are wired before mount returns", () => {
  // Regression: the click and key handlers once sat after `return sec;`
  // and never ran, so no toolbar button worked.
  const src = require("node:fs").readFileSync(require("node:path").join(__dirname, "../dist/artifacts/container.js"), "utf8");
  const mount = src.slice(src.indexOf("function mount("), src.indexOf("// One listener closes"));
  assert.ok(mount.indexOf("wire();") > 0 && mount.indexOf("wire();") < mount.indexOf("return sec"), "wire() must run before the first return");
  const tail = mount.slice(mount.lastIndexOf("return sec"));
  for (const m of tail.matchAll(/^    (\S.*addEventListener)/gm)) assert.fail(`listener outside a function after return: ${m[1]}`);
});
