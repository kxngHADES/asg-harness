"use strict";
// Artifact references in the transcript. A tool item carries `refs` (from
// artifacts.RefsFromResult, derived from the saved tool result), so
// references survive reloads and older chats simply have none.
//
// The transcript is re-rendered with innerHTML on every event, so artifacts
// are drawn into placeholder slots and the built nodes are cached and moved
// back in after each render: a diagram keeps its zoom, a table its page.
(function (root, factory) {
  const api = factory(root);
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGArtifactRefs = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function (root) {
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

  // plan walks transcript items and returns, per tool item index, the refs
  // to draw after it. An artifact referenced more than once (created, then
  // updated) is drawn in full only at its latest reference; earlier ones
  // become a short "updated later" line, since the store keeps only the
  // current revision.
  function plan(items) {
    const last = new Map();
    (items || []).forEach((it, i) => {
      for (const r of it?.tool?.refs || []) if (r && r.id) last.set(r.id, i);
    });
    const out = new Map();
    (items || []).forEach((it, i) => {
      const refs = (it?.tool?.refs || []).filter((r) => r && r.id);
      if (!refs.length) return;
      const seen = new Set();
      out.set(i, refs.filter((r) => !seen.has(r.id) && seen.add(r.id)).map((r) => ({ ref: r, latest: last.get(r.id) === i })));
    });
    return out;
  }

  const key = (sid, ref) => `${sid}|${ref.id}`;

  function slotHTML(sid, entry) {
    const r = entry.ref;
    if (!entry.latest) {
      return `<div class="artifact-later" data-art-jump="${esc(r.id)}">${esc(r.title || "Artifact")} <span>was updated later in this chat</span></div>`;
    }
    return `<div class="artifact-slot" data-sid="${esc(sid)}" data-art-id="${esc(r.id)}" data-rev="${Number(r.revision) || 0}" data-ref="${esc(JSON.stringify(r))}"></div>`;
  }

  // Cache of built artifact nodes, keyed by session and artifact id.
  const nodes = new Map();
  const views = new Map();

  // resolve loads a view; a newer revision than the cached one reloads it.
  async function resolve(sid, ref, load) {
    const k = key(sid, ref);
    const c = views.get(k);
    if (c && (c.revision || 0) >= (ref.revision || 0) && c.state !== "error") return c;
    let v;
    try { v = await load(sid, ref.id); } catch (e) { v = { id: ref.id, state: "error", message: String(e?.message || e) }; }
    if (!v || typeof v !== "object") v = { id: ref.id, state: "error", message: "No response" };
    views.set(k, v);
    return v;
  }

  function forget(sid, id) {
    for (const m of [nodes, views]) for (const k of [...m.keys()]) if (k.startsWith(sid + "|") && (!id || k === `${sid}|${id}`)) m.delete(k);
  }

  // fallbackCard shows what is known about a reference without a renderer:
  // the missing/deleted/error state, or a plain card if no container loaded.
  function fallbackCard(ref, v) {
    const el = document.createElement("div");
    el.className = "artifact-fallback";
    el.setAttribute("role", "note");
    const msg = v?.state === "ok" ? `${ref.type || v.type}/${ref.format || v.format}` : v?.message || "This artifact can't be shown.";
    el.innerHTML = `<b>${esc(v?.title || ref.title || "Artifact")}</b><span>${esc(msg)}</span>`;
    return el;
  }

  // hydrate fills every empty slot under el. load(sid, id) returns a view;
  // mount(slot, ref, view, sid) builds the node (the inline container).
  function hydrate(el, { load, mount }) {
    for (const slot of el.querySelectorAll(".artifact-slot")) {
      if (slot.firstChild) continue;
      let ref;
      try { ref = JSON.parse(slot.dataset.ref); } catch { continue; }
      const sid = slot.dataset.sid;
      const k = key(sid, ref);
      const cached = nodes.get(k);
      if (cached && cached.rev >= (ref.revision || 0)) { slot.appendChild(cached.node); continue; }
      const holder = document.createElement("div");
      holder.className = "artifact-holder";
      nodes.set(k, { node: holder, rev: ref.revision || 0 });
      slot.appendChild(holder);
      resolve(sid, ref, load).then((v) => {
        try {
          if (mount) mount(holder, ref, v, sid);
          else holder.replaceChildren(fallbackCard(ref, v));
        } catch (e) {
          holder.replaceChildren(fallbackCard(ref, { ...v, state: "error", message: "This artifact could not be shown: " + (e?.message || e) }));
        }
      });
    }
  }

  return { plan, slotHTML, resolve, hydrate, forget, fallbackCard, _nodes: nodes, _views: views };
});
