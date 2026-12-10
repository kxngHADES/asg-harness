"use strict";
// Helpers for SVG output (diagrams, charts): give the root element a fixed
// size so it can be shown as an <img>, and turn it into a PNG.
(function (root, factory) {
  const api = factory(root);
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGSvg = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function (root) {
  const ROOT = /<svg\b[^>]*>/i;

  // size reads the root <svg>'s viewBox (or width/height) and rewrites its
  // width and height attributes to those numbers, dropping a max-width
  // style. Returns { svg, w, h }.
  function size(svg, fallbackW = 800, fallbackH = 400) {
    const m = String(svg).match(ROOT);
    if (!m) return { svg, w: fallbackW, h: fallbackH };
    const tag = m[0];
    const attr = (n) => { const a = tag.match(new RegExp(`\\s${n}\\s*=\\s*["']([^"']*)["']`, "i")); return a ? a[1] : ""; };
    let w = 0, h = 0;
    const vb = attr("viewBox").trim().split(/[\s,]+/).map(Number);
    if (vb.length === 4 && vb.every(Number.isFinite) && vb[2] > 0 && vb[3] > 0) { w = vb[2]; h = vb[3]; }
    const pw = parseFloat(attr("width")), ph = parseFloat(attr("height"));
    if (!w && pw > 0 && !/%/.test(attr("width"))) w = pw;
    if (!h && ph > 0 && !/%/.test(attr("height"))) h = ph;
    if (!w || !h) { w = w || fallbackW; h = h || fallbackH; }
    w = Math.ceil(w); h = Math.ceil(h);
    let t = tag.replace(/\s(width|height)\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)/gi, "").replace(/\sstyle\s*=\s*("[^"]*"|'[^']*')/i, "");
    if (!/\sxmlns\s*=/.test(t)) t = t.replace(/^<svg/i, '<svg xmlns="http://www.w3.org/2000/svg"');
    t = t.replace(/^<svg/i, `<svg width="${w}" height="${h}"`);
    return { svg: String(svg).replace(tag, t), w, h };
  }

  // toPNG draws svg on a canvas (scale× for sharpness) over bg.
  function toPNG(svg, w, h, { scale = 2, bg = "" } = {}) {
    return new Promise((resolve, reject) => {
      const img = new Image();
      img.onload = () => {
        const c = document.createElement("canvas");
        c.width = Math.max(1, Math.round(w * scale));
        c.height = Math.max(1, Math.round(h * scale));
        const g = c.getContext("2d");
        if (bg) { g.fillStyle = bg; g.fillRect(0, 0, c.width, c.height); }
        g.drawImage(img, 0, 0, c.width, c.height);
        c.toBlob((b) => (b ? resolve(b) : reject(new Error("PNG conversion failed"))), "image/png");
      };
      img.onerror = () => reject(new Error("The image could not be converted to PNG"));
      img.src = root.ASGSafe.svgDataURL(svg);
    });
  }

  // background returns the theme surface colour, so a PNG of dark-theme text
  // is readable outside the app.
  const background = () => (typeof getComputedStyle === "function" ? getComputedStyle(document.documentElement).getPropertyValue("--surface").trim() : "") || "#ffffff";

  return { size, toPNG, background };
});
