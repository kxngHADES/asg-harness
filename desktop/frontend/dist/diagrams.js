"use strict";
(() => {
  if (!window.mermaid) return;
  let seq = 0;
  const theme = () => document.documentElement.dataset.theme === "light" ? "default" : "dark";
  mermaid.initialize({ startOnLoad: false, securityLevel: "strict", theme: theme(), htmlLabels: false });
  async function render(root = document) {
    for (const card of root.querySelectorAll(".mermaid-card")) {
      const src = card.querySelector(".mermaid-source");
      if (!src || card.dataset.rendered) continue;
      card.dataset.rendered = "1";
      const code = src.textContent;
      try {
        const out = await mermaid.render(`asg-diagram-${++seq}`, code);
        const view = card.querySelector(".mermaid-view");
        view.innerHTML = out.svg;
        const svg = view.querySelector("svg");
        svg.style.maxWidth = "100%"; svg.style.height = "auto";
        card._svg = out.svg;
      } catch (e) {
        card.dataset.rendered = "";
        src.textContent = code;
        src.hidden = false;
        card.querySelector(".mermaid-view").insertAdjacentHTML("beforeend", '<p class="diagram-error">Diagram could not be rendered. Source is shown above.</p>');
      }
    }
  }
  const observer = new MutationObserver(() => render());
  observer.observe(document.body, { childList: true, subtree: true });
  document.addEventListener("click", async (e) => {
    const btn = e.target.closest("[data-diagram-source],[data-diagram-copy],[data-diagram-svg],[data-diagram-png]");
    if (!btn) return;
    const card = btn.closest(".mermaid-card"), src = card.querySelector(".mermaid-source");
    if (btn.hasAttribute("data-diagram-source")) src.hidden = !src.hidden;
    if (btn.hasAttribute("data-diagram-copy")) await navigator.clipboard.writeText(src.textContent);
    if (btn.hasAttribute("data-diagram-svg") && card._svg) download(card._svg, "diagram.svg", "image/svg+xml");
    if (btn.hasAttribute("data-diagram-png") && card._svg) {
      const url = URL.createObjectURL(new Blob([card._svg], { type: "image/svg+xml" }));
      const img = new Image(); img.onload = () => { const c = document.createElement("canvas"); c.width = img.width; c.height = img.height; c.getContext("2d").drawImage(img, 0, 0); c.toBlob(b => download(b, "diagram.png", "image/png")); URL.revokeObjectURL(url); }; img.src = url;
    }
  });
  function download(data, name, type) { const a = document.createElement("a"); a.href = URL.createObjectURL(new Blob([data], { type })); a.download = name; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 1000); }
})();
