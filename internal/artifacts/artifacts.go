// Package artifacts provides provider-neutral artifact records and tools.
package artifacts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kxngHADES/asg-harness/internal/llm"
	"github.com/kxngHADES/asg-harness/internal/tools"
)

// Record is an artifact independent of any renderer or model provider.
type Record struct {
	ID             string          `json:"id"`
	ConversationID string          `json:"conversation_id"`
	Turn           int             `json:"turn"`
	Type           string          `json:"type"`
	Title          string          `json:"title"`
	Summary        string          `json:"summary"`
	Content        json.RawMessage `json:"content"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

// Store is a concurrency-safe artifact registry. A desktop persistence adapter
// can implement the same operations without changing tool definitions.
type Store struct {
	mu      sync.RWMutex
	records map[string]Record
}

func NewStore() *Store { return &Store{records: map[string]Record{}} }

type Envelope struct {
	Status    string     `json:"status"`
	Artifact  *Record    `json:"artifact,omitempty"`
	Artifacts []Record   `json:"artifacts,omitempty"`
	Error     *ToolError `json:"error,omitempty"`
}
type ToolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func result(status string, a *Record, many []Record, err error) string {
	e := Envelope{Status: status, Artifact: a, Artifacts: many}
	if err != nil {
		e.Status = "error"
		e.Error = &ToolError{Code: "invalid_request", Message: err.Error()}
	}
	b, _ := json.Marshal(e)
	return string(b)
}
func fail(err error) (string, error) { return result("error", nil, nil, err), nil }
func id() (string, error) {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return "art_" + hex.EncodeToString(b), nil
}

// Tools registers the central artifact tool group for a conversation. turn is
// read for each create/update, so one registration spans all rounds of a turn.
func (s *Store) Tools(conversation string, turn func() int) []*tools.Tool {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	obj := map[string]any{"type": "object", "description": "Arbitrary renderer-specific structured data"}
	schema := func(req []string, p map[string]any) map[string]any {
		m := map[string]any{"type": "object", "properties": p}
		if len(req) > 0 {
			m["required"] = req
		}
		return m
	}
	makeTool := func(name, description string, req []string, p map[string]any, run func(context.Context, json.RawMessage) (string, error)) *tools.Tool {
		return &tools.Tool{Source: "builtin", Spec: llm.ToolSpec{Name: name, Description: description, Parameters: schema(req, p)}, Run: run}
	}
	create := makeTool("artifact.create", "Create a structured artifact associated with this conversation and assistant turn.", []string{"type", "title", "content"}, map[string]any{"type": str("Artifact type, such as diagram, chart, table, or api"), "title": str("Short title"), "summary": str("Concise description"), "content": obj}, func(_ context.Context, b json.RawMessage) (string, error) {
		var v struct {
			Type, Title, Summary string
			Content              json.RawMessage
		}
		if e := json.Unmarshal(b, &v); e != nil {
			return fail(fmt.Errorf("invalid arguments: %w", e))
		}
		if strings.TrimSpace(v.Type) == "" || strings.TrimSpace(v.Title) == "" || len(v.Content) == 0 || !json.Valid(v.Content) {
			return fail(fmt.Errorf("type, title, and valid JSON content are required"))
		}
		key, e := id()
		if e != nil {
			return fail(e)
		}
		now := time.Now().UTC()
		r := Record{ID: key, ConversationID: conversation, Turn: turn(), Type: v.Type, Title: v.Title, Summary: v.Summary, Content: append(json.RawMessage(nil), v.Content...), CreatedAt: now, UpdatedAt: now}
		s.mu.Lock()
		s.records[key] = r
		s.mu.Unlock()
		return result("created", &r, nil, nil), nil
	})
	update := makeTool("artifact.update", "Update an artifact's title, summary, type, or structured content.", []string{"id"}, map[string]any{"id": str("Artifact ID"), "type": str("New artifact type"), "title": str("New title"), "summary": str("New summary"), "content": obj}, func(_ context.Context, b json.RawMessage) (string, error) {
		var v struct {
			ID, Type, Title, Summary string
			Content                  json.RawMessage
		}
		if e := json.Unmarshal(b, &v); e != nil {
			return fail(e)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		r, ok := s.records[v.ID]
		if !ok || r.ConversationID != conversation {
			return fail(fmt.Errorf("artifact %q not found in this conversation", v.ID))
		}
		if v.Type != "" {
			r.Type = v.Type
		}
		if v.Title != "" {
			r.Title = v.Title
		}
		if v.Summary != "" {
			r.Summary = v.Summary
		}
		if len(v.Content) > 0 {
			if !json.Valid(v.Content) {
				return fail(fmt.Errorf("content must be valid JSON"))
			}
			r.Content = append(json.RawMessage(nil), v.Content...)
		}
		r.Turn = turn()
		r.UpdatedAt = time.Now().UTC()
		s.records[v.ID] = r
		return result("updated", &r, nil, nil), nil
	})
	get := makeTool("artifact.get", "Retrieve an artifact's metadata and structured content.", []string{"id"}, map[string]any{"id": str("Artifact ID")}, func(_ context.Context, b json.RawMessage) (string, error) {
		var v struct{ ID string }
		if e := json.Unmarshal(b, &v); e != nil {
			return fail(e)
		}
		s.mu.RLock()
		r, ok := s.records[v.ID]
		s.mu.RUnlock()
		if !ok || r.ConversationID != conversation {
			return fail(fmt.Errorf("artifact %q not found in this conversation", v.ID))
		}
		return result("ok", &r, nil, nil), nil
	})
	list := makeTool("artifact.list", "List artifacts associated with this conversation, optionally filtered to a turn.", nil, map[string]any{"turn": map[string]any{"type": "integer", "description": "Optional assistant turn number"}}, func(_ context.Context, b json.RawMessage) (string, error) {
		var v struct {
			Turn int `json:"turn"`
		}
		if e := json.Unmarshal(b, &v); e != nil {
			return fail(e)
		}
		s.mu.RLock()
		defer s.mu.RUnlock()
		var rs []Record
		for _, r := range s.records {
			if r.ConversationID == conversation && (v.Turn == 0 || r.Turn == v.Turn) {
				rs = append(rs, r)
			}
		}
		return result("ok", nil, rs, nil), nil
	})
	del := makeTool("artifact.delete", "Delete an artifact from this conversation.", []string{"id"}, map[string]any{"id": str("Artifact ID")}, func(_ context.Context, b json.RawMessage) (string, error) {
		var v struct{ ID string }
		if e := json.Unmarshal(b, &v); e != nil {
			return fail(e)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		r, ok := s.records[v.ID]
		if !ok || r.ConversationID != conversation {
			return fail(fmt.Errorf("artifact %q not found in this conversation", v.ID))
		}
		delete(s.records, v.ID)
		return result("deleted", &r, nil, nil), nil
	})
	export := makeTool("artifact.export", "Return the artifact payload in a requested format for the caller to save.", []string{"id", "format"}, map[string]any{"id": str("Artifact ID"), "format": str("Requested format, such as json")}, func(_ context.Context, b json.RawMessage) (string, error) {
		var v struct{ ID, Format string }
		if e := json.Unmarshal(b, &v); e != nil {
			return fail(e)
		}
		if !strings.EqualFold(v.Format, "json") {
			return fail(fmt.Errorf("unsupported export format %q; supported format: json", v.Format))
		}
		s.mu.RLock()
		r, ok := s.records[v.ID]
		s.mu.RUnlock()
		if !ok || r.ConversationID != conversation {
			return fail(fmt.Errorf("artifact %q not found in this conversation", v.ID))
		}
		return result("exported", &r, nil, nil), nil
	})
	return []*tools.Tool{create, update, get, list, del, export}
}
