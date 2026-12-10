"use strict";
// Media and document renderers: images, audio, video, PDFs, and Markdown,
// text and HTML documents. Files are loaded from the app's own artifact
// file route (served with a sandbox CSP and nosniff), never from the
// original location, and only when the Go side marked them previewable
// (a known type, held in storage, under the size limit). Nothing plays by
// itself and only metadata is preloaded, so large files never hold up the
// chat. Downloads stay on the Export menu.
(function (root, factory) {
  const api = factory(root);
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGMedia = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function (root) {
  const h = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text !== undefined) e.textContent = text; return e; };

  function size(n) {
    n = Number(n) || 0;
    if (n < 1024) return `${n} B`;
    const u = ["KB", "MB", "GB"];
    let i = -1;
    do { n /= 1024; i++; } while (n >= 1024 && i < u.length - 1);
    return `${n.toFixed(n < 10 ? 1 : 0)} ${u[i]}`;
  }

  // whyNoPreview explains, in plain words, why a file is not shown inline.
  function whyNoPreview(m, maxBytes) {
    if (!m) return "There is no file to preview.";
    if (!m.stored) return "The file is not held in artifact storage, so it is not loaded.";
    if (m.size_bytes && maxBytes && m.size_bytes > maxBytes) return `The file is ${size(m.size_bytes)}, over the ${size(maxBytes)} preview limit.`;
    return `There is no safe preview for ${m.media_type || "this type"}.`;
  }

  // meta reads a metadata field that names another artifact (captions or a
  // transcript), accepting only artifact-id-like values.
  function metaID(view, key) {
    const v = view.metadata && view.metadata[key];
    return typeof v === "string" && /^[A-Za-z0-9_-]{1,80}$/.test(v) ? v : "";
  }

  async function companionText(ctx, id) {
    if (!id || !ctx.view) return null;
    const v = await ctx.view(id);
    return v && v.state === "ok" && typeof v.text === "string" ? v.text : null;
  }

  function fileCard(el, view, ctx) {
    const m = view.media || {};
    const c = h("div", "art-file");
    c.append(h("b", "", m.media_type || "File"), h("span", "art-muted", [m.size_bytes ? size(m.size_bytes) : "", whyNoPreview(m, root.ASGSafe.LIMITS.mediaBytes)].filter(Boolean).join(" · ")), h("span", "art-muted", "Use Export to save the file."));
    el.appendChild(c);
    return {};
  }

  function renderImage(el, view, ctx) {
    const src = ctx.fileURL(view.id);
    const alt = view.metadata?.alt || view.title || "Image";
    const btn = h("button", "art-thumb");
    btn.type = "button";
    btn.setAttribute("aria-label", `Expand image: ${alt}`);
    const img = h("img");
    img.alt = String(alt);
    img.loading = "lazy";
    img.decoding = "async";
    img.referrerPolicy = "no-referrer";
    img.src = src;
    btn.appendChild(img);
    el.appendChild(btn);
    let dlg = null;
    const open = () => {
      dlg = h("dialog", "art-lightbox");
      dlg.setAttribute("aria-label", String(alt));
      const big = h("img");
      big.alt = String(alt);
      big.src = src;
      const close = h("button", "art-btn art-lightbox-close", "Close");
      close.type = "button";
      close.addEventListener("click", () => dlg.close());
      dlg.append(close, big);
      dlg.addEventListener("click", (e) => { if (e.target === dlg) dlg.close(); });
      dlg.addEventListener("close", () => { dlg.remove(); dlg = null; btn.focus(); });
      document.body.appendChild(dlg);
      dlg.showModal();
      close.focus();
    };
    btn.addEventListener("click", open);
    img.addEventListener("error", () => { btn.replaceWith(h("p", "art-note", "The image could not be loaded.")); });
    return { destroy: () => dlg && dlg.close(), expand: open };
  }

  function renderPlayer(el, view, ctx, kind) {
    const m = view.media;
    const p = h(kind, "art-player");
    p.controls = true;
    p.preload = "metadata";
    p.autoplay = false;
    p.setAttribute("aria-label", view.title || (kind === "audio" ? "Audio" : "Video"));
    if (kind === "video") {
      p.playsInline = true;
      const poster = metaID(view, "poster_id");
      if (poster) p.poster = ctx.fileURL(poster);
    }
    const src = h("source");
    src.src = ctx.fileURL(view.id);
    src.type = m.media_type;
    p.appendChild(src);
    p.appendChild(document.createTextNode("This player is not supported here. Use Export to save the file."));
    el.appendChild(p);
    const urls = [];
    let gone = false;
    (async () => {
      const cap = await companionText(ctx, metaID(view, "captions_id")).catch(() => null);
      if (gone || !cap) return;
      if (!/^﻿?WEBVTT/.test(cap)) return;
      const u = URL.createObjectURL(new Blob([cap], { type: "text/vtt" }));
      urls.push(u);
      const t = h("track");
      t.kind = "captions";
      t.label = view.metadata?.captions_label || "Captions";
      t.srclang = typeof view.metadata?.language === "string" ? view.metadata.language.slice(0, 12) : "en";
      t.src = u;
      t.default = true;
      p.appendChild(t);
    })();
    (async () => {
      let tr = typeof view.metadata?.transcript === "string" ? view.metadata.transcript : null;
      if (tr === null) tr = await companionText(ctx, metaID(view, "transcript_id")).catch(() => null);
      if (gone || !tr) return;
      const d = h("details", "art-transcript");
      d.appendChild(h("summary", "", "Transcript"));
      d.appendChild(root.ASGSafe.pre(tr.slice(0, root.ASGSafe.LIMITS.textChars), "art-source"));
      el.appendChild(d);
    })();
    return { destroy: () => { gone = true; p.pause?.(); urls.forEach((u) => URL.revokeObjectURL(u)); } };
  }

  function renderPDF(el, view, ctx) {
    const box = h("div", "art-pdf");
    const f = h("iframe");
    f.title = view.title || "PDF";
    f.loading = "lazy";
    f.setAttribute("referrerpolicy", "no-referrer");
    f.src = ctx.fileURL(view.id) + "#toolbar=0&view=FitH";
    box.appendChild(f);
    if (ctx.mode !== "sidepanel" && ctx.openPanel) {
      const more = h("button", "art-btn art-pdf-open", "Open the full document in the side panel");
      more.type = "button";
      more.addEventListener("click", () => ctx.openPanel({ id: view.id, type: view.type, format: view.format, title: view.title }));
      box.appendChild(more);
    } else {
      box.classList.add("full");
      f.src = ctx.fileURL(view.id);
    }
    el.appendChild(box);
    return {};
  }

  function renderMedia(el, view, ctx) {
    const m = view.media;
    if (!m || !m.previewable) return fileCard(el, view, ctx);
    if (m.kind === "image") return renderImage(el, view, ctx);
    if (m.kind === "audio" || m.kind === "video") return renderPlayer(el, view, ctx, m.kind);
    if (m.kind === "pdf") return renderPDF(el, view, ctx);
    return fileCard(el, view, ctx);
  }

  // Documents. Markdown arrives as HTML rendered in Go (raw HTML dropped,
  // remote images blocked); HTML arrives as an isolated frame document.
  function renderDocument(el, view, ctx) {
    const box = h("div", "art-doc" + (ctx.mode === "sidepanel" ? " full" : ""));
    if (view.format === "html") {
      if (!view.frame) throw new Error("no isolated document");
      const f = root.ASGSafe.frame(view.frame, view.title || "Document");
      f.className = "art-doc-frame";
      box.appendChild(f);
    } else if (view.format === "markdown" && view.html) {
      const md = h("div", "md art-md");
      md.innerHTML = view.html;
      box.appendChild(md);
    } else {
      box.appendChild(root.ASGSafe.pre(view.text || "", "art-source art-doc-text"));
    }
    el.appendChild(box);
    return { copyText: () => view.text || "" };
  }

  const R = root.ASGArtifactRegistry;
  if (R && typeof document !== "undefined") {
    R.register({ id: "media", type: "media", formats: ["reference"], actions: ["expand", "sidepanel", "export", "retry"], render: renderMedia });
    R.register({ id: "document", type: "document", formats: ["markdown", "text", "html"], actions: ["expand", "sidepanel", "copy", "source", "export", "retry"], render: renderDocument });
  }

  return { size, whyNoPreview, metaID };
});
