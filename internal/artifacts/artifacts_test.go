package artifacts

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kxngHADES/asg-harness/internal/tools"
)

func toolMap(s *Store, conv string, turn func() int) map[string]*tools.Tool {
	m := map[string]*tools.Tool{}
	for _, t := range s.Tools(conv, turn) {
		m[t.Spec.Name] = t
	}
	return m
}

func run(t *testing.T, tool *tools.Tool, args string) Envelope {
	t.Helper()
	out, err := tool.Run(context.Background(), json.RawMessage(args))
	if err != nil {
		t.Fatal(err)
	}
	var e Envelope
	if err := json.Unmarshal([]byte(out), &e); err != nil {
		t.Fatalf("invalid envelope %q: %v", out, err)
	}
	return e
}

func TestToolsCreateAndRetrieveScopedArtifacts(t *testing.T) {
	s := NewStore()
	turn := 2
	byName := toolMap(s, "conv-a", func() int { return turn })
	if len(byName) != 6 {
		t.Fatalf("registered %d tools, want 6", len(byName))
	}
	call := func(name, args string) Envelope { t.Helper(); return run(t, byName[name], args) }

	created := call("artifact.create", `{"type":"chart","format":"vega-lite","title":"Sales","content":{"mark":"bar","data":{"values":[1,2]}}}`)
	if created.Status != "created" || created.Artifact == nil {
		t.Fatalf("create result: %+v", created)
	}
	a := created.Artifact
	if a.ID == "" || a.ConversationID != "conv-a" || a.Turn != 2 || a.Revision != 1 {
		t.Fatalf("artifact association: %+v", a)
	}
	if a.SchemaVersion != SchemaVersion || a.Display != DisplayInline || a.Encoding != EncodingJSON || a.CreatedBy != "assistant" {
		t.Fatalf("envelope defaults: %+v", a)
	}
	turn = 3
	updated := call("artifact.update", `{"id":"`+a.ID+`","summary":"Q1","display":"sidepanel"}`)
	if updated.Status != "updated" || updated.Artifact.Summary != "Q1" || updated.Artifact.Turn != 3 || updated.Artifact.Revision != 2 || updated.Artifact.Display != "sidepanel" {
		t.Fatalf("update result: %+v", updated)
	}
	if string(updated.Artifact.Content) != string(a.Content) {
		t.Fatalf("display change must not touch content: %s", updated.Artifact.Content)
	}
	got := call("artifact.get", `{"id":"`+a.ID+`"}`)
	if got.Artifact == nil || !strings.Contains(string(got.Artifact.Content), `"mark":"bar"`) {
		t.Fatalf("get result: %+v", got)
	}
	if listed := call("artifact.list", `{}`); len(listed.Artifacts) != 1 {
		t.Fatalf("list result: %+v", listed)
	}
	if listed := call("artifact.list", `{"type":"table"}`); len(listed.Artifacts) != 0 {
		t.Fatalf("type filter: %+v", listed)
	}
	denied := run(t, toolMap(NewStore(), "conv-b", func() int { return 1 })["artifact.get"], `{"id":"`+a.ID+`"}`)
	if denied.Status != "error" || denied.Error == nil || denied.Error.Code != CodeNotFound {
		t.Fatalf("cross-conversation access should be a not_found error: %+v", denied)
	}
	if exp := call("artifact.export", `{"id":"`+a.ID+`","format":"pdf"}`); exp.Status != "error" || exp.Error.Code != CodeUnsupportedFormat {
		t.Fatalf("unsupported export: %+v", exp)
	}
	if deleted := call("artifact.delete", `{"id":"`+a.ID+`"}`); deleted.Status != "deleted" {
		t.Fatalf("delete result: %+v", deleted)
	}
}

func TestToolErrorsCarryCodes(t *testing.T) {
	s := NewStore()
	s.Limits = func() Limits { return Limits{MaxContentBytes: 64} }
	create := toolMap(s, "conv", func() int { return 1 })["artifact.create"]
	cases := []struct{ args, code string }{
		{`{"type":"chart","format":"vega-lite","title":"missing content"}`, CodeMissingField},
		{`{"type":"hologram","format":"x","title":"t","content":"x"}`, CodeUnknownType},
		{`{"type":"diagram","format":"plantuml","title":"t","content":"@startuml"}`, CodeUnsupportedFormat},
		{`{"schema_version":"2.0","type":"diagram","format":"mermaid","title":"t","content":"graph TD"}`, CodeUnsupportedVersion},
		{`{"type":"diagram","format":"mermaid","title":"t","content":"hello world"}`, CodeInvalidContent},
		{`{"type":"document","format":"text","title":"t","content":"` + strings.Repeat("x", 100) + `"}`, CodePayloadTooLarge},
		{`{"type":"diagram","format":"mermaid","title":"t","display":"popup","content":"graph TD"}`, CodeInvalidDisplay},
		{`{"type":"media","format":"reference","title":"t","content_ref":{"uri":"ftp://x/y.png","media_type":"image/png"}}`, CodeInvalidReference},
	}
	for _, c := range cases {
		e := run(t, create, c.args)
		if e.Status != "error" || e.Error == nil || e.Error.Code != c.code || e.Error.Message == "" {
			t.Errorf("%s: got %+v, want code %s", c.args, e.Error, c.code)
		}
	}
	unknown := run(t, create, cases[1].args)
	if !strings.Contains(unknown.Error.Message, "diagram") {
		t.Errorf("unknown type error should list supported types: %s", unknown.Error.Message)
	}
}

func TestUpdateRevalidatesAndSwitchesToReference(t *testing.T) {
	m := toolMap(NewStore(), "conv", func() int { return 1 })
	a := run(t, m["artifact.create"], `{"type":"document","format":"markdown","title":"Notes","content":"# Hi"}`).Artifact
	if bad := run(t, m["artifact.update"], `{"id":"`+a.ID+`","format":"csv"}`); bad.Error == nil || bad.Error.Code != CodeUnsupportedFormat {
		t.Fatalf("format not valid for type must be refused: %+v", bad)
	}
	ref := run(t, m["artifact.update"], `{"id":"`+a.ID+`","content_ref":{"uri":"asg://artifacts/x/notes.md","media_type":"text/markdown","size_bytes":9000000}}`)
	if ref.Status != "updated" || ref.Artifact.Encoding != EncodingRef || len(ref.Artifact.Content) != 0 {
		t.Fatalf("switch to content_ref: %+v", ref)
	}
	if got := run(t, m["artifact.get"], `{"id":"`+a.ID+`"}`); got.Artifact.Revision != 2 {
		t.Fatalf("failed update must not bump revision: %+v", got.Artifact)
	}
}
