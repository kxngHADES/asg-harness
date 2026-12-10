// Package artifacts defines the versioned artifact schema (schema.go), its
// storage and lifecycle (store.go, backend.go) and the provider-neutral
// artifact tools (this file). See docs/artifacts.md.
package artifacts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/kxngHADES/asg-harness/internal/llm"
	"github.com/kxngHADES/asg-harness/internal/tools"
)

// Result is the response every artifact tool returns (documented in
// docs/artifacts.md, "Tool responses").
type Result struct {
	// Status is created, exists, updated, unchanged, ok, deleted,
	// already_deleted, exported or error.
	Status string `json:"status"`
	// Artifact is the full envelope (artifact.get) or a summary.
	Artifact any `json:"artifact,omitempty"`
	// Artifacts are summaries (artifact.list).
	Artifacts []Summary `json:"artifacts,omitempty"`
	// ContentTruncated is set by artifact.get when content was over the
	// result limit; ContentPreview then holds its start.
	ContentTruncated bool        `json:"content_truncated,omitempty"`
	ContentPreview   string      `json:"content_preview,omitempty"`
	File             *ExportFile `json:"file,omitempty"`
	Note             string      `json:"note,omitempty"`
	Error            *Error      `json:"error,omitempty"`
}

func respond(r Result) (string, error) {
	b, _ := json.Marshal(r)
	return string(b), nil
}

func fail(err error) (string, error) {
	var e *Error
	if !errors.As(err, &e) {
		e = &Error{Code: CodeInvalidRequest, Message: err.Error()}
	}
	return respond(Result{Status: "error", Error: e})
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return idPrefix + hex.EncodeToString(b), nil
}

func decodeInput(b json.RawMessage) (Input, error) {
	var v Input
	if len(b) == 0 {
		b = json.RawMessage(`{}`)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return v, errf(CodeInvalidRequest, "", "invalid arguments: %v", err)
	}
	if v.SchemaVersion != "" {
		if err := CheckVersion(v.SchemaVersion); err != nil {
			return v, err
		}
	}
	return v, nil
}

func needID(id string) error {
	if strings.TrimSpace(id) == "" {
		return errf(CodeMissingField, "id", "id is required")
	}
	return nil
}

// When-to-use guidance shared by the tool descriptions.
const createGuidance = "Use an artifact for substantial, self-contained output the user will view, reuse or download: " +
	"a diagram, chart, table of data, structured data, document, a complete file of code, a diff, terminal output or logs, " +
	"an HTTP request/response, an OpenAPI document, test results, coverage, git history, a database schema, or a media file. " +
	"Keep short snippets, single commands and conversational answers in your reply instead. " +
	"After creating one, refer to it by id and summarise it in a sentence rather than repeating its content."

