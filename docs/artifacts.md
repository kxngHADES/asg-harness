# Artifacts

An **artifact** is a piece of structured output (a diagram, chart, table,
document, code snippet or diff, or a media file) that the model creates with
the `artifact.*` tools. Every artifact uses one versioned envelope, so the tool
layer, storage, message references and renderers all agree on its shape no
matter which model provider produced it.

The schema lives in [`internal/artifacts/schema.go`](../internal/artifacts/schema.go);
`artifacts.Validate` and `artifacts.Decode` are the checks the tool layer runs.

## Tools

| Tool | Does |
|---|---|
| `artifact.create` | creates an artifact for this conversation and turn |
| `artifact.update` | changes the fields it is given, re-validates, bumps `revision` |
| `artifact.get` | returns one artifact |
| `artifact.list` | lists this conversation's artifacts (filter by `turn` or `type`) |
| `artifact.delete` | deletes one |
| `artifact.export` | returns the envelope as `json` |

Every tool returns `{"status": …, "artifact": …}` / `{"status": …, "artifacts": […]}`
on success and `{"status": "error", "error": {"code", "field", "message"}}`
on failure. Artifacts are scoped to their conversation: another
conversation's id is reported as `not_found`.

## Envelope (schema 1.0)

```json
{
  "schema_version": "1.0",
  "id": "art_0f9c2a7b1d4e4c8a9b3f6e2d1c0a5b7e",
  "conversation_id": "conv_…",
  "turn": 1,
  "created_by": "assistant",
  "revision": 1,
  "type": "diagram",
  "format": "mermaid",
  "title": "System architecture",
  "summary": "How a turn flows through ASG.",
  "display": "inline",
  "encoding": "utf-8",
  "content": "flowchart TD\n  UI --> Agent",
  "metadata": {},
  "created_at": "2026-12-09T10:00:00Z",
  "updated_at": "2026-12-09T10:00:00Z"
}
```

| Field | Required | Set by | Meaning |
|---|---|---|---|
| `schema_version` | yes | harness | `MAJOR.MINOR` of this schema. The tools always write the current one. |
| `id` | yes | harness | `art_` + 32 lowercase hex digits. Random, never reused, stable across updates. |
| `conversation_id` | yes | harness | The conversation that owns the artifact. |
| `turn` | yes | harness | Assistant turn that last created or updated it. |
| `created_by` | yes | harness | Who made it; `assistant` for tool-created artifacts. |
| `revision` | yes | harness | 1 on create, +1 on every successful update. |
| `type` | yes | model | Semantic category (see below). |
| `format` | yes | model | Representation of `content`; must be valid for `type`. |
| `title` | yes | model | At most 200 characters. |
| `summary` | no | model | At most 2000 characters. |
| `display` | yes | model / default | Presentation hint: `inline` (default), `sidepanel` or `attachment`. |
| `encoding` | yes | harness | How the payload is carried: `utf-8`, `json` or `ref`. Derived from `format`. |
| `content` | one of | model | Inline payload: a string (`utf-8`) or a JSON object (`json`). |
| `content_ref` | one of | model | Reference to stored bytes (`ref`). |
| `metadata` | no | model | A JSON object of type-specific extras. |
| `created_at`, `updated_at` | yes | harness | RFC 3339 UTC timestamps. |

**Presentation is not content.** `display` only says where a renderer should
show the artifact. Changing it never changes `content`, and a renderer is free
to ignore it (a terminal shows everything inline).

## Types and formats

| `type` | `format` | Encoding | Validation |
|---|---|---|---|
| `diagram` | `mermaid` | utf-8 | first statement (after optional `---` front matter and `%%` comments) is a Mermaid diagram keyword |
| `diagram` | `dot` | utf-8 | starts with `graph`, `digraph` or `strict …` |
| `diagram` | `svg` | utf-8 | contains `<svg`; no `<script>`, `javascript:` or `on…=` handlers |
| `chart` | `vega-lite` | json | object with one of `mark`, `layer`, `concat`, `hconcat`, `vconcat`, `facet`, `repeat` |
| `table` | `json` | json | `{"columns": [...], "rows": [[...]]}`; columns are names or `{"name": …}`; every row has one cell per column |
| `table` | `csv` | utf-8 | parses as CSV with a consistent field count |
| `table` | `markdown` | utf-8 | has a header row and a `\|---\|` separator |
| `document` | `markdown`, `html`, `text` | utf-8 | not empty (renderers must sandbox `html`) |
| `code` | `source` | utf-8 | not empty; put the language in `metadata.language` |
| `code` | `diff` | utf-8 | unified diff with at least one `@@` hunk |
| `media` | `reference` | ref | **must** use `content_ref` (`image/*`, `audio/*`, `video/*`, `application/pdf`) |

