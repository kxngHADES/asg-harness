# Artifacts

An **artifact** is a piece of structured output (a diagram, chart, table,
document, code snippet or diff, or a media file) that the model creates with
the `artifact.*` tools. Every artifact uses one versioned envelope, so the tool
layer, storage, message references and renderers all agree on its shape no
matter which model provider produced it.

The schema lives in [`internal/artifacts/schema.go`](../internal/artifacts/schema.go);
`artifacts.Validate` and `artifacts.Decode` are the checks the tool layer runs.

## When the model makes an artifact

The tool descriptions tell the model to use an artifact for substantial,
self-contained output the user will view, reuse or download (a diagram, a
chart, a table of data, a document, a complete code file or diff, a media
file) and to keep short snippets, single commands and conversational answers
in its reply. After creating one it refers to it by id instead of repeating
the content, and asks for changes with `artifact.update` rather than a new
artifact.

## Tools

| Tool | Does | Returns |
|---|---|---|
| `artifact.create` | validates and stores a new artifact | `created` + summary, or `exists` for a retry |
| `artifact.update` | changes an artifact; id stays, `revision` +1 | `updated` + summary, or `unchanged` |
| `artifact.get` | reads one artifact | `ok` + full envelope (large content truncated) |
| `artifact.list` | lists this conversation's artifacts (filters: `turn`, `type`, `include_deleted`) | `ok` + summaries |
| `artifact.delete` | soft-deletes an artifact | `deleted` or `already_deleted` + summary |
| `artifact.export` | writes the artifact to a file (`json` or `native`) | `exported` + summary + file |

### Updates

- `mode: "merge"` (default) changes only the fields given.
- `mode: "replace"` sets the whole artifact: `type`, `format`, `title` and
  `content` or `content_ref` are required; `summary`, `display` and
  `metadata` reset unless given.
- Giving `content` drops `content_ref` and the other way round.
- `expected_revision` makes the update fail with `conflict` unless the
  artifact is still at that revision (optimistic concurrency).
- An update that changes nothing reports `unchanged` and keeps the revision.

### Idempotency

- `create` with an `idempotency_key` returns the first artifact made with
  that key (`exists`). Reusing the key with different content is a `conflict`.
- Without a key, an identical create (same type, format, title and content)
  in the same turn returns the existing artifact instead of a duplicate, so a
  model that retries a call doesn't double up.
- `delete` of a deleted artifact reports `already_deleted`; `update` with no
  changes reports `unchanged`.

### Export

| Format | Writes |
|---|---|
| `json` | the full envelope, `<title>.artifact.json` |
| `native` | the content in its own format: `.mmd`, `.dot`, `.svg`, `.vl.json`, `.json`, `.csv`, `.md`, `.html`, `.txt`, `.diff`, a source file named from `metadata.language` (`.go`, `.py`, …), or the stored media file |

Files go to `<store>/exports/<id>/` (a temp folder for the in-memory store).

Conversions (schema 1.2). Only the ones listed for an artifact's type/format
are accepted; anything else fails with `unsupported_format` and names the
formats that are. Conversions marked *lossy* say what is lost, and the
desktop shows that next to the menu item before you pick it.

| Artifact | Format | Writes | Lossy |
|---|---|---|---|
| `table/json` | `csv` | `.csv`; numbers keep their exact digits, null is empty, nested values are JSON text | yes: CSV has no types |
| `table/csv` | `table-json` | `.table.json` in the `{"columns", "rows"}` form, cells as text | no |
| `table/markdown` | `csv`, `table-json` | as above | yes: cell formatting is raw text |
| `data/json` | `yaml` | `.yaml`; exact numbers, strings YAML 1.1 would misread (`yes`, `no`, `007`) are quoted | no |
| `data/yaml` | `data-json` | `.json`; exact numbers | yes: comments and anchors go |
| `api/openapi` | `openapi-json` | `.json` | yes: comments go |
| `code/diff` | `patch`, `txt` | `.patch`, `.txt` (same bytes) | no |
| `code/log` | `txt` | `.txt` without ANSI escape codes | yes: colours go |
| `code/source`, `document/markdown` | `txt` | `.txt` | no |
| `chart/vega-lite` | `data-json`, `data-csv` | the inline `data.values` | yes: not the chart design |

