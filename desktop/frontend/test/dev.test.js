"use strict";
const test = require("node:test");
const assert = require("node:assert");
globalThis.ASGJson = require("../dist/artifacts/jsonl.js");
const D = require("../dist/artifacts/renderers/dev.js");

test("parseDiff reads files, hunks, line numbers and counts", () => {
  const diff = [
    "diff --git a/a.go b/a.go", "index 1..2 100644", "--- a/a.go", "+++ b/a.go",
    "@@ -1,3 +1,4 @@ func main", " package a", "-var x = 1", "+var x = 2", "+var y = 3", " // end",
    "diff --git a/b.txt b/b.txt", "new file mode 100644", "--- /dev/null", "+++ b/b.txt", "@@ -0,0 +1 @@", "+hello", "\\ No newline at end of file", "",
  ].join("\n");
  const f = D.parseDiff(diff);
  assert.strictEqual(f.length, 2);
  assert.deepStrictEqual([f[0].name, f[0].add, f[0].del], ["a.go", 2, 1]);
  const l = f[0].hunks[0].lines;
  assert.deepStrictEqual(l.map((x) => [x.t, x.o, x.n]), [["ctx", 1, 1], ["del", 2, undefined], ["add", undefined, 2], ["add", undefined, 3], ["ctx", 3, 4]]);
  assert.strictEqual(f[0].hunks[0].ctx, "func main");
  assert.deepStrictEqual([f[1].name, f[1].add], ["b.txt", 1]);
  assert.strictEqual(f[1].hunks[0].lines[1].t, "note");
  // A bare diff without git headers
  assert.strictEqual(D.parseDiff("--- x\n+++ y\n@@ -1 +1 @@\n-a\n+b\n")[0].name, "y");
});

test("ANSI colours become segments and other escapes are dropped", () => {
  const s = D.ansi("\x1b[1;31mFAIL\x1b[0m done \x1b[2K\x1b]0;title\x07ok");
  assert.deepStrictEqual(s, [{ text: "FAIL", fg: "red", bold: true }, { text: " done ", fg: "", bold: false }, { text: "ok", fg: "", bold: false }]);
  assert.strictEqual(D.stripAnsi("\x1b[32mgreen\x1b[0m"), "green");
});

test("log levels", () => {
  assert.strictEqual(D.logLevel("2026 ERROR db down"), "error");
  assert.strictEqual(D.logLevel("--- FAIL: TestX"), "error");
  assert.strictEqual(D.logLevel("warning: deprecated"), "warn");
  assert.strictEqual(D.logLevel("ok  pkg 0.1s"), "ok");
  assert.strictEqual(D.logLevel("plain line"), "");
});

test("git lanes follow branches and merges", () => {
  const rows = D.gitLanes([
    { id: "m", parents: ["c1", "b1"] },
    { id: "b1", parents: ["c0"] },
    { id: "c1", parents: ["c0"] },
    { id: "c0", parents: [] },
  ]);
  assert.deepStrictEqual(rows.map((r) => r.lane), [0, 1, 0, 0]);
  assert.deepStrictEqual(rows[0].parents, [0, 1]);
  assert.deepStrictEqual(rows[3].lanesAfter, []);
});

test("database schema becomes a Mermaid ER diagram with relations", () => {
  const src = D.erMermaid({ tables: [{ name: "users", columns: [{ name: "id", type: "int", pk: true }] }, { name: "order items", columns: [{ name: "user_id", type: "int", fk: "users.id" }] }] });
  assert.match(src, /^erDiagram/);
  assert.match(src, /int id PK/);
  assert.match(src, /order_items \{/);
  assert.match(src, /users \|\|--o\{ order_items : "user_id"/);
});

test("test summary and coverage rows", () => {
  assert.deepStrictEqual(D.testSummary({ tests: [{ status: "passed" }, { status: "FAILED" }, { status: "skipped" }] }), { passed: 1, failed: 1, skipped: 1, error: 0, total: 3, duration_ms: undefined });
  const c = D.coverageRows({ files: [{ path: "a", covered: 8, total: 10 }, { path: "b", percent: 50 }] });
  assert.deepStrictEqual(c.rows.map((r) => [r.path, r.pct]), [["b", 50], ["a", 80]]);
  assert.strictEqual(c.total, 80); // from covered/total where known
});
