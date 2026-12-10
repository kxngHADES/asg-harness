"use strict";
// Structured data (data/json, data/yaml): a collapsible tree. Children are
// drawn only when a node is opened, and at most LIMITS.treeChildren at a
// time, so a huge document stays responsive. Values are shown exactly.
(function (root, factory) {
  const api = factory(root);
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGDataTree = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function (root) {
  const J = root.ASGJson || (typeof require === "function" ? require("../jsonl.js") : null);

  function kind(v) {
    if (v === null) return "null";
    if (v instanceof J.JNum) return "number";
    if (Array.isArray(v)) return "array";
    if (J.isObj(v)) return "object";
    return typeof v;
  }

  // entries lists a container's children as [label, value].
  function entries(v) {
    if (Array.isArray(v)) return v.map((x, i) => [String(i), x]);
    if (J.isObj(v)) return J.keys(v).map((k) => [k, J.get(v, k)]);
    return [];
  }

  function summary(v) {
    const k = kind(v);
    if (k === "array") return `[${v.length}]`;
    if (k === "object") return `{${J.keys(v).length}}`;
    return "";
  }

  // countNodes counts values, for the size line.
  function countNodes(v) {
    let n = 1;
    for (const [, c] of entries(v)) n += countNodes(c);
    return n;
  }

  function leaf(label, v) {
    const row = document.createElement("div");
    row.className = "art-tree-leaf";
    if (label !== null) {
      const k = document.createElement("span");
      k.className = "art-tree-key";
      k.textContent = label;
      row.append(k, ": ");
    }
    const val = document.createElement("span");
    val.className = `art-tree-v t-${kind(v)}`;
    val.textContent = typeof v === "string" ? JSON.stringify(v) : J.text(v);
    row.appendChild(val);
    return row;
  }

  function node(label, v, open) {
    const k = kind(v);
    if (k !== "array" && k !== "object") return leaf(label, v);
    const d = document.createElement("details");
    d.className = "art-tree-node";
    const s = document.createElement("summary");
    if (label !== null) {
      const ks = document.createElement("span");
      ks.className = "art-tree-key";
      ks.textContent = label;
      s.append(ks, " ");
    }
    const sum = document.createElement("span");
    sum.className = "art-tree-sum";
    sum.textContent = summary(v);
    s.appendChild(sum);
    d.appendChild(s);
    const box = document.createElement("div");
    box.className = "art-tree-kids";
    d.appendChild(box);
    let shown = 0;
    const all = entries(v);
    const more = () => {
      const lim = root.ASGSafe?.LIMITS?.treeChildren || 200;
      const frag = document.createDocumentFragment();
      for (const [kk, vv] of all.slice(shown, shown + lim)) frag.appendChild(node(kk, vv, false));
      shown = Math.min(all.length, shown + lim);
      box.querySelector(".art-tree-more")?.remove();
      box.appendChild(frag);
      if (shown < all.length) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "art-tree-more art-btn";
        b.textContent = `Show ${Math.min(lim, all.length - shown)} more of ${all.length - shown}`;
        b.addEventListener("click", more);
        box.appendChild(b);
      }
    };
    d.addEventListener("toggle", () => { if (d.open && !shown) more(); });
    if (open) { d.open = true; more(); }
    return d;
  }

  function render(el, view) {
    const src = view.format === "yaml" ? view.json : view.text;
    const v = J.parse(src || "null");
    const info = document.createElement("div");
    info.className = "art-tree-info";
    info.textContent = `${view.format === "yaml" ? "YAML" : "JSON"} · ${countNodes(v)} values`;
    const tree = document.createElement("div");
    tree.className = "art-tree";
    tree.setAttribute("role", "tree");
    tree.appendChild(node(null, v, true));
    el.append(info, tree);
    return { copyText: () => view.text };
  }

  if (root.ASGArtifactRegistry && typeof document !== "undefined") {
    root.ASGArtifactRegistry.register({
      id: "data.tree",
      type: "data",
      formats: ["json", "yaml"],
      render,
    });
  }

  return { kind, entries, countNodes };
});
