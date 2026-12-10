"use strict";
// A small, safe Vega-Lite renderer. It draws the common single-view charts
// (bar, line, area, point/scatter, tick, pie/donut) from inline data to SVG
// markup it builds itself, with every text escaped. Vega-Lite features it
// doesn't know (layers, facets, transforms, remote data) raise Unsupported,
// and the container falls back to the spec's source.
//
// build(spec, width, theme) → { svg, width, height, marks, legend, title }
// marks[i] = { datum, series, x, y } for tooltips.
(function (root, factory) {
  const api = factory();
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGChart = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function () {
  class Unsupported extends Error {}
  const PALETTE = ["#4c8dff", "#f0a33a", "#4fb878", "#e5677a", "#9b7cf0", "#36b6c2", "#de8a4f", "#94b83a", "#cf6fb3", "#8a94a6"];
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const MARKS = ["bar", "line", "area", "point", "circle", "square", "tick", "arc"];
  const fmtNum = (v, step) => {
    if (!Number.isFinite(v)) return String(v);
    const d = step ? Math.max(0, Math.min(6, -Math.floor(Math.log10(Math.abs(step)) + 1e-9))) : 2;
    return v.toLocaleString("en-US", { maximumFractionDigits: d, minimumFractionDigits: 0 });
  };

  // normalize checks the spec and returns the parts the renderer uses.
  function normalize(spec, maxPoints = 5000) {
    if (!spec || typeof spec !== "object" || Array.isArray(spec)) throw new Unsupported("The chart spec must be a JSON object.");
    for (const k of ["layer", "concat", "hconcat", "vconcat", "facet", "repeat", "transform", "params", "selection"]) {
      if (spec[k] !== undefined) throw new Unsupported(`This chart uses "${k}", which the built-in chart renderer does not draw yet.`);
    }
    const mark = typeof spec.mark === "string" ? { type: spec.mark } : { ...(spec.mark || {}) };
    if (!MARKS.includes(mark.type)) throw new Unsupported(`Mark "${mark.type}" is not supported (supported: ${MARKS.join(", ")}).`);
    const data = spec.data || {};
    if (data.url) throw new Unsupported("Charts that load data from a URL are not drawn (artifacts never fetch from the network). Put the rows in data.values.");
    if (!Array.isArray(data.values)) throw new Unsupported("The chart has no inline data (data.values).");
    if (data.values.length > maxPoints) throw new Unsupported(`The chart has ${data.values.length} data points; the inline limit is ${maxPoints}. Export the data instead.`);
    const values = data.values.map((v) => (v !== null && typeof v === "object" && !Array.isArray(v) ? v : { data: v }));
    const enc = spec.encoding || {};
    for (const ch of Object.keys(enc)) if (enc[ch] && enc[ch].bin) throw new Unsupported("Binned encodings are not drawn by the built-in chart renderer.");
    const title = typeof spec.title === "string" ? spec.title : spec.title && typeof spec.title.text === "string" ? spec.title.text : "";
    return { mark, values, enc, title, height: Number.isFinite(spec.height) ? Math.min(Math.max(spec.height, 80), 1200) : 0, width: Number.isFinite(spec.width) ? spec.width : 0 };
  }

  const fieldOf = (ch) => (ch && typeof ch.field === "string" ? ch.field : "");
  const get = (d, f) => {
    if (!f) return undefined;
    if (f in d) return d[f];
    return f.split(".").reduce((o, k) => (o && typeof o === "object" ? o[k] : undefined), d);
  };
  const isQuant = (ch) => ch && (ch.type === "quantitative" || (!ch.type && ch.aggregate));
  const isTime = (ch) => ch && ch.type === "temporal";
  const title = (ch) => (ch ? ch.title ?? (ch.aggregate ? `${ch.aggregate === "count" ? "Count" : ch.aggregate + " of " + fieldOf(ch)}` : fieldOf(ch)) : "");

  function aggregate(op, vals) {
    const nums = vals.map(Number).filter(Number.isFinite);
    switch (op) {
      case "count": return vals.length;
      case "sum": return nums.reduce((a, b) => a + b, 0);
      case "mean": case "average": return nums.length ? nums.reduce((a, b) => a + b, 0) / nums.length : NaN;
      case "min": return nums.length ? Math.min(...nums) : NaN;
      case "max": return nums.length ? Math.max(...nums) : NaN;
      case "median": { const s = [...nums].sort((a, b) => a - b); const m = s.length >> 1; return s.length ? (s.length % 2 ? s[m] : (s[m - 1] + s[m]) / 2) : NaN; }
      default: throw new Unsupported(`Aggregate "${op}" is not supported.`);
    }
  }

  // nice returns rounded axis bounds and ticks for [lo, hi].
  function nice(lo, hi, count = 5) {
    if (!Number.isFinite(lo) || !Number.isFinite(hi)) return { lo: 0, hi: 1, ticks: [0, 1], step: 1 };
    if (lo === hi) { const d = Math.abs(lo) || 1; lo -= d / 2; hi += d / 2; }
    const raw = (hi - lo) / count;
    const p = Math.pow(10, Math.floor(Math.log10(raw)));
    const step = [1, 2, 2.5, 5, 10].map((m) => m * p).find((s) => s >= raw) || 10 * p;
    const nlo = Math.floor(lo / step + 1e-9) * step, nhi = Math.ceil(hi / step - 1e-9) * step;
    const ticks = [];
    for (let v = nlo; v <= nhi + step / 2; v += step) ticks.push(Math.round(v / step) * step);
    return { lo: nlo, hi: nhi, ticks, step };
  }

  // timeTicks picks ticks on whole units (years, days, hours or minutes)
  // so labels never repeat.
  function timeTicks(lo, hi, count = 5) {
    const span = Math.max(1, hi - lo);
    const units = [60e3, 300e3, 900e3, 3600e3, 6 * 3600e3, 86400e3, 7 * 86400e3, 30 * 86400e3, 365 * 86400e3];
    const step = units.find((u) => span / u <= count) || Math.ceil(span / count / units[8]) * units[8];
    const fmt = (t) => {
      const d = new Date(t);
      if (step >= 365 * 86400e3) return String(d.getUTCFullYear());
      if (step >= 30 * 86400e3) return d.toISOString().slice(0, 7);
      if (step >= 86400e3) return d.toISOString().slice(0, 10);
      return d.toISOString().slice(11, 16);
    };
    const ticks = [];
    if (step >= 30 * 86400e3) {
      const d = new Date(lo);
      const yearly = step >= 365 * 86400e3;
      let y = d.getUTCFullYear(), m = yearly ? 0 : d.getUTCMonth();
      const by = yearly ? Math.max(1, Math.round(step / (365 * 86400e3))) : 1;
      for (let t = Date.UTC(y, m, 1); t <= hi && ticks.length < 50; ) {
        if (t >= lo) ticks.push(t);
        if (yearly) y += by; else if (++m > 11) { m = 0; y++; }
        t = Date.UTC(y, m, 1);
      }
    } else {
      for (let t = Math.ceil(lo / step) * step; t <= hi && ticks.length < 50; t += step) ticks.push(t);
    }
    if (!ticks.length) ticks.push(lo);
    return { ticks, fmt };
  }

  function build(spec, width = 600, theme = {}) {
    const t = { text: theme.text || "#333", muted: theme.muted || "#777", grid: theme.grid || "rgba(128,128,128,.25)", bg: theme.bg || "transparent" };
    const n = normalize(spec);
    const W = Math.max(160, Math.round(n.width && n.width < width ? n.width : width));
    if (n.mark.type === "arc") return arc(n, W, t);
    return cartesian(n, W, t);
  }

  function colorScale(values, ch) {
    const f = fieldOf(ch);
    const domain = [];
    if (f) for (const d of values) { const v = String(get(d, f)); if (!domain.includes(v)) domain.push(v); }
    const range = ch && ch.scale && Array.isArray(ch.scale.range) ? ch.scale.range.filter((c) => /^#[0-9a-f]{3,8}$|^[a-z]+$/i.test(c)) : PALETTE;
    const value = ch && typeof ch.value === "string" && /^#[0-9a-f]{3,8}$|^[a-z]+$/i.test(ch.value) ? ch.value : PALETTE[0];
    return { field: f, domain, color: (k) => (f ? range[domain.indexOf(String(k)) % range.length] : value) };
  }

  function arc(n, W, t) {
    const th = n.enc.theta, col = n.enc.color;
    if (!fieldOf(th) && !(th && th.aggregate === "count")) throw new Unsupported("An arc chart needs a theta field.");
    const cs = colorScale(n.values, col);
    const groups = new Map();
    for (const d of n.values) { const k = cs.field ? String(get(d, cs.field)) : "all"; (groups.get(k) || groups.set(k, []).get(k)).push(d); }
    const slices = [...groups].map(([k, ds]) => ({ key: k, value: th.aggregate ? aggregate(th.aggregate, ds.map((d) => get(d, fieldOf(th)))) : ds.map((d) => Number(get(d, fieldOf(th)))).reduce((a, b) => a + (Number.isFinite(b) ? b : 0), 0), datum: ds.length === 1 ? ds[0] : { [cs.field || "group"]: k, [fieldOf(th) || "count"]: undefined } }));
    for (const s of slices) if (s.datum[fieldOf(th) || "count"] === undefined) s.datum[fieldOf(th) || "count"] = s.value;
    const total = slices.reduce((a, s) => a + Math.max(0, s.value), 0) || 1;
    const H = n.height || 260;
    const legendW = cs.field ? 150 : 0;
    const r = Math.max(30, Math.min((W - legendW) / 2, H / 2) - 10);
    const cx = (W - legendW) / 2, cy = H / 2;
    const inner = Math.min(r - 5, Math.max(0, Number(n.mark.innerRadius) || 0));
    let a0 = -Math.PI / 2;
    const marks = [], parts = [];
    slices.forEach((s, i) => {
      const a1 = a0 + (Math.max(0, s.value) / total) * Math.PI * 2;
      const large = a1 - a0 > Math.PI ? 1 : 0;
      const p = (rad, a) => `${(cx + rad * Math.cos(a)).toFixed(2)},${(cy + rad * Math.sin(a)).toFixed(2)}`;
      const full = a1 - a0 >= Math.PI * 2 - 1e-6;
      const d = full
        ? `M${p(r, a0)}A${r},${r} 0 1 1 ${p(r, a0 + Math.PI)}A${r},${r} 0 1 1 ${p(r, a0)}` + (inner ? `M${p(inner, a0)}A${inner},${inner} 0 1 0 ${p(inner, a0 + Math.PI)}A${inner},${inner} 0 1 0 ${p(inner, a0)}` : "") + "Z"
        : inner ? `M${p(r, a0)}A${r},${r} 0 ${large} 1 ${p(r, a1)}L${p(inner, a1)}A${inner},${inner} 0 ${large} 0 ${p(inner, a0)}Z` : `M${cx},${cy}L${p(r, a0)}A${r},${r} 0 ${large} 1 ${p(r, a1)}Z`;
      parts.push(`<path d="${d}" fill="${esc(cs.color(s.key))}" stroke="${esc(t.bg === "transparent" ? "#fff" : t.bg)}" stroke-width="1" data-i="${i}" fill-rule="evenodd"/>`);
      const mid = (a0 + a1) / 2;
      marks.push({ datum: s.datum, series: s.key, x: cx + (r * 0.7) * Math.cos(mid), y: cy + (r * 0.7) * Math.sin(mid) });
      a0 = a1;
    });
    const legend = cs.field ? cs.domain : [];
    const svg = frame(W, H, t, n.title, parts.join("") + legendSVG(legend, cs, W - legendW + 10, 10, t, col ? title(col) : ""));
    return { svg, width: W, height: H + (n.title ? 24 : 0), marks, legend, title: n.title };
  }

  function legendSVG(domain, cs, x, y, t, head) {
    if (!domain.length) return "";
    let out = head ? `<text x="${x}" y="${y + 10}" font-size="11" font-weight="600" fill="${esc(t.text)}">${esc(head)}</text>` : "";
    const max = 14;
    domain.slice(0, max).forEach((k, i) => {
      const yy = y + 22 + i * 18;
      out += `<rect x="${x}" y="${yy - 9}" width="10" height="10" rx="2" fill="${esc(cs.color(k))}"/><text x="${x + 16}" y="${yy}" font-size="11" fill="${esc(t.text)}">${esc(k.length > 22 ? k.slice(0, 21) + "…" : k)}</text>`;
    });
    if (domain.length > max) out += `<text x="${x}" y="${y + 22 + max * 18}" font-size="11" fill="${esc(t.muted)}">+${domain.length - max} more</text>`;
    return out;
  }

  function frame(W, H, t, ttl, body) {
    const top = ttl ? 24 : 0;
    return `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H + top}" viewBox="0 0 ${W} ${H + top}" font-family="system-ui, -apple-system, 'Segoe UI', sans-serif" role="img">` +
      (t.bg !== "transparent" ? `<rect width="100%" height="100%" fill="${esc(t.bg)}"/>` : "") +
      (ttl ? `<text x="${W / 2}" y="16" text-anchor="middle" font-size="13" font-weight="600" fill="${esc(t.text)}">${esc(ttl)}</text>` : "") +
      `<g transform="translate(0,${top})">${body}</g></svg>`;
  }

  function cartesian(n, W, t) {
    const { enc, mark } = n;
    const xc = enc.x, yc = enc.y;
    if (!xc || !yc) throw new Unsupported("The chart needs both x and y encodings.");
    const type = mark.type === "circle" || mark.type === "square" ? "point" : mark.type;
    const cs = colorScale(n.values, enc.color);
    const xq = isQuant(xc) || isTime(xc), yq = isQuant(yc) || isTime(yc);
    // A bar/area/tick against two continuous fields: treat x as discrete.
    let horizontal = false;
    if (type === "bar" || type === "tick") horizontal = !isQuant(yc) && isQuant(xc);
    const dimCh = horizontal ? yc : xc, valCh = horizontal ? xc : yc;
    const discreteDim = type === "bar" || type === "tick" ? true : !(isQuant(dimCh) || isTime(dimCh));
    if (!(isQuant(valCh) || isTime(valCh)) && !(type === "point")) throw new Unsupported("The value axis must be a quantitative field.");
    // Rows: aggregate when the value channel asks for it.
    let rows;
    if (valCh.aggregate) {
      const groups = new Map();
      for (const d of n.values) {
        const key = JSON.stringify([get(d, fieldOf(dimCh)), cs.field ? get(d, cs.field) : null]);
        (groups.get(key) || groups.set(key, []).get(key)).push(d);
      }
      rows = [...groups].map(([key, ds]) => {
        const [dv, sv] = JSON.parse(key);
        const v = aggregate(valCh.aggregate, ds.map((d) => get(d, fieldOf(valCh))));
        return { dim: dv, val: v, series: cs.field ? String(sv) : "", datum: { [fieldOf(dimCh)]: dv, ...(cs.field ? { [cs.field]: sv } : {}), [title(valCh)]: v } };
      });
    } else {
      rows = n.values.map((d) => ({ dim: get(d, fieldOf(dimCh)), val: isTime(valCh) ? Date.parse(get(d, fieldOf(valCh))) : Number(get(d, fieldOf(valCh))), series: cs.field ? String(get(d, cs.field)) : "", datum: d }));
    }
    rows = rows.filter((r) => Number.isFinite(r.val) || type === "point");
    // Dimension domain.
    let dimDomain;
    const dimTime = isTime(dimCh) && !discreteDim;
    if (discreteDim) {
      dimDomain = [];
      for (const r of rows) { const k = String(r.dim); if (!dimDomain.includes(k)) dimDomain.push(k); }
      const so = dimCh.sort;
      if (so === "ascending" || so === "descending") { dimDomain.sort((a, b) => (isNaN(a) || isNaN(b) ? a.localeCompare(b) : a - b)); if (so === "descending") dimDomain.reverse(); }
    }
    const dimNum = (r) => (dimTime ? Date.parse(r.dim) : Number(r.dim));
    // Stacking (bar/area with a colour field), as Vega-Lite does by default.
    const stack = (type === "bar" || type === "area") && cs.field && valCh.stack !== null && valCh.stack !== false && !enc.xOffset;
    const grouped = type === "bar" && cs.field && !!enc.xOffset;
    if (stack) {
      const acc = new Map();
      for (const r of rows) {
        const k = String(r.dim);
        const base = acc.get(k) || { pos: 0, neg: 0 };
        if (r.val >= 0) { r.v0 = base.pos; r.v1 = base.pos + r.val; base.pos = r.v1; } else { r.v0 = base.neg; r.v1 = base.neg + r.val; base.neg = r.v1; }
        acc.set(k, base);
      }
    } else for (const r of rows) { r.v0 = 0; r.v1 = r.val; }
    // Value scale.
    let lo = Infinity, hi = -Infinity;
    for (const r of rows) { lo = Math.min(lo, r.v0, r.v1); hi = Math.max(hi, r.v0, r.v1); }
    const zero = (valCh.scale && valCh.scale.zero === false) || isTime(valCh) ? false : true;
    if (!rows.length) { lo = 0; hi = 1; }
    if (zero && type !== "line" && type !== "point" || zero && (type === "line" || type === "point") && lo >= 0) lo = Math.min(lo, 0);
    if (zero && hi <= 0) hi = Math.max(hi, 0);
    const vTime = isTime(valCh);
    const vScale = vTime ? (() => { const tt = timeTicks(lo, hi); return { lo, hi, ticks: tt.ticks, fmt: tt.fmt }; })() : (() => { const s = nice(lo, hi); return { ...s, fmt: (v) => fmtNum(v, s.step) }; })();
    // Dimension scale for continuous dims.
    let dScale;
    if (!discreteDim) {
      let a = Infinity, b = -Infinity;
      for (const r of rows) { const v = dimNum(r); if (Number.isFinite(v)) { a = Math.min(a, v); b = Math.max(b, v); } }
      if (!Number.isFinite(a)) { a = 0; b = 1; }
      dScale = dimTime ? (() => { const tt = timeTicks(a, b); return { lo: a, hi: b === a ? a + 1 : b, ticks: tt.ticks, fmt: tt.fmt }; })() : (() => { const s = nice(dimCh.scale && dimCh.scale.zero === true ? Math.min(0, a) : a, b); return { ...s, fmt: (v) => fmtNum(v, s.step) }; })();
    }
    // Layout.
    const H = n.height || 260;
    const valLabels = vScale.ticks.map((v) => vScale.fmt(v));
    const dimLabels = discreteDim ? dimDomain : dScale.ticks.map((v) => dScale.fmt(v));
    const legendW = cs.field ? 140 : 0;
    const charW = 6.2;
    const leftLabels = horizontal ? dimLabels : valLabels;
    const left = Math.min(180, 18 + Math.max(...leftLabels.map((s) => String(s).length), 1) * charW) + 16;
    const plotW = Math.max(60, W - left - (legendW ? 14 : 30) - legendW);
    const bottomLabels = horizontal ? valLabels : dimLabels;
    const slot = plotW / Math.max(1, bottomLabels.length);
    const rotate = !horizontal && discreteDim && Math.max(...bottomLabels.map((s) => String(s).length)) * charW > slot - 4;
    const bottom = rotate ? Math.min(110, 20 + Math.max(...bottomLabels.map((s) => String(s).length)) * charW * 0.75) + 22 : 42;
    const plotH = Math.max(60, H - 12 - bottom);
    const top = 8;
    const sv = (v) => (vScale.hi === vScale.lo ? 0 : (v - vScale.lo) / (vScale.hi - vScale.lo));
    const sd = (v) => (dScale.hi === dScale.lo ? 0.5 : (v - dScale.lo) / (dScale.hi - dScale.lo));
    // position helpers in plot coordinates
    const valPos = (v) => (horizontal ? left + sv(v) * plotW : top + plotH - sv(v) * plotH);
    const band = discreteDim ? (horizontal ? plotH : plotW) / Math.max(1, dimDomain.length) : 0;
    const dimPos = (r) => {
      if (discreteDim) { const i = dimDomain.indexOf(String(r.dim)); return (horizontal ? top : left) + i * band + band / 2; }
      return horizontal ? top + plotH - sd(dimNum(r)) * plotH : left + sd(dimNum(r)) * plotW;
    };
    const parts = [];
    // grid + value axis
    for (const [i, v] of vScale.ticks.entries()) {
      const p = valPos(v);
      if (horizontal) parts.push(`<line x1="${p.toFixed(1)}" x2="${p.toFixed(1)}" y1="${top}" y2="${top + plotH}" stroke="${esc(t.grid)}"/><text x="${p.toFixed(1)}" y="${top + plotH + 16}" text-anchor="middle" font-size="11" fill="${esc(t.muted)}">${esc(valLabels[i])}</text>`);
      else parts.push(`<line x1="${left}" x2="${left + plotW}" y1="${p.toFixed(1)}" y2="${p.toFixed(1)}" stroke="${esc(t.grid)}"/><text x="${left - 6}" y="${(p + 4).toFixed(1)}" text-anchor="end" font-size="11" fill="${esc(t.muted)}">${esc(valLabels[i])}</text>`);
    }
    // dimension axis labels
    if (discreteDim) {
      dimDomain.forEach((k, i) => {
        const c = (horizontal ? top : left) + i * band + band / 2;
        const label = esc(k.length > 28 ? k.slice(0, 27) + "…" : k);
        if (horizontal) parts.push(`<text x="${left - 6}" y="${(c + 4).toFixed(1)}" text-anchor="end" font-size="11" fill="${esc(t.muted)}">${label}</text>`);
        else if (rotate) parts.push(`<text transform="translate(${c.toFixed(1)},${top + plotH + 12}) rotate(-40)" text-anchor="end" font-size="11" fill="${esc(t.muted)}">${label}</text>`);
        else parts.push(`<text x="${c.toFixed(1)}" y="${top + plotH + 16}" text-anchor="middle" font-size="11" fill="${esc(t.muted)}">${label}</text>`);
      });
    } else {
      dScale.ticks.forEach((v, i) => {
        const p = horizontal ? top + plotH - sd(v) * plotH : left + sd(v) * plotW;
        if (horizontal) parts.push(`<text x="${left - 6}" y="${(p + 4).toFixed(1)}" text-anchor="end" font-size="11" fill="${esc(t.muted)}">${esc(dimLabels[i])}</text>`);
        else parts.push(`<line x1="${p.toFixed(1)}" x2="${p.toFixed(1)}" y1="${top + plotH}" y2="${top + plotH + 4}" stroke="${esc(t.muted)}"/><text x="${p.toFixed(1)}" y="${top + plotH + 16}" text-anchor="middle" font-size="11" fill="${esc(t.muted)}">${esc(dimLabels[i])}</text>`);
      });
    }
    // axis lines and titles
    parts.push(`<line x1="${left}" x2="${left + plotW}" y1="${top + plotH}" y2="${top + plotH}" stroke="${esc(t.muted)}"/><line x1="${left}" x2="${left}" y1="${top}" y2="${top + plotH}" stroke="${esc(t.muted)}"/>`);
    const xt = title(xc), yt = title(yc);
    if (xt) parts.push(`<text x="${left + plotW / 2}" y="${top + plotH + bottom - 6}" text-anchor="middle" font-size="11.5" font-weight="600" fill="${esc(t.text)}">${esc(xt)}</text>`);
    if (yt) parts.push(`<text transform="translate(12,${top + plotH / 2}) rotate(-90)" text-anchor="middle" font-size="11.5" font-weight="600" fill="${esc(t.text)}">${esc(yt)}</text>`);
    // marks
    const marks = [];
    const series = cs.field ? cs.domain : [""];
    if (type === "bar" || type === "tick") {
      const inner = band * 0.8;
      rows.forEach((r) => {
        const c = dimPos(r);
        let off = 0, w = inner;
        if (grouped) { const k = series.indexOf(r.series); w = inner / series.length; off = -inner / 2 + k * w + w / 2; }
        const a = valPos(r.v0), b = valPos(r.v1);
        const i = marks.length;
        const fill = esc(cs.color(r.series));
        if (type === "tick") {
          parts.push(horizontal ? `<rect x="${(b - 1).toFixed(1)}" y="${(c + off - w / 2).toFixed(1)}" width="2" height="${w.toFixed(1)}" fill="${fill}" data-i="${i}"/>` : `<rect x="${(c + off - w / 2).toFixed(1)}" y="${(b - 1).toFixed(1)}" width="${w.toFixed(1)}" height="2" fill="${fill}" data-i="${i}"/>`);
        } else if (horizontal) parts.push(`<rect x="${Math.min(a, b).toFixed(1)}" y="${(c + off - w / 2).toFixed(1)}" width="${Math.abs(b - a).toFixed(1)}" height="${w.toFixed(1)}" fill="${fill}" data-i="${i}"/>`);
        else parts.push(`<rect x="${(c + off - w / 2).toFixed(1)}" y="${Math.min(a, b).toFixed(1)}" width="${w.toFixed(1)}" height="${Math.abs(b - a).toFixed(1)}" fill="${fill}" data-i="${i}"/>`);
        marks.push({ datum: r.datum, series: r.series, x: horizontal ? b : c + off, y: horizontal ? c + off : b });
      });
    } else {
      for (const sName of series) {
        const pts = rows.filter((r) => r.series === sName).map((r) => ({ r, x: dimPos(r), y: valPos(r.v1), y0: valPos(r.v0) })).filter((p) => Number.isFinite(p.x) && Number.isFinite(p.y));
        if (type !== "point" && !discreteDim) pts.sort((a, b) => a.x - b.x);
        const color = esc(cs.color(sName));
        if (type === "line" && pts.length) parts.push(`<path d="${pts.map((p, i) => `${i ? "L" : "M"}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join("")}" fill="none" stroke="${color}" stroke-width="2" stroke-linejoin="round"/>`);
        if (type === "area" && pts.length) parts.push(`<path d="${pts.map((p, i) => `${i ? "L" : "M"}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join("")}${[...pts].reverse().map((p) => `L${p.x.toFixed(1)},${p.y0.toFixed(1)}`).join("")}Z" fill="${color}" fill-opacity="0.55" stroke="${color}" stroke-width="1.5"/>`);
        for (const p of pts) {
          const i = marks.length;
          const show = type === "point" || mark.point;
          const size = enc.size && fieldOf(enc.size) ? 3 + Math.sqrt(Math.max(0, Number(get(p.r.datum, fieldOf(enc.size))) || 0)) : 4;
          parts.push(`<circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="${show ? Math.min(14, size).toFixed(1) : 6}" fill="${show ? color : "transparent"}" fill-opacity="${show ? 0.8 : 0}" data-i="${i}"/>`);
          marks.push({ datum: p.r.datum, series: p.r.series, x: p.x, y: p.y });
        }
      }
    }
    if (cs.field) parts.push(legendSVG(cs.domain, cs, W - legendW + 10, top, t, title(enc.color)));
    return { svg: frame(W, H, t, n.title, parts.join("")), width: W, height: H + (n.title ? 24 : 0), marks, legend: cs.domain, title: n.title };
  }

  // tooltipFields lists [label, value] pairs for a mark's datum, following
  // encoding.tooltip when given.
  function tooltipFields(spec, datum) {
    const tt = spec.encoding && spec.encoding.tooltip;
    const list = Array.isArray(tt) ? tt : tt && typeof tt === "object" ? [tt] : null;
    if (list) return list.filter((c) => c && c.field).map((c) => [c.title || c.field, get(datum, c.field)]);
    return Object.keys(datum).slice(0, 12).map((k) => [k, datum[k]]);
  }

  return { build, normalize, nice, aggregate, tooltipFields, Unsupported, PALETTE };
});
