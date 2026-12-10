"use strict";
const test = require("node:test");
const assert = require("node:assert");
const S = require("../dist/artifacts/safe.js");

test("safeLink allows only web and mail links", () => {
  for (const u of ["https://example.com/a", "http://x.y/", "mailto:a@b.c"]) assert.ok(S.safeLink(u), u);
  for (const u of ["javascript:alert(1)", " JavaScript:alert(1)", "data:text/html,<b>", "file:///etc/passwd", "vbscript:x",
    "//evil.example", "asg://artifacts/x", "about:blank", "", null, "https://", "http:/x"]) assert.ok(!S.safeLink(u), String(u));
});

test("renderer CSP denies scripts and the network", () => {
  assert.match(S.RENDERER_CSP, /default-src 'none'/);
  assert.doesNotMatch(S.RENDERER_CSP, /script-src|unsafe-eval|https?:/);
});

test("esc escapes markup", () => {
  assert.strictEqual(S.esc(`<img src=x onerror="a">&'`), "&lt;img src=x onerror=&quot;a&quot;&gt;&amp;&#39;");
});

test("withTimeout stops slow renderers", async () => {
  await assert.rejects(S.withTimeout(new Promise(() => {}), 20, "Diagram"), /Diagram took longer/);
  assert.strictEqual(await S.withTimeout(Promise.resolve(3), 1000), 3);
});

test("svgDataURL encodes unicode", () => {
  const u = S.svgDataURL("<svg><text>é</text></svg>");
  assert.ok(u.startsWith("data:image/svg+xml;base64,"));
  assert.strictEqual(Buffer.from(u.split(",")[1], "base64").toString("utf8"), "<svg><text>é</text></svg>");
});
