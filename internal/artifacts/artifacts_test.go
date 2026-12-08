package artifacts

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kxngHADES/asg-harness/internal/tools"
)

func TestToolsCreateAndRetrieveScopedArtifacts(t *testing.T) {
	s := NewStore()
	turn := 2
	byName := map[string]*tools.Tool{}
	for _, tool := range s.Tools("conv-a", func() int { return turn }) {
		byName[tool.Spec.Name] = tool
	}
	if len(byName) != 6 {
		t.Fatalf("registered %d tools, want 6", len(byName))
	}
	call := func(name, args string) Envelope {
		t.Helper()
		out, err := byName[name].Run(context.Background(), json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		var e Envelope
		if err := json.Unmarshal([]byte(out), &e); err != nil {
			t.Fatalf("invalid envelope %q: %v", out, err)
		}
		return e
	}
	created := call("artifact.create", `{"type":"chart","title":"Sales","content":{"values":[1,2]}}`)
	if created.Status != "created" || created.Artifact == nil {
		t.Fatalf("create result: %+v", created)
	}
	a := created.Artifact
	if a.ID == "" || a.ConversationID != "conv-a" || a.Turn != 2 {
		t.Fatalf("artifact association: %+v", a)
	}
	turn = 3
	updated := call("artifact.update", `{"id":"`+a.ID+`","summary":"Q1"}`)
	if updated.Status != "updated" || updated.Artifact.Summary != "Q1" || updated.Artifact.Turn != 3 {
		t.Fatalf("update result: %+v", updated)
	}
	got := call("artifact.get", `{"id":"`+a.ID+`"}`)
	if got.Artifact == nil || string(got.Artifact.Content) != `{"values":[1,2]}` {
		t.Fatalf("get result: %+v", got)
	}
	listed := call("artifact.list", `{}`)
	if len(listed.Artifacts) != 1 {
		t.Fatalf("list result: %+v", listed)
	}
	other := NewStore().Tools("conv-b", func() int { return 1 })[2]
	out, err := other.Run(context.Background(), json.RawMessage(`{"id":"`+a.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	var denied Envelope
	_ = json.Unmarshal([]byte(out), &denied)
	if denied.Status != "error" || denied.Error == nil {
		t.Fatalf("cross-conversation access should be structured error: %s", out)
	}
	deleted := call("artifact.delete", `{"id":"`+a.ID+`"}`)
	if deleted.Status != "deleted" {
		t.Fatalf("delete result: %+v", deleted)
	}
	if exp := call("artifact.export", `{"id":"`+a.ID+`","format":"pdf"}`); exp.Status != "error" {
		t.Fatalf("unsupported export: %+v", exp)
	}
}

func TestCreateValidationReturnsStructuredError(t *testing.T) {
	tool := NewStore().Tools("conv", func() int { return 1 })[0]
	out, err := tool.Run(context.Background(), json.RawMessage(`{"type":"chart","title":"missing content"}`))
	if err != nil {
		t.Fatal(err)
	}
	var e Envelope
	if err := json.Unmarshal([]byte(out), &e); err != nil {
		t.Fatal(err)
	}
	if e.Status != "error" || e.Error == nil || e.Error.Code == "" {
		t.Fatalf("expected structured validation error, got %s", out)
	}
}
