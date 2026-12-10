"use strict";
// Tables (table/json, table/csv, table/markdown): sortable, filterable and
// paged, so a large table never draws more than one page of rows. Cells are
// shown exactly as written (see jsonl.js); numbers are right-aligned and
// sort numerically.
(function (root, factory) {
  const api = factory(root);
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGTable = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function (root) {
  const J = root.ASGJson || (typeof require === "function" ? require("../jsonl.js") : null);
  const NUM = /^\s*[-+]?(\d+(\.\d*)?|\.\d+)([eE][-+]?\d+)?\s*$/;

  // model turns a view into { columns: [{name, numeric}], rows: [[text]] }.
  function model(view) {
    let cols = [], rows = [];
    if (view.format === "json") {
      const t = J.parse(view.text || "{}");
      cols = (J.get(t, "columns") || []).map((c) => (typeof c === "string" ? c : J.text(J.get(c, "name"))));
      rows = (J.get(t, "rows") || []).map((r) => (Array.isArray(r) ? r : []).map((c) => (c === null ? "" : J.text(c))));
    } else {
      const d = view.data || {};
      cols = d.columns || [];
      rows = d.rows || [];
    }
    const columns = cols.map((name, i) => {
      let seen = 0, nums = 0;
      for (const r of rows) {
        const v = r[i];
        if (v === undefined || v === "") continue;
        seen++;
        if (NUM.test(v)) nums++;
      }
      return { name: String(name), numeric: seen > 0 && nums === seen };
    });
    return { columns, rows: rows.map((r) => columns.map((_, i) => (r[i] === undefined ? "" : String(r[i])))) };
  }

  // sortRows returns a sorted copy; empty cells always go last.
  function sortRows(rows, col, dir, numeric) {
    const m = dir === "desc" ? -1 : 1;
    const collator = typeof Intl !== "undefined" ? new Intl.Collator(undefined, { numeric: true, sensitivity: "base" }) : null;
    return rows.map((r, i) => [r, i]).sort((a, b) => {
      const x = a[0][col], y = b[0][col];
      if (x === "" || y === "") return x === y ? a[1] - b[1] : x === "" ? 1 : -1;
      const c = numeric ? parseFloat(x) - parseFloat(y) : collator ? collator.compare(x, y) : x < y ? -1 : x > y ? 1 : 0;
      return c ? c * m : a[1] - b[1];
    }).map((p) => p[0]);
  }

  function filterRows(rows, q) {
    const t = String(q || "").trim().toLowerCase();
    if (!t) return rows;
    return rows.filter((r) => r.some((c) => c.toLowerCase().includes(t)));
  }

  function pageOf(rows, page, size) {
    const pages = Math.max(1, Math.ceil(rows.length / size));
    const p = Math.min(Math.max(0, page), pages - 1);
    return { rows: rows.slice(p * size, p * size + size), page: p, pages, from: rows.length ? p * size + 1 : 0, to: Math.min(rows.length, p * size + size) };
  }

  // toCSV writes columns and rows as RFC 4180 CSV.
  function toCSV(columns, rows) {
    const q = (s) => (/[",\r\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s);
    return [columns.map((c) => q(c.name ?? c)), ...rows.map((r) => r.map((c) => q(String(c))))].map((l) => l.join(",")).join("\n") + "\n";
  }

  function render(el, view) {
    const S = root.ASGSafe;
    const m = model(view);
    const size = S.LIMITS.tablePage;
    const st = { sort: -1, dir: "asc", q: "", page: 0 };
    const wrap = document.createElement("div");
    wrap.className = "art-tbl-wrap";
    wrap.innerHTML = `<div class="art-tbl-bar"><input type="search" class="art-tbl-filter" placeholder="Filter rows" aria-label="Filter rows"><span class="art-tbl-count" aria-live="polite"></span>
      <span class="art-tbl-pager"><button type="button" class="art-btn" data-p="-1" aria-label="Previous page">‹</button><button type="button" class="art-btn" data-p="1" aria-label="Next page">›</button></span></div>
      <div class="art-tbl-scroll"><table class="art-tbl"><thead><tr></tr></thead><tbody></tbody></table></div>`;
    el.appendChild(wrap);
    const head = wrap.querySelector("thead tr"), body = wrap.querySelector("tbody"), count = wrap.querySelector(".art-tbl-count");
    m.columns.forEach((c, i) => {
      const th = document.createElement("th");
      th.scope = "col";
      th.setAttribute("aria-sort", "none");
      if (c.numeric) th.className = "num";
      const b = document.createElement("button");
      b.type = "button";
      b.dataset.col = i;
      b.textContent = c.name;
      b.setAttribute("aria-label", `Sort by ${c.name}`);
      th.appendChild(b);
      head.appendChild(th);
    });
    const draw = () => {
      let rows = filterRows(m.rows, st.q);
      if (st.sort >= 0) rows = sortRows(rows, st.sort, st.dir, m.columns[st.sort].numeric);
      const p = pageOf(rows, st.page, size);
      st.page = p.page;
      const frag = document.createDocumentFragment();
      for (const r of p.rows) {
        const tr = document.createElement("tr");
        r.forEach((v, i) => {
          const td = document.createElement("td");
          if (m.columns[i].numeric) td.className = "num";
          if (v === "") td.classList.add("empty");
          td.textContent = v;
          tr.appendChild(td);
        });
        frag.appendChild(tr);
      }
      body.replaceChildren(frag);
      count.textContent = rows.length === m.rows.length
        ? `${p.from}–${p.to} of ${m.rows.length} rows`
        : `${p.from}–${p.to} of ${rows.length} matching rows (${m.rows.length} total)`;
      wrap.querySelector('[data-p="-1"]').disabled = p.page === 0;
      wrap.querySelector('[data-p="1"]').disabled = p.page >= p.pages - 1;
      wrap.querySelector(".art-tbl-pager").hidden = p.pages <= 1;
      [...head.children].forEach((th, i) => th.setAttribute("aria-sort", i === st.sort ? (st.dir === "asc" ? "ascending" : "descending") : "none"));
    };
    let t;
    wrap.querySelector(".art-tbl-filter").addEventListener("input", (e) => { clearTimeout(t); t = setTimeout(() => { st.q = e.target.value; st.page = 0; draw(); }, 150); });
    wrap.addEventListener("click", (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      if (b.dataset.col !== undefined) {
        const c = +b.dataset.col;
        st.dir = st.sort === c && st.dir === "asc" ? "desc" : "asc";
        st.sort = c;
        draw();
      } else if (b.dataset.p) { st.page += +b.dataset.p; draw(); }
    });
    draw();
    return {
      copyText: () => toCSV(m.columns, m.rows),
      exportData: async (format) => {
        if (format === "csv-view") {
          let rows = filterRows(m.rows, st.q);
          if (st.sort >= 0) rows = sortRows(rows, st.sort, st.dir, m.columns[st.sort].numeric);
          return { data: toCSV(m.columns, rows), mime: "text/csv", ext: ".csv" };
        }
        throw new Error(`Cannot export ${format}`);
      },
      destroy: () => clearTimeout(t),
    };
  }

  if (root.ASGArtifactRegistry && typeof document !== "undefined") {
    root.ASGArtifactRegistry.register({
      id: "table",
      type: "table",
      formats: ["json", "csv", "markdown"],
      exports: [{ format: "csv-view", label: "CSV (rows as filtered and sorted)", ext: ".csv" }],
      render,
    });
  }

  return { model, sortRows, filterRows, pageOf, toCSV };
});
