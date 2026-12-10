"use strict";
// Routing: where an artifact is shown. The artifact's `display` is a hint;
// the renderer's capabilities and the content decide. The result is one of
//   inline       render in the chat
//   interactive  render in the chat with the renderer's interactive features
//   sidepanel    a compact card in the chat that opens the side panel
//   attachment   a file card (export it, or preview it if that is possible)
// The decision uses only the artifact's view, so a reopened conversation
// routes exactly like the live one.
(function (root, factory) {
  const api = factory(root);
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGRoute = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function () {
  const MODES = ["inline", "interactive", "sidepanel", "attachment"];

  // Past these sizes an inline preview would swamp the chat, so the artifact
  // opens in the side panel instead (the user can still show it in place).
  const BIG = {
    chars: 60000,       // any text payload
    documentLines: 200, // documents
    sourceLines: 400,   // code/source
    diagramChars: 6000, // diagram source
  };

  const lines = (s) => { let n = 1; for (let i = 0; i < s.length; i++) if (s.charCodeAt(i) === 10) n++; return n; };

  // tooBig reports why a view is too large to show inline, or "".
  function tooBig(view) {
    const t = typeof view.text === "string" ? view.text : "";
    const kind = `${view.type}/${view.format}`;
    if (view.type === "document" && view.format !== "html" && (t.length > 20000 || lines(t) > BIG.documentLines)) return "This document is long";
    if (kind === "code/source" && lines(t) > BIG.sourceLines) return "This file is long";
    if (view.type === "diagram" && t.length > BIG.diagramChars) return "This diagram is large";
    if (t.length > BIG.chars) return "This artifact is large";
    return "";
  }

  // decide returns { mode, reason, requested }. renderer is what the
  // registry resolved (its id is "source" for the fallback).
  function decide(view, renderer, opts = {}) {
    const requested = MODES.includes(view.display) ? view.display : "inline";
    const unknown = view.display && !MODES.includes(view.display);
    const r = renderer || { id: "source", modes: ["inline", "sidepanel"], interactive: false };
    const canPanel = (r.modes || []).includes("sidepanel") && opts.panel !== false;
    const fallback = r.id === "source";
    const media = view.media;
    const out = (mode, reason = "") => ({ mode, reason: reason || (unknown ? `Display "${view.display}" is not supported, so it is shown inline.` : ""), requested });

    // Files with no safe preview are attachments whatever was asked.
    if (media && !media.previewable) return out("attachment", "There is no preview for this file.");
    if (fallback && !view.text) return out("attachment", "There is no viewer for this format.");
    if (requested === "attachment") return out("attachment");
    if (requested === "sidepanel") return canPanel ? out("sidepanel") : out("inline", "This view cannot open in the side panel, so it is shown here.");
    if (requested === "interactive") {
      if (!r.interactive) return out("inline", "This view has no interactive mode, so a preview is shown.");
      return out("interactive");
    }
    // HTML pages keep opening in the side panel, as before.
    if (view.type === "document" && view.format === "html" && canPanel) return out("sidepanel", "Web pages open in the side panel.");
    const big = tooBig(view);
    if (big && canPanel) return out("sidepanel", `${big}, so it opens in the side panel.`);
    return out("inline");
  }

  return { decide, tooBig, MODES, BIG };
});