// Tools registers the artifact tool group for one scope. turn is read on
// each create/update, so one registration spans all rounds of a turn.
func (s *Store) Tools(sc Scope, turn func() int) []*tools.Tool {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	enum := func(d string, vals []string) map[string]any {
		return map[string]any{"type": "string", "description": d, "enum": vals}
	}
	pairs := make([]string, 0, len(registry))
	for _, t := range Types() {
		pairs = append(pairs, t+" ("+strings.Join(Formats(t), ", ")+")")
	}
	props := map[string]any{
		"id":      str("Artifact ID (art_…)"),
		"type":    enum("Semantic category and its formats: "+strings.Join(pairs, "; "), Types()),
		"format":  str("Representation, valid for the type (see type). Text formats take a string as content; chart/vega-lite and table/json take a JSON object."),
		"title":   str(fmt.Sprintf("Short title (max %d characters)", MaxTitleChars)),
		"summary": str("One-sentence description"),
		"display": enum("Presentation hint only (default inline): sidepanel for large or workspace-like artifacts, attachment for files to download, interactive for interactive charts", []string{DisplayInline, DisplaySidepanel, DisplayAttachment, DisplayInteractive}),
		"content": map[string]any{"description": "The payload: a string for text formats (mermaid, dot, svg, csv, markdown, html, text, source, diff) or a JSON object for vega-lite and table/json. Omit when content_ref is given."},
		"content_ref": map[string]any{"type": "object", "description": "Use instead of content for binary media or large files: a file: URI of a local file (copied into artifact storage), or an https: URL",
			"properties": map[string]any{
				"uri":        str("file: or https: URI (asg: for content already in artifact storage)"),
				"media_type": str("MIME type, e.g. image/png"),
				"size_bytes": map[string]any{"type": "integer", "description": "Size of the content, if known"},
				"sha256":     str("Optional lowercase hex SHA-256 of the content"),
			}, "required": []string{"uri", "media_type"}},
		"metadata":        map[string]any{"type": "object", "description": "Optional type-specific details, e.g. {\"language\":\"go\"} for code"},
		"schema_version":  str("Artifact schema version; omit for the current one (" + SchemaVersion + ")"),
		"idempotency_key": str("Optional key unique to this artifact; repeating a create with the same key returns the first result instead of a duplicate"),
	}
	params := func(req []string, keys ...string) map[string]any {
		p := map[string]any{}
		for _, k := range keys {
			p[k] = props[k]
		}
		m := map[string]any{"type": "object", "properties": p}
		if len(req) > 0 {
			m["required"] = req
		}
		return m
	}
	makeTool := func(name, description string, ps map[string]any, run func(context.Context, json.RawMessage) (string, error)) *tools.Tool {
		return &tools.Tool{Source: "builtin", Spec: llm.ToolSpec{Name: name, Description: description, Parameters: ps}, Run: run}
	}
	payload := []string{"type", "format", "title", "summary", "display", "content", "content_ref", "metadata", "schema_version"}

	create := makeTool("artifact.create", "Create an artifact. "+createGuidance+" Content is validated against artifact schema "+SchemaVersion+"; the result is a summary with the new id.",
		params([]string{"type", "format", "title"}, append(payload, "idempotency_key")...), func(_ context.Context, b json.RawMessage) (string, error) {
			in, err := decodeInput(b)
			if err != nil {
				return fail(err)
			}
			a, created, err := s.Create(sc, turn(), in)
			if err != nil {
				return fail(err)
			}
			if !created {
				return respond(Result{Status: "exists", Artifact: Summarize(a, s.contentSize(a)), Note: "an identical artifact already exists; it was not created again"})
			}
			return respond(Result{Status: "created", Artifact: Summarize(a, 0)})
		})

	updateParams := params([]string{"id"}, append([]string{"id"}, payload...)...)
	updateParams["properties"].(map[string]any)["mode"] = enum("merge (default): change only the fields given. replace: set the whole artifact; type, format, title and content or content_ref are required and omitted fields reset.", []string{"merge", "replace"})
	updateParams["properties"].(map[string]any)["expected_revision"] = map[string]any{"type": "integer", "description": "Optional: fail with conflict unless the artifact is at this revision"}
	update := makeTool("artifact.update", "Update an existing artifact instead of creating a new one when the user asks for changes. The id stays the same and revision increases; the whole artifact is re-validated. An update that changes nothing reports unchanged.",
		updateParams, func(_ context.Context, b json.RawMessage) (string, error) {
			in, err := decodeInput(b)
			if err == nil {
				err = needID(in.ID)
			}
			if err != nil {
				return fail(err)
			}
			a, changed, err := s.Update(sc, turn(), in)
			if err != nil {
				return fail(err)
			}
			if !changed {
				return respond(Result{Status: "unchanged", Artifact: Summarize(a, s.contentSize(a))})
			}
			return respond(Result{Status: "updated", Artifact: Summarize(a, 0)})
		})

	get := makeTool("artifact.get", "Retrieve an artifact's envelope and content. Large content is truncated to a preview; use artifact.export to get the full content as a file.",
		params([]string{"id"}, "id"), func(_ context.Context, b json.RawMessage) (string, error) {
			in, err := decodeInput(b)
			if err == nil {
				err = needID(in.ID)
			}
			if err != nil {
				return fail(err)
			}
			a, err := s.Get(sc, in.ID)
			if err != nil {
				return fail(err)
			}
			if max := s.limits().MaxResultBytes; len(a.Content) > max {
				r := Result{Status: "ok", ContentTruncated: true, ContentPreview: preview(a.Content, max),
					Note: fmt.Sprintf("content is %d bytes, over the %d-byte result limit; call artifact.export with format native for the full file", len(a.Content), max)}
				size := len(a.Content)
				a.Content = nil
				r.Artifact = withSize{a, size}
				return respond(r)
			}
			return respond(Result{Status: "ok", Artifact: a})
		})

	list := makeTool("artifact.list", "List this conversation's artifacts as summaries (no content), oldest first, optionally filtered by turn or type.",
		map[string]any{"type": "object", "properties": map[string]any{
			"turn":            map[string]any{"type": "integer", "description": "Only artifacts last changed in this assistant turn"},
			"type":            enum("Only artifacts of this type", Types()),
			"include_deleted": map[string]any{"type": "boolean", "description": "Also list soft-deleted artifacts"},
		}}, func(_ context.Context, b json.RawMessage) (string, error) {
			var v struct {
				Turn           int    `json:"turn"`
				Type           string `json:"type"`
				IncludeDeleted bool   `json:"include_deleted"`
			}
			if len(b) > 0 {
				if e := json.Unmarshal(b, &v); e != nil {
					return fail(errf(CodeInvalidRequest, "", "invalid arguments: %v", e))
				}
			}
			rs := s.List(sc, Filter{Turn: v.Turn, Type: v.Type, IncludeDeleted: v.IncludeDeleted})
			out := make([]Summary, 0, len(rs))
			for _, a := range rs {
				out = append(out, Summarize(a, s.contentSize(a)))
			}
			return respond(Result{Status: "ok", Artifacts: out})
		})

	del := makeTool("artifact.delete", "Delete an artifact this conversation created. It is soft-deleted: earlier references to its id still resolve as deleted, and its content is purged after the retention period. Deleting it again reports already_deleted.",
		params([]string{"id"}, "id"), func(_ context.Context, b json.RawMessage) (string, error) {
			in, err := decodeInput(b)
			if err == nil {
				err = needID(in.ID)
			}
			if err != nil {
				return fail(err)
			}
			a, deleted, err := s.Delete(sc, in.ID)
			if err != nil {
				return fail(err)
			}
			status := "deleted"
			if !deleted {
				status = "already_deleted"
			}
			return respond(Result{Status: status, Artifact: Summarize(a, 0)})
		})

	export := makeTool("artifact.export", "Write an artifact to a file and return its path: json is the full envelope; native is the content in its own format (.mmd, .svg, .csv, .md, .diff, source file, or the stored media file).",
		map[string]any{"type": "object", "required": []string{"id", "format"}, "properties": map[string]any{
			"id": props["id"], "format": str("json (full envelope), native (the content in its own format), or a conversion the artifact supports: csv or table-json for tables, yaml for data/json, data-json for data/yaml, openapi-json for api/openapi, patch or txt for diffs, txt for logs (no colours), data-json or data-csv for chart data"),
		}}, func(_ context.Context, b json.RawMessage) (string, error) {
			var v struct{ ID, Format string }
			if e := json.Unmarshal(b, &v); e != nil {
				return fail(errf(CodeInvalidRequest, "", "invalid arguments: %v", e))
			}
			if err := needID(v.ID); err != nil {
				return fail(err)
			}
			a, f, err := s.Export(sc, v.ID, v.Format)
			if err != nil {
				return fail(err)
			}
			return respond(Result{Status: "exported", Artifact: Summarize(a, s.contentSize(a)), File: &f})
		})
	return []*tools.Tool{create, update, get, list, del, export}
}

// withSize is an envelope whose content was left out of a result.
type withSize struct {
	Artifact
	ContentBytes int `json:"content_bytes"`
}

// preview returns the start of content: the text itself for strings, the
// raw JSON otherwise, cut at a rune boundary.
func preview(c json.RawMessage, max int) string {
	text := string(c)
	var s string
	if json.Unmarshal(c, &s) == nil {
		text = s
	}
	if max > 2000 {
		max = 2000
	}
	if len(text) <= max {
		return text
	}
	for max > 0 && !utf8.RuneStart(text[max]) {
		max--
	}
	return text[:max] + "…"
}

func clone(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return nil
	}
	return append(json.RawMessage(nil), b...)
}
