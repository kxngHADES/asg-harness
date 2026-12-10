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

## Artifacts in conversations

An assistant turn refers to artifacts through its artifact tool calls. There is
no separate reference store: `artifacts.RefsFromResult` reads the tool result
already saved in the conversation history and returns a `Ref`:

```json
{ "id": "art_…", "action": "created", "revision": 1, "turn": 3,
  "tool_call_id": "call_1", "type": "diagram", "format": "mermaid",
  "title": "Login flow", "display": "inline" }
```

- `created`, `exists`, `updated` and `unchanged` results produce a ref;
  `get`, `list`, `export`, `delete` and failed calls don't.
- Because refs come from the history, they survive saving, loading, exporting
  and syncing (the phone bridge sends the same transcript items), and older
  conversations need no migration. They simply have no refs.
- The desktop puts refs on each tool item (`ToolItem.refs`, and the live
  `tool_end` event). The transcript draws the artifact right after the tool
  call, inside the assistant turn that made it, with the model's text around
  it unchanged. One response can make any number of artifacts.
- An artifact that is updated later is drawn in full only at its latest
  reference. Earlier places show "was updated later in this chat", because
  storage keeps only the current revision.
- The UI resolves a ref with `App.ArtifactView(session, id)`. A ref that can't
  be resolved still shows a card: `missing` (purged, or another
  conversation's), `deleted`, or `error`, using the title saved in the ref.
- Ordinary Markdown, code blocks, Mermaid fences and the file-based HTML side
  panel are untouched. They don't go through refs.

## Writing a renderer

Renderers live in `desktop/frontend/dist/artifacts/renderers/` and register
themselves with `ASGArtifactRegistry` (`artifacts/registry.js`). Adding one
needs no change to the chat transcript or the container: add the script to
`index.html` and register it.

```js
ASGArtifactRegistry.register({
  id: "chart.vega-lite",           // unique id
  type: "chart",                   // artifact type
  formats: ["vega-lite"],          // formats it handles; ["*"] = any format of the type
  payload: 1,                      // envelope major version it understands
  modes: ["inline", "sidepanel"],  // presentations it supports (see "Display routing")
  interactive: false,              // an interactive component (subject to routing rules)
  actions: ["expand", "sidepanel", "copy", "source", "export", "retry"],
  exports: [{ format: "png", label: "PNG image", ext: ".png" }], // made in the browser
  render(el, view, ctx) {
    // Draw view into el. May return a promise.
    return {
      copyText: () => view.text,                   // what Copy copies
      exportData: async (format) => ({ data, mime, ext }), // for the exports above
      destroy: () => {},                           // stop observers/timers
    };
  },
});
```

| Field | Meaning |
|---|---|
| `id` | Unique. Registering the same `type/format` again replaces the earlier renderer, so a later script can override a built-in one. |
| `type`, `formats` | What it renders. Lookup order: exact `type/format`, then `type/*`, then the source fallback. |
| `payload` | The schema major version it understands. A `2.x` envelope never reaches a `payload: 1` renderer; it gets the fallback. |
| `modes` | `inline`, `sidepanel`, `attachment`, `interactive`. Used by display routing. Default: inline and side panel. |
| `actions` | Container controls to show: `expand`, `sidepanel`, `copy`, `source`, `export`, `retry`, `zoom`. Default: all but zoom. |
| `exports` | Client-side exports (`{format, label, ext, lossy?, warning?}`) it can produce from what it drew. Server-side exports come from `view.exports`. |
| `render(el, view, ctx)` | Draws into `el`. `ctx` has `sid`, `mode` (`inline` or `sidepanel`), `theme` and `openURL`. |

### Lifecycle and errors

1. The container resolves the renderer from `view.type`, `view.format` and
   `view.schema_version`.
2. It shows a loading state, then calls `render` through
   `ASGArtifactRegistry.renderInto`.
3. If `render` throws, rejects or runs past `ASGSafe.LIMITS.renderMs` (8 s),
   the content is drawn by the source fallback instead and the container shows
   the error with a Retry button. The rest of the chat is unaffected.
4. When the view changes (a new revision) or the artifact is moved to the side
   panel, `destroy()` is called on the old handle.

Only `view.state === "ok"` reaches a renderer. Rejected, missing, deleted and
error states are handled by the container.

## The artifact container

`ASGArtifactContainer.mount(holder, ref, view, ctx)` (`artifacts/container.js`)
draws the frame every artifact shares, in the chat (`ctx.mode = "inline"`) and
in the side panel (`"sidepanel"`):

- **Header**: type icon, title, `type · format · revision`, and a toolbar.
- **Controls**: Retry, Zoom, Show source / Show preview, Copy, Export (menu),
  Open in side panel, Collapse / Expand, and Close (in the panel). A control is
  shown only if the renderer lists it in `actions` and the host can do it.
  Export is shown only when there is at least one export target.
- **States** (`data-state`): `loading`, `ready`, `empty`, `error` (the renderer
  failed: the message, the source and Retry), `rejected` (validation failed:
  the reason and escaped source), `missing` and `deleted` (a dashed card with
  the saved title).
- **Accessibility**: the container is a labelled region. The toolbar uses
  roving focus (arrow keys, Home, End). The export menu is a `role="menu"` with
  arrow keys and Escape. Collapse sets `aria-expanded` and `aria-controls`.
  Results such as "Copied" are announced in a polite live region.
- **Layout**: a CSS container query hides button labels when the chat column
  is narrower than 560 px, leaving icons with `aria-label`s. Colours come from
  the theme variables, so light and dark both work. Inline bodies scroll after
  560 px; the side panel uses the full height.
- The file-based artifact panel (HTML pages, PDFs and images captured from
  `write_file`) is separate and unchanged.

## Built-in renderers

### Diagrams (`renderers/diagram.js`)

| Format | Renderer | Notes |
|---|---|---|
| `diagram/mermaid` | `diagram.mermaid` | Flowcharts, sequence, class, ER, state, Gantt, user journey and mind map diagrams (examples in `internal/artifacts/testdata/diagrams/`), plus anything else the bundled Mermaid 11 supports. Rendered with `securityLevel: "strict"`, then shown as an `<img>`. Redrawn when the theme changes. |
| `diagram/svg` | `diagram.svg` | The sanitised SVG from the Go side, shown as an `<img>`. Says what sanitising removed. |
| `diagram/dot` | source fallback | No Graphviz renderer is bundled yet. |

- **Zoom and pan** (`artifacts/panzoom.js`): toolbar buttons; Ctrl/⌘ + wheel
  zooms at the pointer; drag to pan; when the diagram is focused, `+`, `-`,
  `0` and the arrow keys. A plain wheel still scrolls the chat. Diagrams start
  scaled to fit the width, never enlarged.
- **Source**: Show source / Copy.
- **Export**: SVG and PNG are made in the browser (`exports`). The PNG has the
  theme's background so it reads well outside the app. The native `.mmd` file
  and the JSON envelope come from the server.
- **Errors**: invalid syntax, a diagram over 50,000 characters, or one that
  takes more than 8 s shows the error with the source and Retry.

### Charts, tables and structured data

| Format | Renderer | Notes |
|---|---|---|
| `chart/vega-lite` | `chart.vega-lite` (`chartcore.js`) | A built-in, dependency-free Vega-Lite subset: `bar` (vertical, horizontal, stacked by colour, grouped with `xOffset`), `line` (with `point`), `area`, `point`/`circle`/`square` (scatter, `size`), `tick` and `arc` (pie and donut via `innerRadius`). Encodings `x`, `y`, `color`, `theta`, `size` and `tooltip`, with types `quantitative`, `nominal`, `ordinal` and `temporal`, `aggregate` (count, sum, mean, median, min, max), `sort`, `scale.zero` and `title`. Data must be inline (`data.values`, up to 5,000 points); `data.url` is never fetched. Layers, facets, concat, transforms, params and bins are reported as unsupported, and the spec is shown as source. |
| `table/json`, `table/csv`, `table/markdown` | `table` | Sort by any column (numeric columns sort numerically, empty cells last, `aria-sort`), filter rows, 100 rows per page. CSV and Markdown tables are parsed in Go into text cells. JSON tables are parsed with `ASGJson`, so `12345678901234567890` and `0.10` show exactly as written. |
| `data/json`, `data/yaml` | `data.tree` | A collapsible tree. Children are drawn when a node opens, 200 at a time. YAML is converted to JSON in Go (`artifacts.YAMLToJSON`: exact numbers, merge keys, bounded alias expansion) and shown the same way. Show source shows the original. |

Charts are SVG that `chartcore.js` builds itself, with every value escaped,
in theme colours. They redraw when the container is resized or the theme
changes, show a tooltip on hover, and can be read with the arrow keys once
focused. The schema version is **1.2**, which added the `data/json` and
`data/yaml` formats.

### Developer artifacts

All of these only display content. Nothing is run: a diff is not applied, a
command in a log is not executed, and an HTTP exchange is not sent again.

| Format | Renderer | Content |
|---|---|---|
| `code/source` | `code.source` | Highlighted in Go (chroma); set `metadata.language`. |
| `code/diff` | `code.diff` | Unified diff, split into files and hunks, with old/new line numbers, +/− counts and coloured add/remove rows (also marked for screen readers). Files over 5 start collapsed; 400 lines are drawn at a time. Exports `.patch`. |
| `code/log` | `code.log` | Terminal output. ANSI colours are kept; other escape codes are removed. Search, an error/warning filter, line numbers, 500 lines at a time. |
| `api/http` | `api.http` | `{"request": {"method", "url", "headers", "body"}, "response": {"status", "status_text", "duration_ms", "headers", "body"}}`. Bodies keep exact numbers. |
| `api/openapi` | `api.openapi` | OpenAPI 3 or Swagger 2 as YAML or JSON (converted to JSON in Go). Operations are grouped by their first tag, with parameters and responses. |
| `test/results` | `test.results` | `{"tests": [{"name", "status": passed\|failed\|skipped\|error, "duration_ms", "file", "message", "output"}], "summary": {"duration_ms"}}`. Failures are listed first and opened. |
| `test/coverage` | `test.coverage` | `{"files": [{"path", "covered", "total"} or {"path", "percent"}], "total": {...}}`. Lowest coverage first. |
| `git/graph` | `git.graph` | `{"commits": [{"id", "message", "parents", "author", "date", "refs"}]}`, newest first, drawn with branch lanes like `git log --graph`. |
| `database/schema` | `database.schema` | `{"tables": [{"name", "columns": [{"name", "type", "pk", "fk": "table.column", "nullable"}]}], "relations": [...]}`, drawn as a Mermaid ER diagram plus a list of tables. |

### Media and documents

| Format | Renderer | Behaviour |
|---|---|---|
| `media/reference` image | `media` | A lazy thumbnail (up to 320 px high). Click or Enter opens a full-size view in a modal dialog; Escape closes it and focus goes back. `metadata.alt` sets the alt text. |
| `media/reference` audio, video | `media` | Native players with controls. They never autoplay and only preload metadata, so a large file costs nothing until it is played. Video can use `metadata.poster_id` (an image artifact). |
| `media/reference` PDF | `media` | The first page is shown in a 360 px frame with a button that opens the full document in the side panel. |
| `document/markdown` | `document` | Rendered in Go (raw HTML dropped, remote images blocked). Links open through `safeLink`. |
| `document/text` | `document` | Shown as text with its spacing kept. |
| `document/html` | `document` | An `iframe sandbox=""` with the renderer CSP: no script, no forms, no remote loads. |

Files are loaded only from the app's own `/asg-artifact/<session>/<id>` route,
and only when `view.media.previewable` is true: the type is in the preview
list, the bytes are in artifact storage, and the size is under
`MaxMediaBytes` (50 MiB). Anything else (for example `image/tiff`, a file
that was never copied into storage, or a 2 GB video) gets a card that says
why there is no preview. Downloading is always the Export menu, separate from
previewing.

**Captions and transcripts** come from separate artifacts, named in metadata:

- `metadata.captions_id`: a `document/text` artifact holding WebVTT. It is
  attached as a default `<track kind="captions">` through a `blob:` URL.
- `metadata.transcript_id` (a `document/text` or `document/markdown`
  artifact), or a short `metadata.transcript` string, is shown in a
  collapsible "Transcript" section under the player.

Only ids that look like artifact ids are used, and they are looked up in the
same conversation.

## Where an artifact is shown (routing)

`artifacts/route.js` decides, for every artifact in the chat, one of:

| Mode | What the chat shows |
|---|---|
| `inline` | The renderer's view, in place. |
| `interactive` | The same, with the renderer's interactive features turned on (`ctx.interactive`). Only for renderers that declare `interactive: true` (charts). |
| `sidepanel` | A compact card with **Open in side panel** and **Show here**. |
| `attachment` | A file card with the type, size and Export; **Show preview** when a preview is possible. |

The artifact's `display` (`inline`, `sidepanel`, `attachment` or, from
schema 1.2, `interactive`) is a hint. The rules, in order:

