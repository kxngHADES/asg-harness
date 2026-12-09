// Package artifacts defines the versioned artifact schema (see schema.go and
// docs/artifacts.md) and the provider-neutral artifact tools built on it.
package artifacts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kxngHADES/asg-harness/internal/llm"
	"github.com/kxngHADES/asg-harness/internal/tools"
)

// Store is a concurrency-safe artifact registry. A desktop persistence adapter
// can implement the same operations without changing tool definitions.
type Store struct {
	mu      sync.RWMutex
	records map[string]Artifact
	// Limits returns the payload limits to enforce; it is read on every call
	// so configuration changes apply at once. Nil uses DefaultLimits.
	Limits func() Limits
}

func NewStore() *Store { return &Store{records: map[string]Artifact{}} }

func (s *Store) limits() Limits {
	if s.Limits == nil {
		return DefaultLimits()
	}
	return s.Limits().withDefaults()
}

// Envelope is the result every artifact tool returns.
type Envelope struct {
	Status    string     `json:"status"`
	Artifact  *Artifact  `json:"artifact,omitempty"`
	Artifacts []Artifact `json:"artifacts,omitempty"`
	Error     *Error     `json:"error,omitempty"`
}

func result(status string, a *Artifact, many []Artifact) string {
	b, _ := json.Marshal(Envelope{Status: status, Artifact: a, Artifacts: many})
	return string(b)
}

func fail(err error) (string, error) {
	var e *Error
	if !errors.As(err, &e) {
		e = &Error{Code: CodeInvalidRequest, Message: err.Error()}
	}
	b, _ := json.Marshal(Envelope{Status: "error", Error: e})
	return string(b), nil
}

func notFound(id string) error {
	return errf(CodeNotFound, "id", "artifact %q not found in this conversation", id)
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return idPrefix + hex.EncodeToString(b), nil
}

// input is the argument shape shared by artifact.create and artifact.update.
type input struct {
	ID            string          `json:"id"`
	SchemaVersion string          `json:"schema_version"`
	Type          string          `json:"type"`
	Format        string          `json:"format"`
	Title         string          `json:"title"`
	Summary       *string         `json:"summary"`
	Display       string          `json:"display"`
	Content       json.RawMessage `json:"content"`
	ContentRef    *ContentRef     `json:"content_ref"`
	Metadata      json.RawMessage `json:"metadata"`
}

