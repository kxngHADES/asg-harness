package artifacts

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kxngHADES/asg-harness/internal/tools"
)

var scopeA = Scope{User: "u1", Conversation: "conv-a"}

func toolMap(s *Store, sc Scope, turn func() int) map[string]*tools.Tool {
	m := map[string]*tools.Tool{}
	for _, t := range s.Tools(sc, turn) {
		m[t.Spec.Name] = t
	}
	return m
}

// res is Result with the artifact decoded as a generic envelope.
type res struct {
	Status           string           `json:"status"`
	Artifact         *Artifact        `json:"artifact"`
	Artifacts        []Summary        `json:"artifacts"`
	ContentTruncated bool             `json:"content_truncated"`
	ContentPreview   string           `json:"content_preview"`
	File             *ExportFile      `json:"file"`
	Error            *Error           `json:"error"`
	Raw              map[string]any   `json:"-"`
	Extra            *json.RawMessage `json:"-"`
}

func run(t *testing.T, tool *tools.Tool, args string) res {
	t.Helper()
	out, err := tool.Run(context.Background(), json.RawMessage(args))
	if err != nil {
		t.Fatal(err)
	}
	var r res
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("invalid result %q: %v", out, err)
	}
	_ = json.Unmarshal([]byte(out), &r.Raw)
	return r
}

func TestToolsEndToEnd(t *testing.T) {
	s := NewStore()
	turn := 2
	m := toolMap(s, scopeA, func() int { return turn })
	if len(m) != 6 {
		t.Fatalf("registered %d tools, want 6", len(m))
	}
	call := func(name, args string) res { t.Helper(); return run(t, m[name], args) }

	created := call("artifact.create", `{"type":"chart","format":"vega-lite","title":"Sales","content":{"mark":"bar","data":{"values":[1,2]}}}`)
	if created.Status != "created" || created.Artifact == nil {
		t.Fatalf("create result: %+v", created)
	}
	a := created.Artifact
	if a.ID == "" || a.Turn != 2 || a.Revision != 1 || a.Display != DisplayInline || a.Encoding != EncodingJSON {
		t.Fatalf("created summary: %+v", a)
	}
	if len(a.Content) != 0 || created.Raw["artifact"].(map[string]any)["content_bytes"] == nil {
		t.Fatalf("create must return a summary without content: %+v", created.Raw)
	}
	turn = 3
	updated := call("artifact.update", `{"id":"`+a.ID+`","summary":"Q1","display":"sidepanel"}`)
	if updated.Status != "updated" || updated.Artifact.Summary != "Q1" || updated.Artifact.Turn != 3 || updated.Artifact.Revision != 2 {
		t.Fatalf("update result: %+v", updated)
	}
	if again := call("artifact.update", `{"id":"`+a.ID+`","summary":"Q1"}`); again.Status != "unchanged" || again.Artifact.Revision != 2 {
		t.Fatalf("a no-op update must not bump the revision: %+v", again)
	}
	if c := call("artifact.update", `{"id":"`+a.ID+`","title":"x","expected_revision":1}`); c.Error == nil || c.Error.Code != CodeConflict {
		t.Fatalf("stale expected_revision must conflict: %+v", c)
	}
	got := call("artifact.get", `{"id":"`+a.ID+`"}`)
	if got.Artifact == nil || !strings.Contains(string(got.Artifact.Content), `"mark":"bar"`) || got.Artifact.ConversationID != "conv-a" {
		t.Fatalf("get result: %+v", got)
	}
	if l := call("artifact.list", `{}`); len(l.Artifacts) != 1 || l.Artifacts[0].ContentBytes == 0 {
		t.Fatalf("list result: %+v", l)
	}
	if l := call("artifact.list", `{"type":"table"}`); len(l.Artifacts) != 0 {
		t.Fatalf("type filter: %+v", l)
	}
	if l := call("artifact.list", `{"turn":2}`); len(l.Artifacts) != 0 {
		t.Fatalf("turn filter (artifact was last changed in turn 3): %+v", l)
	}

	exp := call("artifact.export", `{"id":"`+a.ID+`","format":"native"}`)
	if exp.Status != "exported" || exp.File == nil || !strings.HasSuffix(exp.File.Path, ".vl.json") {
		t.Fatalf("native export: %+v", exp)
	}
	if b, err := os.ReadFile(exp.File.Path); err != nil || !strings.Contains(string(b), `"mark": "bar"`) {
		t.Fatalf("exported file: %s %v", b, err)
	}
	if e := call("artifact.export", `{"id":"`+a.ID+`","format":"pdf"}`); e.Error == nil || e.Error.Code != CodeUnsupportedFormat {
		t.Fatalf("unsupported export: %+v", e)
	}

	if d := call("artifact.delete", `{"id":"`+a.ID+`"}`); d.Status != "deleted" || d.Artifact.DeletedAt == nil {
		t.Fatalf("delete result: %+v", d)
	}
	if d := call("artifact.delete", `{"id":"`+a.ID+`"}`); d.Status != "already_deleted" {
		t.Fatalf("delete must be idempotent: %+v", d)
	}
	if g := call("artifact.get", `{"id":"`+a.ID+`"}`); g.Error == nil || g.Error.Code != CodeDeleted {
		t.Fatalf("get of a deleted artifact: %+v", g)
	}
	if u := call("artifact.update", `{"id":"`+a.ID+`","title":"y"}`); u.Error == nil || u.Error.Code != CodeDeleted {
		t.Fatalf("update of a deleted artifact: %+v", u)
	}
	if l := call("artifact.list", `{}`); len(l.Artifacts) != 0 {
		t.Fatalf("deleted artifacts are hidden by default: %+v", l)
	}
	if l := call("artifact.list", `{"include_deleted":true}`); len(l.Artifacts) != 1 {
		t.Fatalf("include_deleted: %+v", l)
	}
}

