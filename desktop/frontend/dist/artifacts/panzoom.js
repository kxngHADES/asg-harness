"use strict";
// Zoom and pan for large visuals (diagrams, SVG). Ctrl/⌘ + wheel zooms at
// the pointer, dragging pans, and the viewport takes + − 0 and arrow keys
// when focused. A plain wheel still scrolls the chat.
(function (root, factory) {
  const api = factory(root);
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGPanZoom = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function () {
  const MIN = 0.1, MAX = 8, STEP = 1.25, PAN = 48;
  const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

  // zoomAt scales by factor around point (cx, cy) in viewport coordinates,
  // keeping that point still.
  function zoomAt(s, factor, cx, cy) {
    const scale = clamp(s.scale * factor, MIN, MAX);
    const k = scale / s.scale;
    return { scale, x: cx - (cx - s.x) * k, y: cy - (cy - s.y) * k };
  }

  // fit returns the state that shows a w×h picture in a vw-wide viewport:
  // never enlarged past 100%, centred when narrower.
  function fit(w, h, vw) {
    const scale = w > 0 && vw > 0 ? Math.min(1, vw / w) : 1;
    return { scale, x: Math.max(0, (vw - w * scale) / 2), y: 0 };
  }

  // attach makes viewport show content with zoom and pan. w and h are the
  // content's natural size. maxHeight caps the inline viewport height.
  function attach(viewport, content, w, h, { maxHeight = 520, label = "Diagram" } = {}) {
    viewport.classList.add("art-zoom");
    viewport.tabIndex = 0;
    viewport.setAttribute("role", "group");
    viewport.setAttribute("aria-label", `${label}. Press plus or minus to zoom, 0 to reset, arrow keys to pan.`);
    content.classList.add("art-zoom-inner");
    content.style.width = w + "px";
    content.style.height = h + "px";
    let s = { scale: 1, x: 0, y: 0 };
    const apply = () => { content.style.transform = `translate(${s.x}px, ${s.y}px) scale(${s.scale})`; };
    const reset = () => {
      const vw = viewport.clientWidth || w;
      s = fit(w, h, vw);
      if (!viewport.closest(".art-sidepanel")) viewport.style.height = Math.min(maxHeight, Math.max(80, h * s.scale + 2)) + "px";
      apply();
    };
    const center = () => ({ cx: viewport.clientWidth / 2, cy: viewport.clientHeight / 2 });
    const zoom = (dir) => {
      if (dir === "reset") return reset();
      const { cx, cy } = center();
      s = zoomAt(s, dir === "in" ? STEP : 1 / STEP, cx, cy);
      apply();
    };
    const onWheel = (e) => {
      if (!e.ctrlKey && !e.metaKey) return;
      e.preventDefault();
      const r = viewport.getBoundingClientRect();
      s = zoomAt(s, e.deltaY < 0 ? 1.1 : 1 / 1.1, e.clientX - r.left, e.clientY - r.top);
      apply();
    };
    let drag = null;
    const onDown = (e) => { if (e.button !== 0) return; drag = { x: e.clientX - s.x, y: e.clientY - s.y }; viewport.setPointerCapture?.(e.pointerId); viewport.classList.add("dragging"); };
    const onMove = (e) => { if (!drag) return; s = { ...s, x: e.clientX - drag.x, y: e.clientY - drag.y }; apply(); };
    const onUp = () => { drag = null; viewport.classList.remove("dragging"); };
    const onKey = (e) => {
      const k = e.key;
      if (k === "+" || k === "=") zoom("in");
      else if (k === "-" || k === "_") zoom("out");
      else if (k === "0") zoom("reset");
      else if (k.startsWith("Arrow")) {
        s = { ...s, x: s.x + (k === "ArrowLeft" ? PAN : k === "ArrowRight" ? -PAN : 0), y: s.y + (k === "ArrowUp" ? PAN : k === "ArrowDown" ? -PAN : 0) };
        apply();
      } else return;
      e.preventDefault();
    };
    viewport.addEventListener("wheel", onWheel, { passive: false });
    viewport.addEventListener("pointerdown", onDown);
    viewport.addEventListener("pointermove", onMove);
    viewport.addEventListener("pointerup", onUp);
    viewport.addEventListener("pointercancel", onUp);
    viewport.addEventListener("keydown", onKey);
    const ro = typeof ResizeObserver === "function" ? new ResizeObserver(() => { if (s.scale <= 1 && !drag) reset(); }) : null;
    ro?.observe(viewport);
    requestAnimationFrame(reset);
    return {
      zoom,
      state: () => ({ ...s }),
      destroy() { ro?.disconnect(); viewport.removeEventListener("wheel", onWheel); },
    };
  }

  return { zoomAt, fit, attach, MIN, MAX };
});