func decodeInput(b json.RawMessage) (input, error) {
	var v input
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

// Tools registers the central artifact tool group for a conversation. turn is
// read for each create/update, so one registration spans all rounds of a turn.
func (s *Store) Tools(conversation string, turn func() int) []*tools.Tool {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	enum := func(d string, vals []string) map[string]any {
		return map[string]any{"type": "string", "description": d, "enum": vals}
	}
	pairs := make([]string, 0, len(registry))
	for _, t := range Types() {
		pairs = append(pairs, t+" ("+strings.Join(Formats(t), ", ")+")")
	}
	envelope := map[string]any{
		"type":    enum("Semantic category: "+strings.Join(pairs, "; "), Types()),
		"format":  str("Representation, valid for the type (see type). Text formats take a string as content; chart/vega-lite and table/json take a JSON object."),
		"title":   str(fmt.Sprintf("Short title (max %d characters)", MaxTitleChars)),
		"summary": str("Concise description"),
		"display": enum("Presentation hint only (default inline)", []string{DisplayInline, DisplaySidepanel, DisplayAttachment}),
		"content": map[string]any{"description": "The payload: a string for text formats (mermaid, dot, svg, csv, markdown, html, text, source, diff) or a JSON object for vega-lite and table/json. Omit when content_ref is given."},
		"content_ref": map[string]any{"type": "object", "description": "Reference to stored bytes, for binary media or large content, instead of inline content",
			"properties": map[string]any{
				"uri":        str("asg:, file: or https: URI of the stored content"),
				"media_type": str("MIME type, e.g. image/png"),
				"size_bytes": map[string]any{"type": "integer", "description": "Size of the referenced content"},
				"sha256":     str("Optional lowercase hex SHA-256 of the content"),
			}, "required": []string{"uri", "media_type"}},
		"metadata":       map[string]any{"type": "object", "description": "Optional type-specific details, e.g. {\"language\":\"go\"} for code"},
		"schema_version": str("Artifact schema version; omit for the current one (" + SchemaVersion + ")"),
	}
	schema := func(req []string, keys ...string) map[string]any {
		p := map[string]any{}
		for _, k := range keys {
			if v, ok := envelope[k]; ok {
				p[k] = v
			} else {
				p[k] = str("Artifact ID")
			}
		}
		m := map[string]any{"type": "object", "properties": p}
		if len(req) > 0 {
			m["required"] = req
		}
		return m
	}
	makeTool := func(name, description string, params map[string]any, run func(context.Context, json.RawMessage) (string, error)) *tools.Tool {
		return &tools.Tool{Source: "builtin", Spec: llm.ToolSpec{Name: name, Description: description, Parameters: params}, Run: run}
	}
	all := []string{"type", "format", "title", "summary", "display", "content", "content_ref", "metadata", "schema_version"}

	lookup := func(id string) (Artifact, error) {
		r, ok := s.records[id]
		if !ok || r.ConversationID != conversation {
			return Artifact{}, notFound(id)
		}
		return r, nil
	}

	create := makeTool("artifact.create", "Create a structured artifact (diagram, chart, table, document, code or media reference) associated with this conversation and assistant turn. Content is validated against artifact schema "+SchemaVersion+".",
		schema([]string{"type", "format", "title"}, all...), func(_ context.Context, b json.RawMessage) (string, error) {
			v, err := decodeInput(b)
			if err != nil {
				return fail(err)
			}
			key, err := newID()
			if err != nil {
				return fail(err)
			}
			now := time.Now().UTC()
			a := Artifact{SchemaVersion: SchemaVersion, ID: key, ConversationID: conversation, Turn: turn(), CreatedBy: DefaultCreatedBy, Revision: 1,
				Type: strings.TrimSpace(v.Type), Format: strings.TrimSpace(v.Format), Title: strings.TrimSpace(v.Title), Display: v.Display,
				Content: clone(v.Content), ContentRef: v.ContentRef, Metadata: clone(v.Metadata), CreatedAt: now, UpdatedAt: now}
			if v.Summary != nil {
				a.Summary = *v.Summary
			}
			if a.Display == "" {
				a.Display = DefaultDisplay
			}
			if err := Validate(&a, s.limits()); err != nil {
				return fail(err)
			}
			s.mu.Lock()
			s.records[key] = a
			s.mu.Unlock()
			return result("created", &a, nil), nil
		})

	update := makeTool("artifact.update", "Update an artifact. Only the fields given change; the whole artifact is re-validated and its revision increases. Giving content clears content_ref and vice versa.",
		schema([]string{"id"}, append([]string{"id"}, all...)...), func(_ context.Context, b json.RawMessage) (string, error) {
			v, err := decodeInput(b)
			if err != nil {
				return fail(err)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			a, err := lookup(v.ID)
			if err != nil {
				return fail(err)
			}
			if v.Type != "" {
				a.Type = strings.TrimSpace(v.Type)
			}
			if v.Format != "" {
				a.Format = strings.TrimSpace(v.Format)
			}
			if v.Title != "" {
				a.Title = strings.TrimSpace(v.Title)
			}
			if v.Summary != nil {
				a.Summary = *v.Summary
			}
			if v.Display != "" {
				a.Display = v.Display
			}
			if len(v.Content) > 0 && !isNull(v.Content) {
				a.Content, a.ContentRef, a.Encoding = clone(v.Content), nil, ""
			}
			if v.ContentRef != nil {
				a.Content, a.ContentRef, a.Encoding = nil, v.ContentRef, ""
			}
			if len(v.Metadata) > 0 {
				a.Metadata = clone(v.Metadata)
			}
			if a.Type != s.records[v.ID].Type || a.Format != s.records[v.ID].Format {
				a.Encoding = "" // re-derived for the new format
			}
			a.SchemaVersion = SchemaVersion
			a.Revision++
			a.Turn = turn()
			a.UpdatedAt = time.Now().UTC()
			if err := Validate(&a, s.limits()); err != nil {
				return fail(err)
			}
			s.records[v.ID] = a
			return result("updated", &a, nil), nil
		})

	get := makeTool("artifact.get", "Retrieve an artifact's envelope and content.", schema([]string{"id"}, "id"), func(_ context.Context, b json.RawMessage) (string, error) {
		v, err := decodeInput(b)
		if err != nil {
			return fail(err)
		}
		s.mu.RLock()
		a, err := lookup(v.ID)
		s.mu.RUnlock()
		if err != nil {
			return fail(err)
		}
		return result("ok", &a, nil), nil
	})

	list := makeTool("artifact.list", "List artifacts associated with this conversation, optionally filtered to a turn or type.",
		map[string]any{"type": "object", "properties": map[string]any{
			"turn": map[string]any{"type": "integer", "description": "Optional assistant turn number"},
			"type": enum("Optional artifact type", Types()),
		}}, func(_ context.Context, b json.RawMessage) (string, error) {
			var v struct {
				Turn int    `json:"turn"`
				Type string `json:"type"`
			}
			if len(b) > 0 {
				if e := json.Unmarshal(b, &v); e != nil {
					return fail(errf(CodeInvalidRequest, "", "invalid arguments: %v", e))
				}
			}
			s.mu.RLock()
			var rs []Artifact
			for _, r := range s.records {
				if r.ConversationID == conversation && (v.Turn == 0 || r.Turn == v.Turn) && (v.Type == "" || r.Type == v.Type) {
					rs = append(rs, r)
				}
			}
			s.mu.RUnlock()
			sort.Slice(rs, func(i, j int) bool { return rs[i].CreatedAt.Before(rs[j].CreatedAt) })
			return result("ok", nil, rs), nil
		})

	del := makeTool("artifact.delete", "Delete an artifact from this conversation.", schema([]string{"id"}, "id"), func(_ context.Context, b json.RawMessage) (string, error) {
		v, err := decodeInput(b)
		if err != nil {
			return fail(err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		a, err := lookup(v.ID)
		if err != nil {
			return fail(err)
		}
		delete(s.records, v.ID)
		return result("deleted", &a, nil), nil
	})

	export := makeTool("artifact.export", "Return the artifact envelope in a requested format for the caller to save.",
		map[string]any{"type": "object", "required": []string{"id", "format"}, "properties": map[string]any{
			"id": str("Artifact ID"), "format": enum("Export format", []string{"json"}),
		}}, func(_ context.Context, b json.RawMessage) (string, error) {
			var v struct{ ID, Format string }
			if e := json.Unmarshal(b, &v); e != nil {
				return fail(errf(CodeInvalidRequest, "", "invalid arguments: %v", e))
			}
			if !strings.EqualFold(v.Format, "json") {
				return fail(errf(CodeUnsupportedFormat, "format", "unsupported export format %q; supported format: json", v.Format))
			}
			s.mu.RLock()
			a, err := lookup(v.ID)
			s.mu.RUnlock()
			if err != nil {
				return fail(err)
			}
			return result("exported", &a, nil), nil
		})
	return []*tools.Tool{create, update, get, list, del, export}
}

func clone(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return nil
	}
	return append(json.RawMessage(nil), b...)
}