func TestAccessIsScoped(t *testing.T) {
	s := NewStore()
	mine := toolMap(s, scopeA, func() int { return 1 })
	a := run(t, mine["artifact.create"], `{"type":"document","format":"text","title":"secret","content":"x"}`).Artifact
	for name, sc := range map[string]Scope{
		"other conversation": {User: "u1", Conversation: "conv-b"},
		"other user":         {User: "u2", Conversation: "conv-a"},
		"other workspace":    {User: "u1", Workspace: "w2", Conversation: "conv-a"},
	} {
		other := toolMap(s, sc, func() int { return 1 })
		for _, tool := range []string{"artifact.get", "artifact.update", "artifact.delete"} {
			r := run(t, other[tool], `{"id":"`+a.ID+`","title":"stolen"}`)
			if r.Error == nil || r.Error.Code != CodeNotFound {
				t.Errorf("%s %s: want not_found, got %+v", name, tool, r)
			}
		}
		if r := run(t, other["artifact.export"], `{"id":"`+a.ID+`","format":"json"}`); r.Error == nil || r.Error.Code != CodeNotFound {
			t.Errorf("%s export: %+v", name, r)
		}
		if r := run(t, other["artifact.list"], `{}`); len(r.Artifacts) != 0 {
			t.Errorf("%s list leaks: %+v", name, r.Artifacts)
		}
	}
	if g := run(t, mine["artifact.get"], `{"id":"`+a.ID+`"}`); g.Artifact == nil || g.Artifact.Title != "secret" {
		t.Fatalf("owner lost access or data changed: %+v", g)
	}
}

func TestCreateIsIdempotent(t *testing.T) {
	m := toolMap(NewStore(), scopeA, func() int { return 1 })
	args := `{"type":"diagram","format":"mermaid","title":"Flow","content":"graph TD\n a-->b"}`
	first := run(t, m["artifact.create"], args)
	second := run(t, m["artifact.create"], args)
	if second.Status != "exists" || second.Artifact.ID != first.Artifact.ID {
		t.Fatalf("an identical retry in the same turn must return the first artifact: %+v", second)
	}
	k1 := run(t, m["artifact.create"], `{"idempotency_key":"k","type":"document","format":"text","title":"A","content":"one"}`)
	k2 := run(t, m["artifact.create"], `{"idempotency_key":"k","type":"document","format":"text","title":"A","content":"one"}`)
	if k2.Status != "exists" || k2.Artifact.ID != k1.Artifact.ID {
		t.Fatalf("same idempotency key: %+v", k2)
	}
	if k3 := run(t, m["artifact.create"], `{"idempotency_key":"k","type":"document","format":"text","title":"A","content":"two"}`); k3.Error == nil || k3.Error.Code != CodeConflict {
		t.Fatalf("reused key with different content must conflict: %+v", k3)
	}
	if l := run(t, m["artifact.list"], `{}`); len(l.Artifacts) != 2 {
		t.Fatalf("want 2 artifacts, got %d", len(l.Artifacts))
	}
}

