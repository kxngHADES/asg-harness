# Artifact renderers

How the desktop app shows structured artifacts (the ones made with the
`artifact.*` tools, see [artifacts.md](artifacts.md)) inside the chat, and how
to write a new renderer.

## Security model

Artifact content is written by a model. Treat every byte of it as hostile,
even when the conversation looks harmless: a prompt-injected web page can make
the model write any payload it wants.

The desktop UI runs with privileged access to the Go backend
(`window.go.main.App`), which can read files, run tools and change settings.
The rule that follows from that is simple: **artifact content never runs in
the app's document.**

### Layers

| Layer | Where | What it does |
|---|---|---|
| Validation | `artifacts.Prepare` (Go) | Re-validates the envelope and content against the declared type and format before anything is rendered. Content that fails comes back with `state: "rejected"` and only as `text`, which renderers must show as escaped source. |
| Sanitising | `artifacts.SanitizeSVG`, `IsolatedHTML`, `BlockRemoteImages` | SVG keeps only known SVG elements; event handlers, scripts, `foreignObject`, animation, external `href`s and CSS that imports or fetches are removed. HTML documents lose `<script>`, refresh/CSP `<meta>` and `<base>`, and get `RendererCSP` as the first thing in `<head>`. Rendered Markdown has remote `<img>`s replaced by links. |
| Isolation | `ASGSafe` (`frontend/dist/artifacts/safe.js`) | SVG (including Mermaid output) is shown through `<img>`, where scripts never run. HTML is shown in an `<iframe sandbox="">` (no scripts, forms, popups, top navigation or same-origin access) with the `csp` attribute set to `RENDERER_CSP`. |
| Serving files | `App.artifactFiles` (`/asg-artifact/<session>/<id>`) | Serves only files that belong to the named session's conversation, with `Content-Security-Policy: sandbox; default-src 'none'…`, `nosniff` and `no-store`. External `content_ref` URIs are never fetched. |
| Limits | `artifacts.RenderLimits`, `ASGSafe.LIMITS` | At most 2 MiB of text goes to the UI, media over 50 MiB is not previewed, renderers are abandoned after 8 s, and large tables, logs, trees and charts are paged or capped. |

### Policies

- **Scripts**: never. No renderer may `eval`, use `new Function`, or put
  artifact content into `innerHTML` unescaped. Use `textContent`, `ASGSafe.esc`
  or the elements `ASGSafe` builds.
- **Links**: `ASGSafe.safeLink` allows `http`, `https` and `mailto` only. They
  open in the system browser through `App.OpenURL`, never inside the app.
- **Images**: inline `data:image/png|jpeg|gif|webp` only, or a stored file
  served by `/asg-artifact/`. Remote images are not loaded (no tracking pixels).
- **Fonts and stylesheets**: none from the network. Frames allow inline styles
  and `data:` fonts.
- **Embedded resources** (`<iframe>`, `<object>`, `<embed>`): never inside SVG;
  inside HTML artifacts the frame's CSP blocks them.
- **Media**: audio and video never autoplay, and use `preload="metadata"`.
- **Fallback**: when content is rejected, too large, or a renderer throws or
  times out, the container shows the title, the reason and the escaped source,
  with Copy and Export still available.

### Checklist for a new renderer

1. Read only the fields of the `View` you need; never assume content is valid
   unless `state === "ok"`.
2. Build DOM with `document.createElement` and `textContent`. If you need
   markup, take it from `view.html` (made safe in Go) or escape every value.
3. Show SVG with `ASGSafe.svgImage`, documents with `ASGSafe.frame`.
4. Respect `ASGSafe.LIMITS`; page or cap anything that grows with the data.
5. Never execute what you show: a code, command or diff artifact is displayed,
   not run.
6. Add tests for hostile input to `frontend/test/` and, for Go-side changes,
   to `internal/artifacts/security_test.go`.
