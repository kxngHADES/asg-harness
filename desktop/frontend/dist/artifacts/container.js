"use strict";
// The inline artifact container: one consistent frame (title, actions,
// loading / empty / error states) around whichever renderer the registry
// picks. It is used in the chat and, with mode "sidepanel", in the panel.
(function (root, factory) {
  const api = factory(root);
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGArtifactContainer = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function (root) {
  const TYPE_LABELS = { diagram: "Diagram", chart: "Chart", table: "Table", document: "Document", code: "Code", media: "Media", data: "Data", api: "API", test: "Tests", git: "Git", database: "Database" };
  const TYPE_ICONS = { diagram: "shapes", chart: "data", table: "table", document: "document", code: "code", media: "image", data: "data", api: "globe", test: "check", git: "branch", database: "drive" };
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const ico = (n, cls = "sm") => (typeof root.icon === "function" ? root.icon(n, cls) : "");
  let seq = 0;

  // actionsFor decides which controls to show: only the ones the renderer
  // declares and the host can carry out.
  function actionsFor(renderer, view, handle, ctx, mode) {
    const has = (a) => renderer.actions.includes(a);
    const exports = exportsFor(renderer, view);
    return {
      expand: has("expand") && mode === "inline",
      sidepanel: has("sidepanel") && mode === "inline" && renderer.modes.includes("sidepanel") && typeof ctx.openPanel === "function",
      copy: has("copy") && !!(handle?.copyText || view.text),
      source: has("source") && !!view.text && renderer.id !== "source",
      export: has("export") && exports.length > 0 && typeof ctx.exportArtifact === "function",
      zoom: has("zoom") && !!handle?.zoom,
      exports,
    };
  }

  // exportsFor merges server-side exports (view.exports) with the ones the
  // renderer can make from what it drew. Server formats win on clashes.
  function exportsFor(renderer, view) {
    const out = [];
    const seen = new Set();
    for (const e of view.exports || []) if (!seen.has(e.format)) { seen.add(e.format); out.push({ ...e, client: false }); }
    for (const e of renderer.exports || []) if (!seen.has(e.format)) { seen.add(e.format); out.push({ ...e, client: true }); }
    return out;
  }

  function subtitle(view, ref) {
    const t = view.type || ref.type || "";
    const bits = [TYPE_LABELS[t] || t || "Artifact"];
    if (view.format || ref.format) bits.push(view.format || ref.format);
    if ((view.revision || ref.revision) > 1) bits.push(`revision ${view.revision || ref.revision}`);
    return bits.join(" · ");
  }

  function button(act, label, iconName, extra = "") {
    return `<button type="button" class="art-btn" data-art-act="${act}" aria-label="${esc(label)}" title="${esc(label)}" ${extra}>${ico(iconName)}<span>${esc(label)}</span></button>`;
  }

  // mount builds the container for view inside holder. ctx: { sid, mode,
  // openPanel(ref), exportArtifact(view, target, handle), openURL, toast }.
  function mount(holder, ref, view, ctx = {}) {
    const mode = ctx.mode || "inline";
    const id = `art-${++seq}`;
    const sec = document.createElement("section");
    sec.className = `artifact art-${mode}`;
    sec.dataset.state = "loading";
    sec.setAttribute("aria-label", `${TYPE_LABELS[view.type || ref.type] || "Artifact"}: ${view.title || ref.title || "untitled"}`);
    sec.innerHTML = `
      <header class="art-head">
        <span class="art-ico" aria-hidden="true">${ico(TYPE_ICONS[view.type || ref.type] || "artifact", "")}</span>
        <div class="art-t"><b class="art-title"></b><span class="art-sub"></span></div>
        <div class="art-actions" role="toolbar" aria-label="Artifact actions"></div>
      </header>
      <div class="art-body" id="${id}-body"><div class="art-loading" role="status">${ico("refresh", "sm spin-i")}<span>Loading artifact…</span></div></div>
      <div class="art-live" role="status" aria-live="polite"></div>`;
    sec.querySelector(".art-title").textContent = view.title || ref.title || "Untitled artifact";
    sec.querySelector(".art-sub").textContent = subtitle(view, ref);
    holder.replaceChildren(sec);
    const body = sec.querySelector(".art-body");
    const bar = sec.querySelector(".art-actions");
    const live = sec.querySelector(".art-live");
    const announce = (t) => { live.textContent = ""; setTimeout(() => (live.textContent = t), 30); };
    const st = { renderer: null, handle: null, showingSource: false, collapsed: false, error: null, route: null, showHere: false };

    wire();
    const notOK = view.state !== "ok";
    if (notOK) return showState(), sec;

    const registry = root.ASGArtifactRegistry;
    st.renderer = registry ? registry.resolve(view.type, view.format, view.schema_version) : null;
    draw();
    return sec;

    function showState() {
      sec.dataset.state = view.state || "error";
      const title = { missing: "Artifact not available", deleted: "Artifact deleted", rejected: "Artifact could not be shown", error: "Artifact could not be loaded" }[view.state] || "Artifact could not be shown";
      body.innerHTML = `<div class="art-msg ${view.state === "rejected" || view.state === "error" ? "err" : ""}">${ico(view.state === "deleted" ? "trash" : "alert", "sm")}<div><b>${esc(title)}</b><p></p></div></div>`;
      body.querySelector("p").textContent = view.message || "";
      if (view.state === "rejected" && view.text) {
        body.appendChild(root.ASGSafe ? root.ASGSafe.pre(view.text, "art-source") : Object.assign(document.createElement("pre"), { textContent: view.text }));
        st.handle = { copyText: () => view.text };
        renderBar({ copy: true });
      } else if (view.state === "error") {
        renderBar({ retry: true });
      } else renderBar({});
    }

    async function draw() {
      st.error = null;
      sec.dataset.state = "loading";
      if (st.handle?.destroy) try { st.handle.destroy(); } catch {}
      const r = st.renderer;
      const empty = !view.text && !view.data && !view.media && !view.frame && !view.html;
      if (empty) {
        sec.dataset.state = "empty";
        body.innerHTML = `<div class="art-msg">${ico("info", "sm")}<div><b>This artifact is empty</b></div></div>`;
        return renderBar({});
      }
      // Routing applies to the chat only; the side panel always renders.
      const route = root.ASGRoute ? root.ASGRoute.decide(view, r, { panel: typeof ctx.openPanel === "function" }) : { mode: "inline", reason: "" };
      st.route = route;
      sec.dataset.route = route.mode;
      if (mode === "inline" && !st.showHere && (route.mode === "sidepanel" || route.mode === "attachment")) return drawCard(route, r);
      const target = document.createElement("div");
      target.className = `art-render art-r-${(r?.id || "source").replace(/[^a-z0-9-]/gi, "-")}`;
      const res = await registry.renderInto(target, view, { ...ctx, mode, interactive: route.mode === "interactive", container: sec, theme: document.documentElement.dataset.theme }, r);
      st.handle = res.handle;
      body.replaceChildren();
      if (res.error) {
        st.error = res.error;
        sec.dataset.state = "error";
        const m = document.createElement("div");
        m.className = "art-msg err";
        m.innerHTML = `${ico("alert", "sm")}<div><b>The ${esc(res.failed?.id || "renderer")} view failed, so the source is shown</b><p></p></div>`;
        m.querySelector("p").textContent = String(res.error?.message || res.error);
        body.appendChild(m);
        announce("Artifact could not be rendered; showing its source.");
      } else sec.dataset.state = "ready";
      if (mode === "inline" && route.reason && route.mode === "inline") {
        const n = document.createElement("p");
        n.className = "art-note small art-route-note";
        n.textContent = route.reason;
        body.appendChild(n);
      }
      body.appendChild(target);
      renderBar(actionsFor(res.renderer, view, st.handle, ctx, mode), !!res.error);
    }

    // drawCard shows a compact card in place of the full view: for
    // artifacts routed to the side panel, and for attachments.
    function drawCard(route, r) {
      sec.dataset.state = "ready";
      const card = document.createElement("div");
      card.className = `art-route art-route-${route.mode}`;
      const m = view.media;
      const info = [];
      if (route.mode === "attachment" && m) info.push(m.media_type || "File", m.size_bytes && root.ASGMedia ? root.ASGMedia.size(m.size_bytes) : "");
      if (view.summary) info.push(view.summary);
      const p = document.createElement("p");
      p.textContent = info.filter(Boolean).join(" · ") || (route.mode === "sidepanel" ? "Opens in the side panel." : "A file to export.");
      card.appendChild(p);
      if (route.reason) {
        const why = document.createElement("p");
        why.className = "art-muted";
        why.textContent = route.reason;
        card.appendChild(why);
      }
      const row = document.createElement("div");
      row.className = "art-route-btns";
      const canPanel = r && r.modes.includes("sidepanel") && typeof ctx.openPanel === "function" && !(m && !m.previewable);
      const canHere = r && r.id !== "source" && !(m && !m.previewable);
      if (canPanel) row.insertAdjacentHTML("beforeend", `<button type="button" class="art-btn primary" data-art-route="panel">${ico("panel")}<span>Open in side panel</span></button>`);
      if (canHere) row.insertAdjacentHTML("beforeend", `<button type="button" class="art-btn" data-art-route="here">${ico("eye")}<span>${route.mode === "attachment" ? "Show preview" : "Show here"}</span></button>`);
      if (row.children.length) card.appendChild(row);
      body.replaceChildren(card);
      row.addEventListener("click", (e) => {
        const b = e.target.closest("[data-art-route]");
        if (!b) return;
        e.stopPropagation();
        if (b.dataset.artRoute === "panel") ctx.openPanel(ref, view);
        else { st.showHere = true; draw(); }
      });
      const a = r ? actionsFor(r, view, null, ctx, mode) : { exports: [] };
      renderBar({ ...a, source: false, zoom: false, sidepanel: false, copy: a.copy && route.mode !== "attachment" });
    }

    function renderBar(a, retry) {
      const b = [];
      if (a.retry || retry) b.push(button("retry", "Retry", "refresh"));
      if (a.zoom) b.push(button("zoom-out", "Zoom out", "minus"), button("zoom-reset", "Reset zoom", "refresh"), button("zoom-in", "Zoom in", "plus"));
      if (a.source) b.push(button("source", st.showingSource ? "Show preview" : "Show source", st.showingSource ? "eye" : "fileCode", `aria-pressed="${st.showingSource}"`));
      if (a.copy) b.push(button("copy", "Copy", "copy"));
      if (a.export) b.push(button("export", "Export", "download", `aria-haspopup="menu" aria-expanded="false"`));
      if (a.sidepanel) b.push(button("sidepanel", "Open in side panel", "panel"));
      if (typeof ctx.onClose === "function") b.push(button("close", "Close", "x"));
      if (a.expand) b.push(button("expand", st.collapsed ? "Expand" : "Collapse", st.collapsed ? "chevRight" : "chevDown", `aria-expanded="${!st.collapsed}" aria-controls="${id}-body"`));
      bar.innerHTML = b.join("");
      st.actions = a;
      const btns = [...bar.querySelectorAll("button")];
      btns.forEach((x, i) => (x.tabIndex = i === 0 ? 0 : -1));
    }

    function toggleSource() {
      st.showingSource = !st.showingSource;
      const rend = body.querySelector(".art-render");
      let src = body.querySelector(".art-source-view");
      if (st.showingSource) {
        if (!src) {
          src = root.ASGSafe ? root.ASGSafe.pre(view.text, "art-source art-source-view") : Object.assign(document.createElement("pre"), { className: "art-source art-source-view", textContent: view.text });
          body.appendChild(src);
        }
        src.hidden = false;
        if (rend) rend.hidden = true;
      } else {
        if (src) src.hidden = true;
        if (rend) rend.hidden = false;
      }
      renderBar(st.actions);
      bar.querySelector('[data-art-act="source"]')?.focus();
    }

    function exportMenu(btn) {
      closeMenus();
      const m = document.createElement("div");
      m.className = "art-menu";
      m.setAttribute("role", "menu");
      m.innerHTML = st.actions.exports.map((e, i) => `<button type="button" role="menuitem" tabindex="-1" data-i="${i}"${e.warning ? ` title="${esc(e.warning)}" aria-description="${esc(e.warning)}"` : ""}>${esc(e.label)}${e.lossy ? ' <span class="art-lossy">may lose data</span>' : ""}</button>`).join("");
      btn.after(m);
      btn.setAttribute("aria-expanded", "true");
      const items = [...m.querySelectorAll("button")];
      items[0]?.focus();
      m.addEventListener("keydown", (e) => {
        const i = items.indexOf(document.activeElement);
        if (e.key === "ArrowDown") { e.preventDefault(); items[(i + 1) % items.length].focus(); }
        if (e.key === "ArrowUp") { e.preventDefault(); items[(i - 1 + items.length) % items.length].focus(); }
        if (e.key === "Escape" || e.key === "Tab") { e.preventDefault(); closeMenus(); btn.focus(); }
      });
      m.addEventListener("click", async (e) => {
        const it = e.target.closest("[data-i]");
        if (!it) return;
        const target = st.actions.exports[+it.dataset.i];
        closeMenus();
        btn.focus();
        try {
          const done = await ctx.exportArtifact(view, target, st.handle);
          if (done) announce(`Exported ${target.label}`);
        } catch (err) {
          announce("Export failed");
          ctx.toast?.(`Export failed: ${err?.message || err}`, "err");
        }
      });
    }

    function closeMenus() {
      sec.querySelectorAll(".art-menu").forEach((m) => m.remove());
      sec.querySelector('[data-art-act="export"]')?.setAttribute("aria-expanded", "false");
    }

    // wire attaches the toolbar handlers. It runs before mount returns.
    function wire() {
      sec.addEventListener("click", async (e) => {
        const b = e.target.closest("[data-art-act]");
        if (!b || !sec.contains(b)) return;
        e.stopPropagation();
        const act = b.dataset.artAct;
        if (act === "expand") {
          st.collapsed = !st.collapsed;
          sec.classList.toggle("collapsed", st.collapsed);
          body.hidden = st.collapsed;
          renderBar(st.actions);
          bar.querySelector('[data-art-act="expand"]')?.focus();
        } else if (act === "source") toggleSource();
        else if (act === "copy") {
          const text = st.handle?.copyText ? await st.handle.copyText() : view.text;
          try { await navigator.clipboard.writeText(text || ""); announce("Copied"); ctx.toast?.("Copied"); } catch { announce("Copy failed"); }
        } else if (act === "export") {
          if (sec.querySelector(".art-menu")) closeMenus();
          else exportMenu(b);
        } else if (act === "sidepanel") ctx.openPanel(ref, view);
        else if (act === "close") ctx.onClose();
        else if (act === "retry") {
          if (view.state !== "ok" && ctx.reload) return ctx.reload(ref);
          draw();
        } else if (act.startsWith("zoom-")) st.handle?.zoom?.(act.slice(5));
      });
      // Roving focus in the toolbar: arrows move between controls.
      bar.addEventListener("keydown", (e) => {
        if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
        const btns = [...bar.querySelectorAll("button")];
        let i = btns.indexOf(document.activeElement);
        if (i < 0) return;
        e.preventDefault();
        i = e.key === "Home" ? 0 : e.key === "End" ? btns.length - 1 : (i + (e.key === "ArrowRight" ? 1 : -1) + btns.length) % btns.length;
        btns.forEach((x, j) => (x.tabIndex = j === i ? 0 : -1));
        btns[i].focus();
      });
    }
  }

  // One listener closes any open export menu when the click lands outside
  // its container.
  if (typeof document !== "undefined" && document.addEventListener) {
    document.addEventListener("click", (e) => {
      for (const m of document.querySelectorAll(".artifact .art-menu")) {
        const sec = m.closest(".artifact");
        if (sec.contains(e.target)) continue;
        m.remove();
        sec.querySelector('[data-art-act="export"]')?.setAttribute("aria-expanded", "false");
      }
    });
  }

  return { mount, actionsFor, exportsFor, subtitle, TYPE_LABELS };
});