func TestToolErrorsCarryCodes(t *testing.T) {
	s := NewStore()
	s.Limits = func() Limits { return Limits{MaxContentBytes: 64} }
	m := toolMap(s, scopeA, func() int { return 1 })
	cases := []struct{ tool, args, code string }{
		{"artifact.create", `{"type":"chart","format":"vega-lite","title":"missing content"}`, CodeMissingField},
		{"artifact.create", `{"type":"hologram","format":"x","title":"t","content":"x"}`, CodeUnknownType},
		{"artifact.create", `{"type":"diagram","format":"plantuml","title":"t","content":"@startuml"}`, CodeUnsupportedFormat},
		{"artifact.create", `{"schema_version":"2.0","type":"diagram","format":"mermaid","title":"t","content":"graph TD"}`, CodeUnsupportedVersion},
		{"artifact.create", `{"type":"diagram","format":"mermaid","title":"t","content":"hello world"}`, CodeInvalidContent},
		{"artifact.create", `{"type":"document","format":"text","title":"t","content":"` + strings.Repeat("x", 100) + `"}`, CodePayloadTooLarge},
		{"artifact.create", `{"type":"diagram","format":"mermaid","title":"t","display":"popup","content":"graph TD"}`, CodeInvalidDisplay},
		{"artifact.create", `{"type":"media","format":"reference","title":"t","content_ref":{"uri":"ftp://x/y.png","media_type":"image/png"}}`, CodeInvalidReference},
		{"artifact.create", `{"type":`, CodeInvalidRequest},
		{"artifact.get", `{}`, CodeMissingField},
		{"artifact.get", `{"id":"art_00000000000000000000000000000000"}`, CodeNotFound},
		{"artifact.delete", `{"id":"nope"}`, CodeNotFound},
		{"artifact.update", `{"id":"art_00000000000000000000000000000000","mode":"replace"}`, CodeNotFound},
	}
	for _, c := range cases {
		r := run(t, m[c.tool], c.args)
		if r.Status != "error" || r.Error == nil || r.Error.Code != c.code || r.Error.Message == "" {
			t.Errorf("%s %s: got %+v, want code %s", c.tool, c.args, r.Error, c.code)
		}
	}
	if r := run(t, m["artifact.create"], cases[1].args); !strings.Contains(r.Error.Message, "diagram") {
		t.Errorf("unknown type error should list supported types: %s", r.Error.Message)
	}
}

func TestUpdateModes(t *testing.T) {
	m := toolMap(NewStore(), scopeA, func() int { return 1 })
	a := run(t, m["artifact.create"], `{"type":"document","format":"markdown","title":"Notes","summary":"s","content":"# Hi","metadata":{"k":1}}`).Artifact
	if bad := run(t, m["artifact.update"], `{"id":"`+a.ID+`","format":"csv"}`); bad.Error == nil || bad.Error.Code != CodeUnsupportedFormat {
		t.Fatalf("format not valid for type must be refused: %+v", bad)
	}
	if bad := run(t, m["artifact.update"], `{"id":"`+a.ID+`","mode":"replace","title":"T"}`); bad.Error == nil || bad.Error.Code != CodeMissingField {
		t.Fatalf("replace without payload: %+v", bad)
	}
	rep := run(t, m["artifact.update"], `{"id":"`+a.ID+`","mode":"replace","type":"table","format":"csv","title":"Data","content":"a,b\n1,2"}`)
	if rep.Status != "updated" || rep.Artifact.ID != a.ID || rep.Artifact.Summary != "" || rep.Artifact.Type != "table" {
		t.Fatalf("replace: %+v", rep)
	}
	got := run(t, m["artifact.get"], `{"id":"`+a.ID+`"}`).Artifact
	if len(got.Metadata) != 0 || got.Encoding != EncodingText || got.Revision != 2 {
		t.Fatalf("replace must reset omitted fields: %+v", got)
	}
	ref := run(t, m["artifact.update"], `{"id":"`+a.ID+`","content_ref":{"uri":"https://example.com/big.csv","media_type":"text/csv"}}`)
	if ref.Status != "updated" || ref.Artifact.Encoding != EncodingRef {
		t.Fatalf("switch to content_ref: %+v", ref)
	}
}

func TestGetTruncatesLargeContent(t *testing.T) {
	s := NewStore()
	s.Limits = func() Limits { return Limits{MaxResultBytes: 100} }
	m := toolMap(s, scopeA, func() int { return 1 })
	a := run(t, m["artifact.create"], `{"type":"document","format":"text","title":"Long","content":"`+strings.Repeat("é", 200)+`"}`).Artifact
	g := run(t, m["artifact.get"], `{"id":"`+a.ID+`"}`)
	if !g.ContentTruncated || len(g.Artifact.Content) != 0 || g.ContentPreview == "" || !strings.HasSuffix(g.ContentPreview, "…") {
		t.Fatalf("large content must be summarised: %+v", g)
	}
	if !json.Valid([]byte(`"` + g.ContentPreview + `"`)) {
		t.Fatal("preview cut inside a rune")
	}
	if g.Raw["artifact"].(map[string]any)["content_bytes"].(float64) < 400 {
		t.Fatalf("content_bytes missing: %+v", g.Raw)
	}
}