1. A file with no safe preview, or a format with no viewer and no text, is an attachment.
2. `attachment` is followed.
3. `sidepanel` is followed if the renderer supports the side panel; otherwise it is inline with a note.
4. `interactive` is followed if the renderer is interactive; otherwise it is an inline preview with a note.
5. HTML documents open in the side panel, as HTML pages always have.
6. Large content opens in the side panel: documents over 200 lines or 20,000 characters, source over 400 lines, diagram source over 6,000 characters, or any text over 60,000 characters.
7. Otherwise inline. An unknown display value is shown inline with a note.

Routing uses only the artifact's view, so a reopened conversation looks the
same as the live one. The side panel itself always renders the full view, and
every inline artifact whose renderer supports it has an **Open in side panel**
button. The older file-based HTML panel is unchanged.

## Exports

A renderer declares the exports it can make itself in `exports` and returns
`exportData(format)` from `render`, resolving to `{data, mime, ext}` where
`data` is a string or a Blob. The container merges those with the server's
`view.exports` (`ExportTargets` in Go). Server formats win when both name the
same format, and only formats one side can actually produce are listed.

`window.exportStructuredArtifact` (app.js) carries out the choice:

- server formats call `ArtifactExport(session, id, format)`, which runs
  `Store.Export` (conversion and safe name in Go);
- client formats call `ArtifactSaveData(session, id, name, base64)`, which
  checks the artifact belongs to the conversation, enforces a 50 MiB limit and
  an extension, and writes the file under a safe name.

Both write into the artifact export folder and then open a save dialog. The
toast shows the file name, plus the warning for a lossy export. A failure
shows its error in a toast and is announced to screen readers. Neither method
is open to paired phones, because they open a native dialog.
