"use strict";
// Diagram renderers: Mermaid (flowchart, sequence, class, ER, state, Gantt,
// journey, mind map, …) and sanitised SVG. Output is always shown as an
// <img> inside a zoom/pan viewport, so nothing in it can run. DOT has no
// renderer yet and falls back to its source.
(function (root) {
  const R = root.ASGArtifactRegistry, S = root.ASGSafe, Z = root.ASGPanZoom, V = root.ASGSvg;
  if (!R || !S || !Z || !V) return;

  // Mermaid keeps global state, so renders run one at a time.
  let queue = Promise.resolve();
  let seq = 0;
  function mermaidSVG(src) {
    const run = async () => {
      if (!root.mermaid) throw new Error("The Mermaid library is not loaded.");
      if (src.length > S.LIMITS.diagramChars) throw new Error(`The diagram is ${src.length} characters; the limit for rendering is ${S.LIMITS.diagramChars}.`);
      const theme = document.documentElement.dataset.theme === "light" ? "default" : "dark";
      root.mermaid.initialize({ startOnLoad: false, securityLevel: "strict", theme, htmlLabels: false, flowchart: { htmlLabels: false }, maxTextSize: S.LIMITS.diagramChars });
      const id = `asg-art-diagram-${++seq}`;
      try {
        const out = await S.withTimeout(root.mermaid.render(id, src), S.LIMITS.renderMs, "The diagram");
        return out.svg;
      } finally {
        document.getElementById(id)?.remove();
        document.getElementById("d" + id)?.remove();
      }
    };
    const p = queue.then(run, run);
    queue = p.catch(() => {});
    return p;
  }

  // show puts svg in a zoomable viewport and returns the renderer handle.
  function show(el, svgText, view, ctx) {
    const { svg, w, h } = V.size(svgText);
    const vp = document.createElement("div");
    const inner = document.createElement("div");
    const img = S.svgImage(svg, view.title || "Diagram");
    img.width = w;
    img.height = h;
    inner.appendChild(img);
    vp.appendChild(inner);
    el.appendChild(vp);
    if (ctx.mode === "sidepanel") vp.classList.add("art-zoom-full");
    const pz = Z.attach(vp, inner, w, h, { label: view.title || "Diagram" });
    return {
      zoom: pz.zoom,
      copyText: () => view.text,
      exportData: async (format) => {
        if (format === "svg") return { data: svg, mime: "image/svg+xml", ext: ".svg" };
        if (format === "png") return { data: await V.toPNG(svg, w, h, { bg: V.background() }), mime: "image/png", ext: ".png" };
        throw new Error(`Cannot export ${format}`);
      },
      destroy: pz.destroy,
    };
  }

  root.ASGDiagram = { mermaidSVG, show };

  const imageExports = [{ format: "svg", label: "SVG image", ext: ".svg" }, { format: "png", label: "PNG image", ext: ".png" }];
  const actions = ["expand", "sidepanel", "copy", "source", "export", "retry", "zoom"];

  R.register({
    id: "diagram.mermaid",
    type: "diagram",
    formats: ["mermaid"],
    actions,
    exports: imageExports,
    async render(el, view, ctx) {
      const svg = await mermaidSVG(view.text || "");
      let h = show(el, svg, view, ctx);
      // Redraw in the new colours when the theme changes.
      const mo = new MutationObserver(async () => {
        try {
          const again = await mermaidSVG(view.text || "");
          h.destroy();
          el.replaceChildren();
          h = show(el, again, view, ctx);
        } catch {}
      });
      mo.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
      return {
        zoom: (d) => h.zoom(d),
        copyText: () => view.text,
        exportData: (f) => h.exportData(f),
        destroy: () => { mo.disconnect(); h.destroy(); },
      };
    },
  });

  R.register({
    id: "diagram.svg",
    type: "diagram",
    formats: ["svg"],
    actions,
    exports: [{ format: "png", label: "PNG image", ext: ".png" }],
    render(el, view, ctx) {
      if (view.sanitized?.length) {
        const n = document.createElement("p");
        n.className = "art-note small";
        n.textContent = `Removed for safety: ${view.sanitized.join(", ")}.`;
        el.appendChild(n);
      }
      return show(el, view.text || "", view, ctx);
    },
  });
})(typeof globalThis !== "undefined" ? globalThis : this);
