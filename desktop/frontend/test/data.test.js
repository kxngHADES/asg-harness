"use strict";
const test = require("node:test");
const assert = require("node:assert");
const J = require("../dist/artifacts/jsonl.js");
globalThis.ASGJson = J;
const T = require("../dist/artifacts/renderers/table.js");
const D = require("../dist/artifacts/renderers/data.js");
const C = require("../dist/artifacts/chartcore.js");

test("lossless JSON keeps numbers and key order exactly", () => {
  const v = J.parse('{"b": 12345678901234567890, "a": 0.10, "s": "x\\"y", "n": null, "l": [1e3, -0, true]}');
  assert.deepStrictEqual(J.keys(v), ["b", "a", "s", "n", "l"]);
  assert.strictEqual(J.text(J.get(v, "b")), "12345678901234567890");
  assert.strictEqual(J.text(J.get(v, "a")), "0.10");
  assert.strictEqual(J.get(v, "s"), 'x"y');
  assert.strictEqual(J.stringify(v), '{"b":12345678901234567890,"a":0.10,"s":"x\\"y","n":null,"l":[1e3,-0,true]}');
  for (const bad of ["{", "[1,]", '{"a" 1}', "01", "nul", "[1] x", '"open']) assert.throws(() => J.parse(bad), SyntaxError, bad);
  assert.throws(() => J.parse("[".repeat(600) + "]".repeat(600)), /deeply/);
});

test("table model from JSON keeps exact cell text and finds numeric columns", () => {
  const m = T.model({ format: "json", text: '{"columns":["name",{"name":"qty"},"price"],"rows":[["a",3,0.10],["b",12345678901234567890,null],["c",-2,"n/a"]]}' });
  assert.deepStrictEqual(m.columns.map((c) => [c.name, c.numeric]), [["name", false], ["qty", true], ["price", false]]);
  assert.deepStrictEqual(m.rows[1], ["b", "12345678901234567890", ""]);
  assert.strictEqual(m.rows[0][2], "0.10");
});

test("table model from CSV/Markdown data pads short rows", () => {
  const m = T.model({ format: "csv", data: { columns: ["a", "b"], rows: [["1"], ["2", "x"]] } });
  assert.deepStrictEqual(m.rows, [["1", ""], ["2", "x"]]);
  assert.strictEqual(m.columns[0].numeric, true);
});

test("sorting is numeric for numeric columns, stable, and keeps empties last", () => {
  const rows = [["10"], ["9"], [""], ["100"], ["9"]];
  assert.deepStrictEqual(T.sortRows(rows, 0, "asc", true).map((r) => r[0]), ["9", "9", "10", "100", ""]);
  assert.deepStrictEqual(T.sortRows(rows, 0, "desc", true).map((r) => r[0]), ["100", "10", "9", "9", ""]);
  assert.deepStrictEqual(T.sortRows([["b"], ["a10"], ["a9"]], 0, "asc", false).map((r) => r[0]), ["a9", "a10", "b"]);
});

test("filter and pages keep large tables to one page of rows", () => {
  const rows = Array.from({ length: 100000 }, (_, i) => [String(i), i % 2 ? "odd" : "even"]);
  const f = T.filterRows(rows, "ODD");
  assert.strictEqual(f.length, 50000);
  const p = T.pageOf(f, 3, 100);
  assert.strictEqual(p.rows.length, 100);
  assert.deepStrictEqual([p.from, p.to, p.pages], [301, 400, 500]);
  assert.strictEqual(T.pageOf([], 5, 100).page, 0);
  assert.strictEqual(T.pageOf(rows, 99999, 100).page, 999);
});

test("CSV output quotes what needs quoting", () => {
  assert.strictEqual(T.toCSV([{ name: "a,b" }, { name: "c" }], [['x"y', "1\n2"]]), '"a,b",c\n"x""y","1\n2"\n');
});

test("data tree counts and lists children", () => {
  const v = J.parse('{"a":[1,2,{"b":null}],"c":"x"}');
  assert.strictEqual(D.countNodes(v), 7);
  assert.deepStrictEqual(D.entries(v).map((e) => e[0]), ["a", "c"]);
  assert.strictEqual(D.kind(J.get(v, "a")[0]), "number");
});

const bar = { mark: "bar", data: { values: [{ k: "A", v: 3 }, { k: "B", v: 7 }, { k: "<script>", v: 1 }] }, encoding: { x: { field: "k", type: "nominal" }, y: { field: "v", type: "quantitative" } } };

test("bar chart: one rect per row, escaped labels, tooltip data", () => {
  const out = C.build(bar, 500);
  assert.strictEqual((out.svg.match(/<rect [^>]*data-i=/g) || []).length, 3);
  assert.doesNotMatch(out.svg, /<script>/);
  assert.match(out.svg, /&lt;script&gt;/);
  assert.strictEqual(out.marks.length, 3);
  assert.deepStrictEqual(C.tooltipFields(bar, out.marks[1].datum), [["k", "B"], ["v", 7]]);
});

