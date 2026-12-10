package artifacts

import (
	"context"
	"encoding/json"
	"testing"
)

func TestRefsFromToolResults(t *testing.T) {
	s := NewStore()
	m := toolMap(s, scopeA, func() int { return 3 })
	exec := func(name, args string) string {
		t.Helper()
		out, err := m[name].Run(context.Background(), json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	created := exec("artifact.create", `{"type":"diagram","format":"mermaid","title":"Flow","content":"flowchart LR\n a-->b"}`)
	refs := RefsFromResult("artifact.create", "call_1", created)
	if len(refs) != 1 {
		t.Fatalf("refs = %v", refs)
	}
	r := refs[0]
	if r.Action != "created" || r.Revision != 1 || r.Turn != 3 || r.ToolCallID != "call_1" || r.Title != "Flow" || r.Type != "diagram" || r.Display != "inline" {
		t.Errorf("ref = %+v", r)
	}
	updated := exec("artifact.update", `{"id":"`+r.ID+`","title":"Flow v2"}`)
	if u := RefsFromResult("artifact_update", "call_2", updated); len(u) != 1 || u[0].Action != "updated" || u[0].Revision != 2 || u[0].ID != r.ID {
		t.Errorf("update refs = %v", u)
	}
	for name, out := range map[string]string{
		"artifact.get":    exec("artifact.get", `{"id":"`+r.ID+`"}`),
		"artifact.list":   exec("artifact.list", `{}`),
		"artifact.export": exec("artifact.export", `{"id":"`+r.ID+`","format":"json"}`),
		"artifact.delete": exec("artifact.delete", `{"id":"`+r.ID+`"}`),
		"artifact.create": exec("artifact.create", `{"type":"nope"}`), // error result
	} {
		if got := RefsFromResult(name, "c", out); got != nil {
			t.Errorf("%s produced refs %v", name, got)
		}
	}
	for _, bad := range []string{"", "not json", `{"status":"created"}`, `{"status":"created","artifact":{"id":"../x"}}`} {
		if got := RefsFromResult("artifact.create", "c", bad); got != nil {
			t.Errorf("%q produced refs %v", bad, got)
		}
	}
	if RefsFromResult("write_file", "c", created) != nil {
		t.Error("non-artifact tool produced refs")
	}
}

func TestIsTool(t *testing.T) {
	for name, want := range map[string]bool{"artifact.create": true, "artifact_list": true, "artifacts": false, "write_file": false, "": false} {
		if IsTool(name) != want {
			t.Errorf("IsTool(%q) = %v", name, !want)
		}
	}
}
