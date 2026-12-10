"use strict";
// Security helpers every artifact renderer uses. The rules are in
// docs/artifact-renderers.md ("Security model"). In short: artifact content
// is untrusted; it reaches the page only as text (textContent), as an image
// (<img>, where SVG scripts never run), or inside a sandboxed frame with no
// scripts, no same-origin access and a deny-by-default CSP.
(function (root, factory) {
  const api = factory();
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGSafe = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function () {
  // Must match artifacts.RendererCSP (checked by a Go test).
  const RENDERER_CSP = "default-src 'none'; img-src data: blob:; media-src data: blob:; style-src 'unsafe-inline'; font-src data:; base-uri 'none'; form-action 'none'";

  // Rendering limits. A renderer that would go past one shows a fallback
  // (or pages the data) instead of freezing the chat.
  const LIMITS = {
    renderMs: 8000,          // longest a renderer may take before it is abandoned
    diagramChars: 50000,     // Mermaid source size
    chartPoints: 5000,       // data points drawn in one chart
    tablePage: 100,          // table rows drawn at once
    mediaBytes: 50 * 1024 * 1024, // matches DefaultRenderLimits.MaxMediaBytes in Go
    logPage: 500,            // log lines drawn at once
    treeChildren: 200,       // children shown per JSON node before "show more"
    textChars: 200000,       // source shown in a <pre>
    inlineImageBytes: 25 << 20,
  };

  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

  // safeLink: only web and mail links leave artifacts, and they open in the
  // system browser (never inside the app).
  function safeLink(raw) {
    const s = String(raw || "").trim();
    let u;
    try { u = new URL(s); } catch { return false; }
    if (u.protocol === "http:" || u.protocol === "https:") return !!u.hostname && /^https?:\/\/[^/]/i.test(s);
    if (u.protocol === "mailto:") return s.length > 7;
    return false;
  }

  function withTimeout(promise, ms = LIMITS.renderMs, what = "Rendering") {
    let t;
    return Promise.race([
      Promise.resolve(promise).finally(() => clearTimeout(t)),
      new Promise((_, rej) => { t = setTimeout(() => rej(new Error(`${what} took longer than ${Math.round(ms / 1000)}s and was stopped.`)), ms); }),
    ]);
  }

  function b64(s) {
    if (typeof btoa === "function") return btoa(unescape(encodeURIComponent(s)));
    return Buffer.from(String(s), "utf8").toString("base64");
  }
  const svgDataURL = (svg) => "data:image/svg+xml;base64," + b64(svg);

  // frame returns a sandboxed iframe for an isolated document (the Go side
  // already put RENDERER_CSP inside it; the csp attribute enforces it again).
  // The empty sandbox attribute blocks scripts, forms, popups, top
  // navigation and same-origin access.
  function frame(doc, title) {
    const f = document.createElement("iframe");
    f.setAttribute("sandbox", "");
    f.setAttribute("csp", RENDERER_CSP);
    f.setAttribute("referrerpolicy", "no-referrer");
    f.setAttribute("loading", "lazy");
    f.title = title || "Artifact";
    f.srcdoc = doc;
    return f;
  }

  // svgImage shows SVG markup as an image: scripts and event handlers in an
  // <img> never run, and it can't load anything.
  function svgImage(svg, alt) {
    const img = document.createElement("img");
    img.alt = alt || "Diagram";
    img.decoding = "async";
    img.src = svgDataURL(svg);
    return img;
  }

  // pre returns a <pre> holding text, never markup.
  function pre(text, cls) {
    const p = document.createElement("pre");
    if (cls) p.className = cls;
    const s = String(text ?? "");
    p.textContent = s.length > LIMITS.textChars ? s.slice(0, LIMITS.textChars) + "\n…" : s;
    return p;
  }

  return { RENDERER_CSP, LIMITS, esc, safeLink, withTimeout, svgDataURL, frame, svgImage, pre };
});