test("stacked bars, lines with series, scatter, area and pie all draw", () => {
  const vals = [{ m: "Jan", s: "x", v: 1 }, { m: "Jan", s: "y", v: 2 }, { m: "Feb", s: "x", v: 3 }, { m: "Feb", s: "y", v: 4 }];
  const stacked = C.build({ mark: "bar", data: { values: vals }, encoding: { x: { field: "m", type: "ordinal" }, y: { field: "v", type: "quantitative" }, color: { field: "s", type: "nominal" } } }, 600);
  assert.strictEqual(stacked.marks.length, 4);
  assert.deepStrictEqual(stacked.legend, ["x", "y"]);
  const line = C.build({ mark: { type: "line", point: true }, data: { values: vals }, encoding: { x: { field: "m", type: "ordinal" }, y: { field: "v", type: "quantitative" }, color: { field: "s" } } }, 600);
  assert.strictEqual((line.svg.match(/<path /g) || []).length, 2);
  const scatter = C.build({ mark: "point", data: { values: [{ a: 1, b: 2 }, { a: 3, b: 5 }] }, encoding: { x: { field: "a", type: "quantitative" }, y: { field: "b", type: "quantitative" } } }, 400);
  assert.strictEqual(scatter.marks.length, 2);
  const area = C.build({ mark: "area", data: { values: [{ t: "2026-01-01", v: 1 }, { t: "2026-02-01", v: 3 }] }, encoding: { x: { field: "t", type: "temporal" }, y: { field: "v", type: "quantitative" } } }, 400);
  assert.match(area.svg, /fill-opacity="0.55"/);
  const pie = C.build({ mark: { type: "arc", innerRadius: 40 }, data: { values: [{ c: "a", n: 1 }, { c: "b", n: 3 }] }, encoding: { theta: { field: "n", type: "quantitative" }, color: { field: "c", type: "nominal" } } }, 500);
  assert.strictEqual(pie.marks.length, 2);
  const horiz = C.build({ mark: "bar", data: { values: [{ k: "a", v: 2 }] }, encoding: { y: { field: "k", type: "nominal" }, x: { field: "v", type: "quantitative" } } }, 400);
  assert.strictEqual(horiz.marks.length, 1);
});

test("aggregates group rows", () => {
  const out = C.build({ mark: "bar", data: { values: [{ k: "a", v: 1 }, { k: "a", v: 2 }, { k: "b", v: 5 }] }, encoding: { x: { field: "k", type: "nominal" }, y: { field: "v", aggregate: "sum", type: "quantitative" } } }, 400);
  assert.strictEqual(out.marks.length, 2);
  assert.strictEqual(out.marks[0].datum["sum of v"], 3);
  assert.strictEqual(C.aggregate("median", [3, 1, 2, 10]), 2.5);
  assert.strictEqual(C.aggregate("count", ["a", "b"]), 2);
});

test("charts resize to the container width", () => {
  assert.strictEqual(C.build(bar, 300).width, 300);
  assert.strictEqual(C.build(bar, 900).width, 900);
  assert.strictEqual(C.build({ ...bar, width: 400 }, 900).width, 400);
});

test("unsupported specs raise a clear error", () => {
  for (const [spec, re] of [
    [{ layer: [] }, /layer/],
    [{ mark: "bar", data: { url: "https://x/data.csv" }, encoding: {} }, /URL/],
    [{ mark: "geoshape", data: { values: [] } }, /not supported/],
    [{ mark: "bar", data: { values: Array(6000).fill({ a: 1 }) }, encoding: { x: { field: "a" }, y: { field: "a", type: "quantitative" } } }, /limit/],
    [{ mark: "bar", data: { values: [] }, transform: [] }, /transform/],
    [[], /object/],
  ]) assert.throws(() => C.build(spec, 400), re);
});

test("nice ticks", () => {
  assert.deepStrictEqual(C.nice(0, 97).ticks, [0, 20, 40, 60, 80, 100]);
  assert.deepStrictEqual(C.nice(5, 5).ticks.length > 1, true);
});

test("time axes tick on whole days without repeats", () => {
  const out = C.build({ mark: "line", data: { values: [{ t: "2026-12-01", v: 1 }, { t: "2026-12-04", v: 2 }] }, encoding: { x: { field: "t", type: "temporal" }, y: { field: "v", type: "quantitative" } } }, 600);
  const labels = [...out.svg.matchAll(/>(2026-12-\d\d)</g)].map((m) => m[1]);
  assert.deepStrictEqual(labels, ["2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04"]);
});