The table in code (`registry` in `schema.go`) is the source of truth; the tool
descriptions are generated from it.

## Binary and large content: `content_ref`

Binary data is never passed inline or as base64 in a tool argument. Store the
bytes (a file the model wrote, the desktop artifact folder, a URL) and point
at them:

```json
"content_ref": {
  "uri": "asg://artifacts/art_…/login.png",
  "media_type": "image/png",
  "size_bytes": 184320,
  "sha256": "9f86d0…"
}
```

- `uri` (required): scheme `asg:` (harness storage), `file:` or `https:`.
- `media_type` (required): MIME type. Each format allows certain types
  (e.g. `diagram/svg` → `image/svg+xml`, `table/csv` → `text/csv`).
- `size_bytes` (optional): must not exceed the reference limit.
- `sha256` (optional): 64 lowercase hex digits.

Any type/format pair except `media/reference` may also use `content_ref`
instead of `content`, e.g. a document too large to send inline. Content
checks then run in the renderer that fetches it. `content` and `content_ref`
are mutually exclusive.

## Payload limits

| Limit | Default | Config key (`~/.asg/config.json`) |
|---|---|---|
| Inline `content` (encoded JSON) | 256 KiB | `artifacts.max_content_bytes` |
| `metadata` (encoded JSON) | 16 KiB | `artifacts.max_metadata_bytes` |
| `content_ref.size_bytes` | 100 MiB | `artifacts.max_reference_bytes` |
| `title` / `summary` | 200 / 2000 characters | fixed by the schema |

```json
{ "artifacts": { "max_content_bytes": 524288 } }
```

A zero or missing value keeps the default. Limits are read on every call, so
changes apply without a restart. Content over the inline limit fails with
`payload_too_large` and a hint to use `content_ref`.

## Errors

| Code | When |
|---|---|
| `invalid_request` | malformed arguments, bad id, `content` and `content_ref` together, non-object metadata |
| `missing_field` | a required field is missing (the message names it) |
| `unknown_type` | `type` is not in the registry; the message lists supported types |
| `unsupported_format` | `format` is not valid for `type` (or export format); the message lists supported formats |
| `unsupported_schema_version` | `schema_version` has a different major version, or is not `MAJOR.MINOR` |
| `invalid_content` | the payload fails its format's check |
| `invalid_reference` | bad `content_ref` URI scheme, media type, size or hash |
| `invalid_display` | `display` is not `inline`, `sidepanel` or `attachment` |
| `payload_too_large` | a payload, title or summary exceeds its limit |
| `not_found` | no such artifact in this conversation |

## Examples

Validated examples live in
[`internal/artifacts/testdata/examples`](../internal/artifacts/testdata/examples)
(the tests fail if any stops validating):

- [`diagram-mermaid.json`](../internal/artifacts/testdata/examples/diagram-mermaid.json): a Mermaid flowchart
- [`chart-vega-lite.json`](../internal/artifacts/testdata/examples/chart-vega-lite.json): a bar chart in a side panel
- [`table-json.json`](../internal/artifacts/testdata/examples/table-json.json): a typed table
- [`code-diff.json`](../internal/artifacts/testdata/examples/code-diff.json): a unified diff at revision 2
- [`media-reference.json`](../internal/artifacts/testdata/examples/media-reference.json): a screenshot held by reference

A tool call that creates the diagram above:

```json
{"type": "diagram", "format": "mermaid", "title": "System architecture",
 "content": "flowchart TD\n  UI --> Agent"}
```

## Schema evolution

The version is `MAJOR.MINOR`, starting at `1.0`.

- **Minor bump (1.0 → 1.1)**: backward-compatible additions only: new optional
  envelope fields, new `type`/`format` pairs, new `display` values, new
  `content_ref` schemes, looser checks. Readers of 1.x read every 1.y.
- **Major bump (1.x → 2.0)**: anything that breaks a 1.x reader: removing or
  renaming fields, changing a field's meaning or encoding, making an optional
  field required, tightening a check so existing artifacts fail.
- Never reuse a removed field name or type/format pair with a different meaning.

Reading rules:

- `Decode` accepts any `1.y` envelope, including a minor version newer than
  this build; unknown fields are ignored. A different major version fails with
  `unsupported_schema_version`.
- An artifact whose `type` or `format` a renderer does not know (e.g. one from
  a newer minor version) is not an error for display: the renderer shows the
  title and summary and offers the raw envelope for download. The tool layer
  still refuses to *create* unknown types (`unknown_type`).
- The tools always write the current `SchemaVersion`; `artifact.update`
  upgrades an artifact to it on the next successful write.
