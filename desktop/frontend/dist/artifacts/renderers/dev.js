"use strict";
// Developer renderers: source, diffs, logs, HTTP exchanges, OpenAPI, test
// results, coverage, git history and database schemas. They only display:
// rendering a command, script or diff never runs it. Everything that grows
// with the input (diff lines, log lines, list rows) is paged.
(function (root, factory) {
  const api = factory(root);
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGDev = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function (root) {
  const J = root.ASGJson || (typeof require === "function" ? require("../jsonl.js") : null);
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const h = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text !== undefined) e.textContent = text; return e; };

  // ---------- pure helpers (unit-tested) ----------

  // parseDiff splits a unified diff into files and hunks with line numbers.
  function parseDiff(text) {
    const files = [];
    let f = null, hunk = null, o = 0, n = 0;
    const newFile = (name) => { f = { name, old: "", new: "", hunks: [], add: 0, del: 0, header: [] }; files.push(f); hunk = null; };
    for (const line of String(text).replace(/\r\n/g, "\n").split("\n")) {
      if (line.startsWith("diff --git ")) { newFile(line.slice(11).split(" b/").pop()); f.header.push(line); continue; }
      if (line.startsWith("--- ") && (!hunk || hunk.done)) { if (!f || f.hunks.length) newFile(""); f.old = line.slice(4).replace(/^a\//, ""); f.header.push(line); continue; }
      if (line.startsWith("+++ ") && f && !f.hunks.length) { f.new = line.slice(4).replace(/^b\//, ""); f.name = f.new === "/dev/null" ? f.old : f.new; f.header.push(line); continue; }
      const m = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@(.*)$/.exec(line);
      if (m) {
        if (!f) newFile("");
        o = +m[1]; n = +m[2];
        hunk = { header: line, ctx: m[3].trim(), lines: [] };
        f.hunks.push(hunk);
        continue;
      }
      if (!hunk) { if (f) f.header.push(line); continue; }
      if (line.startsWith("+")) { hunk.lines.push({ t: "add", text: line.slice(1), n: n++ }); f.add++; }
      else if (line.startsWith("-")) { hunk.lines.push({ t: "del", text: line.slice(1), o: o++ }); f.del++; }
      else if (line.startsWith("\\")) hunk.lines.push({ t: "note", text: line });
      else if (line.startsWith(" ") || line === "") { hunk.lines.push({ t: "ctx", text: line.slice(1), o: o++, n: n++ }); }
      else hunk.lines.push({ t: "note", text: line });
    }
    for (const x of files) for (const hk of x.hunks) while (hk.lines.length && hk.lines[hk.lines.length - 1].t === "ctx" && hk.lines[hk.lines.length - 1].text === "") hk.lines.pop();
    return files;
  }

  // ansi splits text with ANSI SGR colour codes into styled segments and
  // drops every other escape sequence.
  const ANSI = /\x1b\[([0-9;]*)m|\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*(\x07|\x1b\\)/g;
  function ansi(text) {
    const out = [];
    let st = { fg: "", bold: false }, last = 0, m;
    ANSI.lastIndex = 0;
    const push = (s) => { if (s) out.push({ text: s, fg: st.fg, bold: st.bold }); };
    while ((m = ANSI.exec(text))) {
      push(text.slice(last, m.index));
      last = ANSI.lastIndex;
      if (m[1] === undefined) continue;
      for (const c of (m[1] || "0").split(";").map(Number)) {
        if (c === 0) st = { fg: "", bold: false };
        else if (c === 1) st = { ...st, bold: true };
        else if (c === 22) st = { ...st, bold: false };
        else if (c === 39) st = { ...st, fg: "" };
        else if ((c >= 30 && c <= 37) || (c >= 90 && c <= 97)) st = { ...st, fg: ["black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"][(c % 10)] };
      }
    }
    push(text.slice(last));
    return out;
  }
  const stripAnsi = (s) => String(s).replace(ANSI, "");

  function logLevel(line) {
    const m = /\b(FATAL|PANIC|ERROR|ERR|FAIL(?:ED)?|WARN(?:ING)?|INFO|DEBUG|TRACE|OK|PASS(?:ED)?)\b/i.exec(line);
    if (!m) return "";
    const w = m[1].toUpperCase();
    if (/^(FATAL|PANIC|ERROR|ERR|FAIL)/.test(w)) return "error";
    if (/^WARN/.test(w)) return "warn";
    if (/^(OK|PASS)/.test(w)) return "ok";
    if (/^(DEBUG|TRACE)/.test(w)) return "debug";
    return "info";
  }

  // gitLanes lays out commits (newest first) in lanes, like git log --graph.
  // Returns rows { commit, lane, lanesBefore, lanesAfter, parents: [lane] }.
  function gitLanes(commits) {
    let lanes = []; // commit id expected in each lane
    const rows = [];
    for (const c of commits) {
      let lane = lanes.indexOf(c.id);
      if (lane < 0) { lane = lanes.indexOf(null); if (lane < 0) { lane = lanes.length; lanes.push(null); } }
      const before = lanes.slice();
      before[lane] = c.id;
      // other lanes waiting for this commit merge into it
      const after = before.map((id, i) => (id === c.id && i !== lane ? null : id));
      const parents = (c.parents || []).filter(Boolean);
      const pl = [];
      parents.forEach((p, i) => {
        if (i === 0) { after[lane] = p; pl.push(lane); return; }
        let j = after.indexOf(p);
        if (j < 0) { j = after.indexOf(null); if (j < 0) { j = after.length; after.push(null); } after[j] = p; }
        pl.push(j);
      });
      if (!parents.length) after[lane] = null;
      while (after.length && after[after.length - 1] === null) after.pop();
      rows.push({ commit: c, lane, lanesBefore: before, lanesAfter: after.slice(), parents: pl });
      lanes = after;
    }
    return rows;
  }

  // erMermaid writes a database schema as a Mermaid ER diagram.
  function erMermaid(schema) {
    const id = (s) => String(s).replace(/[^A-Za-z0-9_]/g, "_") || "_";
    const lines = ["erDiagram"];
    for (const t of schema.tables || []) {
      lines.push(`  ${id(t.name)} {`);
      for (const c of t.columns || []) {
        const keys = [c.pk ? "PK" : "", c.fk ? "FK" : ""].filter(Boolean).join(",");
        lines.push(`    ${id(c.type || "any")} ${id(c.name)}${keys ? " " + keys : ""}`);
      }
      lines.push("  }");
    }
    const rels = [];
    for (const t of schema.tables || []) for (const c of t.columns || []) if (typeof c.fk === "string" && c.fk.includes(".")) rels.push([c.fk.split(".")[0], t.name, c.name]);
    for (const r of schema.relations || []) if (r && r.from && r.to) rels.push([r.to, r.from, r.label || ""]);
    for (const [one, many, label] of rels) lines.push(`  ${id(one)} ||--o{ ${id(many)} : "${String(label || "has").replace(/"/g, "'")}"`);
    return lines.join("\n");
  }

  function testSummary(r) {
    const s = { passed: 0, failed: 0, skipped: 0, error: 0, total: 0, duration_ms: r.summary?.duration_ms };
    for (const t of r.tests || []) { const k = String(t.status).toLowerCase(); if (k in s) s[k]++; s.total++; }
    return s;
  }

  function coverageRows(c) {
    const rows = (c.files || []).map((f) => {
      const pct = f.percent !== undefined ? Number(f.percent) : f.total ? (100 * Number(f.covered)) / Number(f.total) : 0;
      return { path: f.path, pct: Math.max(0, Math.min(100, pct)), covered: f.covered, total: f.total };
    });
    let total = c.total?.percent;
    if (total === undefined && c.total?.total) total = (100 * c.total.covered) / c.total.total;
    if (total === undefined) {
      const cov = rows.reduce((a, r) => a + (Number(r.covered) || 0), 0), tot = rows.reduce((a, r) => a + (Number(r.total) || 0), 0);
      total = tot ? (100 * cov) / tot : rows.length ? rows.reduce((a, r) => a + r.pct, 0) / rows.length : 0;
    }
    return { total: Math.max(0, Math.min(100, total)), rows: rows.sort((a, b) => a.pct - b.pct) };
  }

  // ---------- DOM renderers ----------

  // pager shows items `size` at a time with a "Show more" button.
  function pager(container, items, size, draw) {
    let shown = 0;
    const more = h("button", "art-btn art-more");
    more.type = "button";
    const step = () => {
      const frag = document.createDocumentFragment();
      for (const it of items.slice(shown, shown + size)) frag.appendChild(draw(it));
      shown = Math.min(items.length, shown + size);
      container.appendChild(frag);
      more.hidden = shown >= items.length;
      more.textContent = `Show ${Math.min(size, items.length - shown)} more (${items.length - shown} left)`;
      if (!more.hidden) container.appendChild(more);
    };
    more.addEventListener("click", () => { more.remove(); step(); });
    step();
  }

  function renderSource(el, view) {
    const box = h("div", "art-code");
    if (view.html) box.innerHTML = view.html; // highlighted in Go from escaped text
    else box.appendChild(root.ASGSafe.pre(view.text, "art-source"));
    el.appendChild(box);
    return { copyText: () => view.text };
  }

  function renderDiff(el, view) {
    const files = parseDiff(view.text || "");
    const add = files.reduce((a, f) => a + f.add, 0), del = files.reduce((a, f) => a + f.del, 0);
    const top = h("div", "art-diff-sum");
    top.innerHTML = `${files.length} file${files.length === 1 ? "" : "s"} changed · <span class="add">+${add}</span> <span class="del">−${del}</span>`;
    el.appendChild(top);
    for (const f of files) {
      const d = h("details", "art-diff-file");
      d.open = files.length <= 5;
      const s = h("summary");
      s.innerHTML = `<span class="name"></span><span class="add">+${f.add}</span><span class="del">−${f.del}</span>`;
      s.querySelector(".name").textContent = f.name || "(no file name)";
      d.appendChild(s);
      const tbl = h("div", "art-diff-lines");
      tbl.setAttribute("role", "table");
      const lines = [];
      for (const hk of f.hunks) { lines.push({ t: "hunk", text: hk.header }); lines.push(...hk.lines); }
      pager(tbl, lines, 400, (l) => {
        const r = h("div", `dl ${l.t}`);
        r.setAttribute("role", "row");
        const sign = l.t === "add" ? "+" : l.t === "del" ? "−" : " ";
        r.innerHTML = `<span class="ln" role="cell">${l.o ?? ""}</span><span class="ln" role="cell">${l.n ?? ""}</span><span class="sg" aria-hidden="true">${l.t === "hunk" || l.t === "note" ? "" : sign}</span><span class="tx" role="cell"></span>`;
        r.querySelector(".tx").textContent = l.text;
        if (l.t === "add") r.setAttribute("aria-label", "added");
        if (l.t === "del") r.setAttribute("aria-label", "removed");
        return r;
      });
      d.appendChild(tbl);
      el.appendChild(d);
    }
    return { copyText: () => view.text };
  }

  function renderLog(el, view) {
    const lines = String(view.text || "").replace(/\r\n/g, "\n").split("\n");
    if (lines.length && lines[lines.length - 1] === "") lines.pop();
    const bar = h("div", "art-tbl-bar");
    const q = h("input", "art-tbl-filter");
    q.type = "search"; q.placeholder = "Search log"; q.setAttribute("aria-label", "Search log");
    const levels = h("select", "art-log-level");
    levels.setAttribute("aria-label", "Minimum level");
    levels.innerHTML = `<option value="">All lines</option><option value="warn">Warnings and errors</option><option value="error">Errors only</option>`;
    const count = h("span", "art-tbl-count");
    count.setAttribute("aria-live", "polite");
    bar.append(q, levels, count);
    const box = h("div", "art-log");
    el.append(bar, box);
    const items = lines.map((l, i) => ({ i, raw: l, plain: stripAnsi(l), lv: logLevel(stripAnsi(l)) }));
    const draw = () => {
      const t = q.value.trim().toLowerCase(), lv = levels.value;
      const list = items.filter((it) => (!t || it.plain.toLowerCase().includes(t)) && (!lv || it.lv === "error" || (lv === "warn" && it.lv === "warn")));
      count.textContent = list.length === items.length ? `${items.length} lines` : `${list.length} of ${items.length} lines`;
      box.replaceChildren();
      pager(box, list, root.ASGSafe.LIMITS.logPage, (it) => {
        const r = h("div", `ll ${it.lv}`);
        r.appendChild(h("span", "ln", String(it.i + 1)));
        const tx = h("span", "tx");
        for (const seg of ansi(it.raw)) {
          const s = h("span", (seg.fg ? "c-" + seg.fg : "") + (seg.bold ? " b" : ""), seg.text);
          tx.appendChild(s);
        }
        if (t) tx.classList.add("hit");
        r.appendChild(tx);
        return r;
      });
    };
    let tm;
    q.addEventListener("input", () => { clearTimeout(tm); tm = setTimeout(draw, 150); });
    levels.addEventListener("change", draw);
    draw();
    return { copyText: () => items.map((i) => i.plain).join("\n"), destroy: () => clearTimeout(tm) };
  }

  function kvTable(obj) {
    const d = h("details", "art-kv");
    const keys = J.keys(obj);
    d.appendChild(h("summary", "", `Headers (${keys.length})`));
    const t = h("table", "art-tbl");
    for (const k of keys) {
      const tr = h("tr");
      tr.append(h("th", "", k), h("td", "", J.text(J.get(obj, k))));
      t.appendChild(tr);
    }
    d.appendChild(t);
    return d;
  }

  function bodyView(body) {
    if (body === undefined || body === null) return null;
    const text = typeof body === "string" ? body : prettyLossless(body);
    return root.ASGSafe.pre(text, "art-source art-body-pre");
  }

  // prettyLossless indents a parsed value without rounding numbers.
  function prettyLossless(v, ind = "") {
    const n = ind + "  ";
    if (Array.isArray(v)) return v.length ? "[\n" + v.map((x) => n + prettyLossless(x, n)).join(",\n") + "\n" + ind + "]" : "[]";
    if (J.isObj(v)) { const ks = J.keys(v); return ks.length ? "{\n" + ks.map((k) => n + JSON.stringify(k) + ": " + prettyLossless(J.get(v, k), n)).join(",\n") + "\n" + ind + "}" : "{}"; }
    return J.stringify(v);
  }

  function renderHTTP(el, view) {
    const x = J.parse(view.text);
    const req = J.get(x, "request"), res = J.get(x, "response");
    if (req) {
      const s = h("section", "art-http");
      const line = h("div", "art-http-line");
      const method = J.text(J.get(req, "method")).toUpperCase();
      line.append(h("span", `art-badge m-${method.toLowerCase()}`, method), h("code", "art-http-url", J.text(J.get(req, "url"))));
      s.append(h("h4", "", "Request"), line);
      if (J.get(req, "headers")) s.appendChild(kvTable(J.get(req, "headers")));
      const b = bodyView(J.get(req, "body"));
      if (b) s.appendChild(b);
      el.appendChild(s);
    }
    if (res) {
      const s = h("section", "art-http");
      const st = +J.text(J.get(res, "status"));
      const line = h("div", "art-http-line");
      line.append(h("span", `art-badge s-${Math.floor(st / 100)}xx`, String(st)), h("span", "art-muted", [J.get(res, "status_text"), J.get(res, "duration_ms") !== undefined ? J.text(J.get(res, "duration_ms")) + " ms" : ""].filter(Boolean).map(J.text).join(" · ")));
      s.append(h("h4", "", "Response"), line);
      if (J.get(res, "headers")) s.appendChild(kvTable(J.get(res, "headers")));
      const b = bodyView(J.get(res, "body"));
      if (b) s.appendChild(b);
      el.appendChild(s);
    }
    return { copyText: () => view.text };
  }

  const METHODS = ["get", "put", "post", "delete", "options", "head", "patch", "trace"];
  function renderOpenAPI(el, view) {
    const doc = J.parse(view.json || "{}");
    const info = J.get(doc, "info");
    const head = h("div", "art-oa-head");
    head.append(h("b", "", info ? J.text(J.get(info, "title") ?? "API") : "API"), h("span", "art-muted", [info && J.get(info, "version") !== undefined ? "v" + J.text(J.get(info, "version")) : "", "OpenAPI " + J.text(J.get(doc, "openapi") ?? J.get(doc, "swagger") ?? "")].filter(Boolean).join(" · ")));
    el.appendChild(head);
    if (info && J.get(info, "description")) el.appendChild(h("p", "art-note", J.text(J.get(info, "description"))));
    const ops = [];
    const paths = J.get(doc, "paths");
    for (const p of J.keys(paths)) for (const m of J.keys(J.get(paths, p))) if (METHODS.includes(m.toLowerCase())) ops.push({ path: p, method: m.toLowerCase(), op: J.get(J.get(paths, p), m) });
    const groups = new Map();
    for (const o of ops) { const tags = J.get(o.op, "tags"); const tag = Array.isArray(tags) && tags.length ? J.text(tags[0]) : "Endpoints"; (groups.get(tag) || groups.set(tag, []).get(tag)).push(o); }
    for (const [tag, list] of groups) {
      el.appendChild(h("h4", "art-oa-tag", `${tag} (${list.length})`));
      for (const o of list) {
        const d = h("details", "art-oa-op");
        const s = h("summary");
        s.append(h("span", `art-badge m-${o.method}`, o.method.toUpperCase()), h("code", "", o.path), h("span", "art-muted", J.text(J.get(o.op, "summary") ?? "")));
        d.appendChild(s);
        const body = h("div", "art-oa-body");
        if (J.get(o.op, "description")) body.appendChild(h("p", "", J.text(J.get(o.op, "description"))));
        const params = J.get(o.op, "parameters");
        if (Array.isArray(params) && params.length) {
          body.appendChild(h("div", "art-oa-lbl", "Parameters"));
          for (const p of params) body.appendChild(h("div", "art-oa-row", `${J.text(J.get(p, "name") ?? J.get(p, "$ref") ?? "")} · ${J.text(J.get(p, "in") ?? "")}${J.get(p, "required") === true ? " · required" : ""}`));
        }
        const resp = J.get(o.op, "responses");
        if (resp) {
          body.appendChild(h("div", "art-oa-lbl", "Responses"));
          for (const code of J.keys(resp)) body.appendChild(h("div", "art-oa-row", `${code} ${J.text(J.get(J.get(resp, code), "description") ?? "")}`));
        }
        d.appendChild(body);
        el.appendChild(d);
      }
    }
    if (!ops.length) el.appendChild(h("p", "art-note", "No operations under paths."));
    return { copyText: () => view.text };
  }

  function renderTests(el, view) {
    const r = J.parse(view.text);
    const tests = (J.get(r, "tests") || []).map((t) => ({ name: J.text(J.get(t, "name")), status: J.text(J.get(t, "status")).toLowerCase(), ms: J.get(t, "duration_ms"), message: J.get(t, "message"), output: J.get(t, "output"), file: J.get(t, "file") }));
    const s = testSummary({ tests, summary: { duration_ms: J.get(J.get(r, "summary"), "duration_ms") } });
    const sum = h("div", "art-test-sum");
    sum.innerHTML = `<span class="art-badge s-ok">${s.passed} passed</span><span class="art-badge s-err">${s.failed + s.error} failed</span><span class="art-badge s-skip">${s.skipped} skipped</span><span class="art-muted">${s.total} tests${s.duration_ms !== undefined ? " · " + esc(J.text(s.duration_ms)) + " ms" : ""}</span>`;
    const bar = h("div", "art-test-bar");
    bar.setAttribute("role", "img");
    bar.setAttribute("aria-label", `${s.passed} passed, ${s.failed + s.error} failed, ${s.skipped} skipped`);
    for (const [k, n] of [["ok", s.passed], ["err", s.failed + s.error], ["skip", s.skipped]]) if (n) { const b = h("span", "s-" + k); b.style.flex = n; bar.appendChild(b); }
    el.append(sum, bar);
    const order = { failed: 0, error: 0, skipped: 2, passed: 3 };
    const list = h("div", "art-test-list");
    pager(list, tests.slice().sort((a, b) => (order[a.status] ?? 1) - (order[b.status] ?? 1)), 200, (t) => {
      const bad = t.status === "failed" || t.status === "error";
      const d = h("details", `art-test ${bad ? "bad" : t.status}`);
      d.open = bad && s.failed + s.error <= 5;
      const sm = h("summary");
      sm.append(h("span", `art-dot s-${bad ? "err" : t.status === "passed" ? "ok" : "skip"}`), h("span", "", t.name), h("span", "art-muted", t.ms !== undefined ? J.text(t.ms) + " ms" : ""));
      d.appendChild(sm);
      if (t.file) d.appendChild(h("div", "art-muted art-test-file", J.text(t.file)));
      if (t.message !== undefined) d.appendChild(root.ASGSafe.pre(J.text(t.message), "art-source"));
      if (t.output !== undefined) d.appendChild(root.ASGSafe.pre(J.text(t.output), "art-source"));
      if (t.message === undefined && t.output === undefined) d.appendChild(h("div", "art-muted art-test-file", "No details."));
      return d;
    });
    el.appendChild(list);
    return { copyText: () => view.text };
  }

  function renderCoverage(el, view) {
    const c = coverageRows(JSON.parse(view.text));
    const top = h("div", "art-cov-total");
    top.append(h("b", "", c.total.toFixed(1) + "%"), h("span", "art-muted", ` total coverage · ${c.rows.length} files`));
    el.appendChild(top);
    const list = h("div", "art-cov-list");
    pager(list, c.rows, 200, (r) => {
      const row = h("div", "art-cov-row");
      const bar = h("span", "art-cov-bar");
      bar.setAttribute("role", "meter");
      bar.setAttribute("aria-valuemin", "0"); bar.setAttribute("aria-valuemax", "100"); bar.setAttribute("aria-valuenow", r.pct.toFixed(1));
      bar.setAttribute("aria-label", r.path);
      const fill = h("i", r.pct < 50 ? "low" : r.pct < 80 ? "mid" : "high");
      fill.style.width = r.pct + "%";
      bar.appendChild(fill);
      row.append(h("code", "", r.path), bar, h("span", "art-cov-pct", r.pct.toFixed(1) + "%"));
      return row;
    });
    el.appendChild(list);
    return { copyText: () => view.text };
  }

  function renderGit(el, view) {
    const commits = JSON.parse(view.text).commits || [];
    const rows = gitLanes(commits.slice(0, 2000));
    const W = 16, H = 28;
    const width = (Math.max(1, ...rows.map((r) => Math.max(r.lanesBefore.length, r.lanesAfter.length))) + 1) * W;
    const colors = ["#4c8dff", "#f0a33a", "#4fb878", "#e5677a", "#9b7cf0", "#36b6c2"];
    const list = h("div", "art-git");
    pager(list, rows, 300, (r) => {
      const row = h("div", "art-git-row");
      const x = (l) => l * W + W / 2;
      let svg = `<svg width="${width}" height="${H}" aria-hidden="true">`;
      r.lanesBefore.forEach((id, l) => {
        if (id === null || id === undefined) return;
        const to = id === r.commit.id ? r.lane : l; // lanes waiting for this commit join its dot
        if (to === l && r.lanesAfter[l] === undefined && id !== r.commit.id) return;
        svg += `<line x1="${x(l)}" y1="0" x2="${x(to)}" y2="${H / 2}" stroke="${colors[l % 6]}" stroke-width="2"/>`;
      });
      r.lanesAfter.forEach((id, l) => {
        if (id === null || id === undefined) return;
        const from = r.parents.includes(l) ? r.lane : l;
        svg += `<line x1="${x(from)}" y1="${H / 2}" x2="${x(l)}" y2="${H}" stroke="${colors[l % 6]}" stroke-width="2"/>`;
      });
      svg += `<circle cx="${x(r.lane)}" cy="${H / 2}" r="5" fill="${colors[r.lane % 6]}" stroke="var(--surface)" stroke-width="2"/></svg>`;
      const g = h("span", "art-git-graph");
      g.innerHTML = svg; // generated here from numbers only
      const c = r.commit;
      const info = h("span", "art-git-info");
      info.append(h("code", "art-git-id", String(c.id).slice(0, 8)));
      for (const ref of c.refs || c.branches || []) info.appendChild(h("span", "art-badge s-ref", String(ref)));
      info.append(h("span", "art-git-msg", String(c.message || "").split("\n")[0]), h("span", "art-muted", [c.author, c.date].filter(Boolean).join(" · ")));
      row.append(g, info);
      return row;
    });
    el.appendChild(list);
    return { copyText: () => view.text };
  }

  async function renderDB(el, view, ctx) {
    const schema = JSON.parse(view.text);
    const src = erMermaid(schema);
    const D = root.ASGDiagram;
    let handle = { copyText: () => view.text };
    if (D) {
      try {
        const svg = await D.mermaidSVG(src);
        const box = h("div");
        el.appendChild(box);
        const dh = D.show(box, svg, { ...view, text: src }, ctx);
        handle = { ...dh, copyText: () => view.text };
      } catch (e) {
        el.appendChild(h("p", "art-note", "The diagram could not be drawn: " + (e?.message || e)));
      }
    }
    const cards = h("div", "art-db");
    for (const t of schema.tables || []) {
      const card = h("details", "art-db-table");
      card.appendChild(h("summary", "", `${t.name} (${(t.columns || []).length})`));
      for (const c of t.columns || []) {
        const r = h("div", "art-db-col");
        r.append(h("code", "", c.name), h("span", "art-muted", [c.type, c.pk ? "PK" : "", c.fk ? "→ " + c.fk : "", c.nullable === false ? "not null" : ""].filter(Boolean).join(" · ")));
        card.appendChild(r);
      }
      cards.appendChild(card);
    }
    el.appendChild(cards);
    return handle;
  }

  const R = root.ASGArtifactRegistry;
  if (R && typeof document !== "undefined") {
    const base = ["expand", "sidepanel", "copy", "source", "export", "retry"];
    R.register({ id: "code.source", type: "code", formats: ["source"], actions: ["expand", "sidepanel", "copy", "export"], render: renderSource });
    R.register({ id: "code.diff", type: "code", formats: ["diff"], actions: base, exports: [{ format: "patch", label: "Patch (.patch)", ext: ".patch" }], render(el, v) { const out = renderDiff(el, v); return { ...out, exportData: async (f) => { if (f === "patch") return { data: v.text, mime: "text/x-patch", ext: ".patch" }; throw new Error(`Cannot export ${f}`); } }; } });
    R.register({ id: "code.log", type: "code", formats: ["log"], actions: base, render: renderLog });
    R.register({ id: "api.http", type: "api", formats: ["http"], actions: base, render: renderHTTP });
    R.register({ id: "api.openapi", type: "api", formats: ["openapi"], actions: base, render: renderOpenAPI });
    R.register({ id: "test.results", type: "test", formats: ["results"], actions: base, render: renderTests });
    R.register({ id: "test.coverage", type: "test", formats: ["coverage"], actions: base, render: renderCoverage });
    R.register({ id: "git.graph", type: "git", formats: ["graph"], actions: base, render: renderGit });
    R.register({ id: "database.schema", type: "database", formats: ["schema"], actions: [...base, "zoom"], exports: [{ format: "svg", label: "ER diagram (SVG)", ext: ".svg" }, { format: "png", label: "ER diagram (PNG)", ext: ".png" }], render: renderDB });
  }

  return { parseDiff, ansi, stripAnsi, logLevel, gitLanes, erMermaid, testSummary, coverageRows };
});