There is no PDF conversion, so PDF is never offered. Conversions read at most
32 MiB. File names are made safe: anything other than letters, digits,
`.`, `_` and `-` becomes `-`, at most 80 characters.

In the desktop, renderers add exports of what they drew (SVG and PNG of
diagrams and charts, and a CSV of a table's rows as filtered and sorted).
Every export is written to the same export folder, then a save dialog offers
a copy anywhere.

`native` export of an artifact whose `content_ref` points outside artifact
storage (an `https:` URL) fails with `unsupported_format`; export it as `json`.

### Tool responses

Every tool returns one JSON object:

```json
{
  "status": "created",
  "artifact": { "id": "art_…", "type": "diagram", "format": "mermaid", "title": "…",
                "display": "inline", "encoding": "utf-8", "revision": 1, "turn": 3,
                "content_bytes": 812, "created_at": "…", "updated_at": "…" },
  "artifacts": [],
  "content_truncated": false,
  "content_preview": "",
  "file": { "path": "…", "media_type": "text/csv", "size_bytes": 1024 },
  "note": "",
  "error": { "code": "invalid_content", "field": "content", "message": "…" }
}
```

Only the fields that apply are present.

- `status`: `created`, `exists`, `updated`, `unchanged`, `ok`, `deleted`,
  `already_deleted`, `exported` or `error`.
- `artifact`: a **summary** (no content, with `content_bytes` or `content_ref`)
  for every tool except `get`, which returns the full envelope. Payloads are
  not echoed back to the model, which only needs the id.
- `content_truncated` / `content_preview`: set by `get` when the content is
  over the result limit (32 KiB by default). The envelope then has no `content`
  but has `content_bytes`; the preview is the first 2000 characters, and
  `note` says to use `artifact.export` for the whole thing.
- `error`: set when `status` is `error`; see [Errors](#errors).

### Access

Each conversation registers the tools with its **scope**: user (the OS user),
workspace (empty unless the host sets one) and conversation id. An artifact is
visible only to the exact scope that created it. Any other scope gets
`not_found` (not "forbidden"), so ids from elsewhere reveal nothing. Loop-mode
phases share their parent conversation's scope.

## Envelope (schema 1.1)

```json
{
  "schema_version": "1.1",
  "id": "art_0f9c2a7b1d4e4c8a9b3f6e2d1c0a5b7e",
  "user_id": "alex",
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
| `user_id` | no (1.1) | harness | The user that owns the artifact. |
| `workspace_id` | no (1.1) | harness | The workspace that owns it, when the host has workspaces. |
| `conversation_id` | yes | harness | The conversation that owns the artifact. |
| `turn` | yes | harness | Assistant turn that last created or updated it. |
| `created_by` | yes | harness | Who made it; `assistant` for tool-created artifacts. |
| `revision` | yes | harness | 1 on create, +1 on every successful update. |
| `type` | yes | model | Semantic category (see below). |
| `format` | yes | model | Representation of `content`; must be valid for `type`. |
| `title` | yes | model | At most 200 characters. |
| `summary` | no | model | At most 2000 characters. |
| `display` | yes | model / default | Presentation hint: `inline` (default), `sidepanel`, `attachment` or `interactive` (1.2). Clients treat it as a hint; see [routing](artifact-renderers.md#where-an-artifact-is-shown-routing). |
| `encoding` | yes | harness | How the payload is carried: `utf-8`, `json` or `ref`. Derived from `format`. |
| `content` | one of | model | Inline payload: a string (`utf-8`) or a JSON object (`json`). |
| `content_ref` | one of | model | Reference to stored bytes (`ref`). |
| `metadata` | no | model | A JSON object of type-specific extras. |
| `idempotency_key` | no (1.1) | model | Key that makes retried creates return the first result. |
| `created_at`, `updated_at` | yes | harness | RFC 3339 UTC timestamps. |
| `deleted_at` | no (1.1) | harness | Set when the artifact was soft-deleted. |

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
| `data` | `json` | json | any JSON object or array (1.2) |
| `data` | `yaml` | utf-8 | a YAML document that converts to JSON: plain keys, at most 200,000 values after alias expansion (1.2) |
| `code` | `log` | utf-8 | terminal output, not empty (1.2) |
| `api` | `http` | json | `request` (`method`, `url`) and/or `response` (`status` 100–599) (1.2) |
| `api` | `openapi` | utf-8 | YAML or JSON with `openapi` or `swagger`, and `paths` or `webhooks` (1.2) |
| `test` | `results` | json | `tests`: each has `name` and a `status` of passed, failed, skipped or error (1.2) |
| `test` | `coverage` | json | `files`: each has `path` and either `covered`+`total` or `percent` (1.2) |
| `git` | `graph` | json | `commits` with unique `id`s and optional `parents`, newest first (1.2) |
| `database` | `schema` | json | `tables`, each with a `name` and named `columns` (1.2) |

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
  A `file:` URI is **copied into artifact storage** when the artifact is
  saved and rewritten to `asg://artifacts/<id>/blobs/<name>`, with
  `size_bytes` and `sha256` filled in. The artifact no longer depends on the
  original file.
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
| `content_ref.size_bytes` (and imported files) | 100 MiB | `artifacts.max_reference_bytes` |
| Content `artifact.get` returns before truncating | 32 KiB | `artifacts.max_result_bytes` |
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
| `not_found` | no such artifact in this scope (or it was purged) |
| `deleted` | the artifact was soft-deleted; it can't be read or changed |
| `conflict` | `expected_revision` is stale, or an `idempotency_key` was reused with different content |
| `storage_error` | the store could not write; nothing was changed and the previous version is intact |

## Storage and lifecycle

Artifacts are saved to disk as they are created, so they survive restarts.
The store is `~/.asg/artifacts` (`$ASG_HOME/artifacts`), or
`artifacts.dir` in the config. If it can't be opened, ASG warns on stderr and
keeps artifacts in memory for that run.

```text
<store>/<id>/meta.json            envelope without content, plus content_file
<store>/<id>/content.<rev>.json   inline content of the current revision
<store>/<id>/blobs/<n>-<name>     imported binary content (content_ref)
<store>/exports/<id>/<file>       files written by artifact.export
```

- **Metadata separate from content.** Listing reads only `meta.json`;
  content is loaded when an artifact is read or exported. Binary data lives in
  `blobs/`, never in message text or tool results.
- **Atomic writes.** A write saves the new content file first, then
  replaces `meta.json` with a rename. That rename is the commit point: if
  anything fails before it, the previous version is untouched, any imported
  blob is removed, and the tool returns `storage_error` rather than success.
- **Stable ids.** Updates keep the id and bump `revision`. The previous
  revision's content file is removed once the new one is committed.
- **Conversation reload.** The desktop app ties each saved session to its
  conversation id, so a reopened chat (even after a restart) sees its
  artifacts again, and turn numbering continues. A new TUI run is a new
  conversation.
- **Deletion.** `artifact.delete` is a *soft* delete: `deleted_at` is set
  and the id still resolves (as `deleted`), so messages that mention it stay
  consistent. The artifact can't be read, changed or exported any more.
  Deleting a desktop session removes its artifacts at once.
- **Retention.** At start-up ASG purges soft-deleted artifacts older than
  `artifacts.deleted_retention_days` (default 30; negative purges at once)
  and, if `artifacts.retention_days` is set, any artifact not updated for that
  many days. Purged artifacts are gone (`not_found`).
- **Orphans.** At start-up ASG also removes files no `meta.json` references:
  temp files, old content revisions, blobs from failed or replaced uploads,
  exports of artifacts that no longer exist, and directories without
  `meta.json` (a create that crashed) once they are an hour old.
- One ASG process should own a store at a time. Two processes (say the TUI
  and the desktop app) sharing a store don't corrupt it, but neither sees the
  other's new artifacts until it restarts.

```json
{
  "artifacts": {
    "dir": "D:/asg-artifacts",
    "max_result_bytes": 65536,
    "deleted_retention_days": 7,
    "retention_days": 365
  }
}
```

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

The version is `MAJOR.MINOR`, starting at `1.0`. The current version is
**1.2**. 1.1 added the optional `user_id`, `workspace_id`,
`idempotency_key` and `deleted_at` fields; 1.2 added the `data/json`, `data/yaml`,
`code/log`, `api/*`, `test/*`, `git/graph` and `database/schema` formats. The examples are still 1.0
envelopes and load unchanged.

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
