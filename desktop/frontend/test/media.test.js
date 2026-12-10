"use strict";
const test = require("node:test");
const assert = require("node:assert");
const M = require("../dist/artifacts/renderers/media.js");

test("sizes read plainly", () => {
  assert.strictEqual(M.size(512), "512 B");
  assert.strictEqual(M.size(1536), "1.5 KB");
  assert.strictEqual(M.size(60 * 1024 * 1024), "60 MB");
});

test("the reason a file is not previewed", () => {
  assert.match(M.whyNoPreview({ stored: false, media_type: "image/png" }, 100), /not held in artifact storage/);
  assert.match(M.whyNoPreview({ stored: true, size_bytes: 200, media_type: "video/mp4" }, 100), /over the 100 B preview limit/);
  assert.match(M.whyNoPreview({ stored: true, media_type: "image/tiff" }, 100), /no safe preview for image\/tiff/);
});

test("companion artifact ids are checked before use", () => {
  assert.strictEqual(M.metaID({ metadata: { captions_id: "art_01H" } }, "captions_id"), "art_01H");
  assert.strictEqual(M.metaID({ metadata: { captions_id: "../x" } }, "captions_id"), "");
  assert.strictEqual(M.metaID({ metadata: { captions_id: 5 } }, "captions_id"), "");
  assert.strictEqual(M.metaID({}, "captions_id"), "");
});
