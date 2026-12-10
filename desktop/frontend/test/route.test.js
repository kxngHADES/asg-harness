"use strict";
const test = require("node:test");
const assert = require("node:assert");
const R = require("../dist/artifacts/route.js");

const rich = { id: "x", modes: ["inline", "sidepanel"], interactive: false };
const live = { id: "chart", modes: ["inline", "sidepanel"], interactive: true };
const inlineOnly = { id: "y", modes: ["inline"], interactive: false };
const fallback = { id: "source", modes: ["inline", "sidepanel"], interactive: false };

test("the display hint is followed when the renderer can", () => {
  assert.strictEqual(R.decide({ display: "sidepanel", text: "x" }, rich).mode, "sidepanel");
  assert.strictEqual(R.decide({ display: "attachment", text: "x" }, rich).mode, "attachment");
  assert.strictEqual(R.decide({ display: "interactive", text: "x" }, live).mode, "interactive");
  assert.strictEqual(R.decide({ text: "x" }, rich).mode, "inline");
});

test("capabilities and safe defaults win over the hint", () => {
  const a = R.decide({ display: "interactive", text: "x" }, rich);
  assert.deepStrictEqual([a.mode, /no interactive mode/.test(a.reason)], ["inline", true]);
  assert.strictEqual(R.decide({ display: "sidepanel", text: "x" }, inlineOnly).mode, "inline");
  assert.strictEqual(R.decide({ display: "sidepanel", text: "x" }, rich, { panel: false }).mode, "inline");
  const u = R.decide({ display: "fullscreen", text: "x" }, rich);
  assert.deepStrictEqual([u.mode, /not supported/.test(u.reason)], ["inline", true]);
});

test("files without a preview and formats without a viewer are attachments", () => {
  assert.strictEqual(R.decide({ display: "inline", media: { previewable: false } }, rich).mode, "attachment");
  assert.strictEqual(R.decide({ media: { previewable: true }, type: "media" }, fallback).mode, "attachment");
  assert.strictEqual(R.decide({ text: "raw", type: "odd" }, fallback).mode, "inline");
});

test("large content and HTML pages go to the side panel", () => {
  assert.strictEqual(R.decide({ type: "document", format: "html", frame: "<p>", text: "<p>" }, rich).mode, "sidepanel");
  assert.strictEqual(R.decide({ type: "document", format: "markdown", text: "a\n".repeat(300) }, rich).mode, "sidepanel");
  assert.strictEqual(R.decide({ type: "code", format: "source", text: "x\n".repeat(500) }, rich).mode, "sidepanel");
  assert.strictEqual(R.decide({ type: "code", format: "source", text: "x\n".repeat(50) }, rich).mode, "inline");
  assert.strictEqual(R.decide({ type: "diagram", format: "mermaid", text: "x".repeat(7000) }, rich).mode, "sidepanel");
  // Too big but no side panel: still inline.
  assert.strictEqual(R.decide({ type: "document", format: "text", text: "a\n".repeat(300) }, inlineOnly).mode, "inline");
});
