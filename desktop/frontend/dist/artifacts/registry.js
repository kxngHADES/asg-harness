"use strict";
// Pluggable artifact renderer registry. Renderers register by artifact type
// and format; the inline container (container.js) asks the registry for one
// and never needs to know which renderers exist. The interface is documented
// in docs/artifact-renderers.md ("Writing a renderer").
//
//   ASGArtifactRegistry.register({
//     id: "diagram.mermaid",          // unique
//     type: "diagram",                // artifact type
//     formats: ["mermaid"],           // formats, or ["*"] for any format of the type
//     payload: 1,                     // envelope major version it understands
//     modes: ["inline", "sidepanel"], // presentations it supports (see route.js)
//     interactive: false,             // true if it is an interactive component
//     actions: ["expand", "sidepanel", "copy", "source", "export", "retry"],
//     exports: [{ format: "svg", label: "SVG image", ext: ".svg" }], // made in the browser
//     render(el, view, ctx) { … return { exportData(format), copyText(), destroy() } },
//   });
(function (root, factory) {
  const api = factory(root);
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGArtifactRegistry = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function (root) {
  const MODES = ["inline", "sidepanel", "attachment", "interactive"];
  const ACTIONS = ["expand", "sidepanel", "copy", "source", "export", "retry", "zoom"];
  const byKey = new Map(); // "type/format" or "type/*" -> renderer
  const byId = new Map();

  function check(r) {
    const bad = (m) => { throw new Error(`renderer ${r && r.id ? r.id : "?"}: ${m}`); };
    if (!r || typeof r !== "object") bad("must be an object");
    if (!r.id || typeof r.id !== "string") bad("id is required");
    if (!r.type || typeof r.type !== "string") bad("type is required");
    if (!Array.isArray(r.formats) || !r.formats.length) bad("formats must be a non-empty array");
    if (typeof r.render !== "function") bad("render must be a function");
    const out = {
      payload: 1, modes: ["inline", "sidepanel"], interactive: false, actions: ["expand", "sidepanel", "copy", "source", "export", "retry"], exports: [],
      ...r,
    };
    if (!Number.isInteger(out.payload) || out.payload < 1) bad("payload must be a major version number");
    for (const m of out.modes) if (!MODES.includes(m)) bad(`unknown mode ${m}`);
    for (const a of out.actions) if (!ACTIONS.includes(a)) bad(`unknown action ${a}`);
    for (const e of out.exports) if (!e || !e.format || !e.label) bad("each export needs format and label");
    return Object.freeze(out);
  }

  // register adds a renderer. A later registration for the same type/format
  // replaces the earlier one (so a plugin can override a built-in).
  function register(r) {
    const c = check(r);
    if (byId.has(c.id)) unregister(c.id);
    byId.set(c.id, c);
    for (const f of c.formats) byKey.set(`${c.type}/${f}`, c);
    return c;
  }

  function unregister(id) {
    const c = byId.get(id);
    if (!c) return;
    byId.delete(id);
    for (const [k, v] of [...byKey]) if (v === c) byKey.delete(k);
  }

  const major = (v) => parseInt(String(v || "1").split(".")[0], 10) || 1;

  // resolve picks the renderer for a view: exact type/format, then the
  // type's wildcard, then the source fallback. A renderer that does not
  // understand the envelope's major version is skipped.
  function resolve(type, format, schemaVersion) {
    const m = major(schemaVersion);
    for (const k of [`${type}/${format}`, `${type}/*`]) {
      const r = byKey.get(k);
      if (r && r.payload === m) return r;
    }
    return FALLBACK;
  }

  const list = () => [...byId.values()];

  // FALLBACK shows the content as text. It is used for formats without a
  // renderer (for example ones from a newer minor version) and whenever a
  // renderer fails.
  const FALLBACK = check({
    id: "source",
    type: "*",
    formats: ["*"],
    modes: ["inline", "sidepanel", "attachment"],
    actions: ["expand", "sidepanel", "copy", "export"],
    render(el, view) {
      const S = root.ASGSafe;
      const text = view.text || "";
      if (text) el.appendChild(S ? S.pre(text, "art-source") : Object.assign(document.createElement("pre"), { textContent: text }));
      else {
        const p = document.createElement("p");
        p.className = "art-note";
        p.textContent = view.media ? `${view.media.media_type || "File"} — use Export to save it.` : "There is no preview for this format. Use Export to save it.";
        el.appendChild(p);
      }
      return { copyText: () => text };
    },
  });

  // renderInto draws view into el with its renderer. A renderer that throws,
  // rejects or runs past the time limit is replaced by the fallback, so one
  // broken renderer never breaks the conversation. Resolves to
  // { renderer, handle, error }.
  async function renderInto(el, view, ctx = {}, renderer) {
    const r = renderer || resolve(view.type, view.format, view.schema_version);
    const limit = root.ASGSafe?.LIMITS?.renderMs || 8000;
    const clear = () => { if (el.replaceChildren) el.replaceChildren(); };
    try {
      clear();
      const out = r.render(el, view, ctx);
      const handle = out && typeof out.then === "function"
        ? await (root.ASGSafe ? root.ASGSafe.withTimeout(out, limit, "Rendering") : out)
        : out;
      return { renderer: r, handle: handle || {} };
    } catch (e) {
      if (r === FALLBACK) return { renderer: r, handle: {}, error: e };
      clear();
      const handle = FALLBACK.render(el, view, ctx) || {};
      return { renderer: FALLBACK, handle, error: e, failed: r };
    }
  }

  return { register, unregister, resolve, list, renderInto, FALLBACK, MODES, ACTIONS, _check: check };
});
