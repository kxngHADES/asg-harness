"use strict";
const test = require("node:test");
const assert = require("node:assert");
const fs = require("node:fs");
const path = require("node:path");
const Z = require("../dist/artifacts/panzoom.js");
const V = require("../dist/artifacts/svgutil.js");

test("zoomAt keeps the pointer still and clamps the scale", () => {
  const s = Z.zoomAt({ scale: 1, x: 0, y: 0 }, 2, 100, 50);
  assert.deepStrictEqual(s, { scale: 2, x: -100, y: -50 });
  // the content point under (100, 50) is still (100, 50)
  assert.strictEqual((100 - s.x) / s.scale, 100);
  assert.strictEqual(Z.zoomAt({ scale: 7, x: 0, y: 0 }, 4, 0, 0).scale, Z.MAX);
  assert.strictEqual(Z.zoomAt({ scale: 0.2, x: 0, y: 0 }, 0.01, 0, 0).scale, Z.MIN);
});

test("fit never enlarges and centres narrow pictures", () => {
  assert.deepStrictEqual(Z.fit(2000, 1000, 500), { scale: 0.25, x: 0, y: 0 });
  assert.deepStrictEqual(Z.fit(200, 100, 600), { scale: 1, x: 200, y: 0 });
});

test("size fixes the root svg's width and height from the viewBox", () => {
  const mermaidLike = `<svg id="x" width="100%" style="max-width: 640px;" viewBox="-8 -8 640.5 312" role="graphics-document"><g/></svg>`;
  const out = V.size(mermaidLike);
  assert.strictEqual(out.w, 641);
  assert.strictEqual(out.h, 312);
  assert.match(out.svg, /^<svg width="641" height="312" xmlns="http:\/\/www.w3.org\/2000\/svg" id="x"/);
  assert.doesNotMatch(out.svg, /max-width|100%/);
  assert.match(out.svg, /<g\/><\/svg>$/);
  assert.deepStrictEqual([V.size(`<svg width="30" height="20"></svg>`).w, V.size(`<svg width="30" height="20"></svg>`).h], [30, 20]);
  assert.deepStrictEqual([V.size("not svg").w, V.size("not svg").h], [800, 400]);
});

test("an example exists for every initial diagram type", () => {
  const dir = path.join(__dirname, "..", "..", "..", "internal", "artifacts", "testdata", "diagrams");
  const first = (f) => fs.readFileSync(path.join(dir, f), "utf8").trim().split(/\s+/)[0];
  const kinds = fs.readdirSync(dir).filter((f) => f.endsWith(".mmd")).map(first).sort();
  assert.deepStrictEqual(kinds, ["classDiagram", "erDiagram", "flowchart", "gantt", "journey", "mindmap", "sequenceDiagram", "stateDiagram-v2"]);
});
