package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kxngHADES/asg-harness/internal/artifacts"
	"github.com/kxngHADES/asg-harness/internal/llm"
)

// testSession saves an empty session and returns its id and artifact scope.
func testSession(t *testing.T, a *App, id string) artifacts.Scope {
	t.Helper()
	f := &SessionFile{SessionMeta: SessionMeta{ID: id, Kind: KindChat, Mode: "build", Created: time.Now(), Updated: time.Now()}}
	if err := a.store.SaveSession(f); err != nil {
		t.Fatal(err)
	}
	sc, ok := a.artifactScope(id)
	if !ok {
		t.Fatal("no scope")
	}
	return sc
}

func TestArtifactFilesAreScopedAndSandboxed(t *testing.T) {
	a := testDesktopApp(t)
	sc := testSession(t, a, "s1")
	testSession(t, a, "s2")
	src := filepath.Join(t.TempDir(), "pic.svg")
	if err := os.WriteFile(src, []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), 0o644); err != nil {
		t.Fatal(err)
	}
	u := "file://" + filepath.ToSlash(src)
	if !strings.HasPrefix(filepath.ToSlash(src), "/") {
		u = "file:///" + filepath.ToSlash(src) // C:/… on Windows
	}
	art, _, err := a.core.Artifacts.Create(sc, 1, artifacts.Input{Type: "media", Format: "reference", Title: "Pic",
		ContentRef: &artifacts.ContentRef{URI: u, MediaType: "image/svg+xml"}})
	if err != nil {
		t.Fatal(err)
	}
	h := a.assetHandler()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	w := get(artifactFilePrefix + "s1/" + art.ID)
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox") || strings.Contains(csp, "script-src") {
		t.Errorf("CSP = %q", csp)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("headers = %v", w.Header())
	}
	for _, p := range []string{
		artifactFilePrefix + "s2/" + art.ID,          // another conversation
		artifactFilePrefix + "nope/" + art.ID,        // unknown session
		artifactFilePrefix + "../s1/" + art.ID,       // traversal
		artifactFilePrefix + "s1/" + art.ID + "/x",   // extra segments
		artifactFilePrefix + "s1/art_00000000000000", // unknown artifact
		"/other",
	} {
		if w := get(p); w.Code != 404 {
			t.Errorf("%s: status %d", p, w.Code)
		}
	}
}

func TestArtifactViewDecoratesAndScopes(t *testing.T) {
	a := testDesktopApp(t)
	sc := testSession(t, a, "s1")
	testSession(t, a, "s2")
	md, _, err := a.core.Artifacts.Create(sc, 1, artifacts.Input{Type: "document", Format: "markdown", Title: "Doc",
		Content: json.RawMessage(`"# Hi\n\n<script>alert(1)</script>\n\n![t](https://track.example/p.gif)"`)})
	if err != nil {
		t.Fatal(err)
	}
	v := a.ArtifactView("s1", md.ID)
	if v.State != artifacts.ViewOK || !strings.Contains(v.HTML, "<h1") {
		t.Fatalf("view = %+v", v)
	}
	if strings.Contains(v.HTML, "<script") || strings.Contains(v.HTML, `<img src="https://`) {
		t.Errorf("unsafe html: %s", v.HTML)
	}
	if v := a.ArtifactView("s2", md.ID); v.State != artifacts.ViewMissing || v.Title != "" {
		t.Errorf("cross-conversation view = %+v", v)
	}
	if v := a.ArtifactView("../x", md.ID); v.State != artifacts.ViewMissing {
		t.Errorf("bad session view = %+v", v)
	}
}

func TestTranscriptCarriesArtifactRefs(t *testing.T) {
	a := testDesktopApp(t)
	sc := testSession(t, a, "s1")
	tools := map[string]func(context.Context, json.RawMessage) (string, error){}
	for _, tl := range a.core.Artifacts.Tools(sc, func() int { return 1 }) {
		tools[tl.Spec.Name] = tl.Run
	}
	runTool := func(name, args string) string {
		out, err := tools[name](context.Background(), json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	r1 := runTool("artifact.create", `{"type":"diagram","format":"mermaid","title":"Flow","content":"flowchart LR\n a-->b"}`)
	r2 := runTool("artifact.create", `{"type":"table","format":"csv","title":"Rows","content":"a,b\n1,2"}`)
	hist := []llm.Message{
		{Role: llm.RoleUser, Content: "old question"},
		{Role: llm.RoleAssistant, Content: "old answer with no artifacts"},
		{Role: llm.RoleUser, Content: "draw two things"},
		{Role: llm.RoleAssistant, Content: "Here they are.", ToolCalls: []llm.ToolCall{
			{ID: "c1", Name: "artifact.create", Args: json.RawMessage(`{}`)},
			{ID: "c2", Name: "artifact.create", Args: json.RawMessage(`{}`)},
			{ID: "c3", Name: "read_file", Args: json.RawMessage(`{}`)},
		}},
		{Role: llm.RoleTool, ToolCallID: "c1", Content: r1},
		{Role: llm.RoleTool, ToolCallID: "c2", Content: r2},
		{Role: llm.RoleTool, ToolCallID: "c3", Content: `{"status":"created","artifact":{"id":"art_0123456789abcdef0123456789abcdef"}}`},
		{Role: llm.RoleTool, ToolCallID: "c9", Content: "orphan"},
		{Role: llm.RoleAssistant, Content: "Done."},
	}
	f, err := a.store.LoadSession("s1")
	if err != nil {
		t.Fatal(err)
	}
	f.History = hist
	if err := a.store.SaveSession(f); err != nil {
		t.Fatal(err)
	}
	a.live = map[string]*liveSession{} // reload from disk, as after a restart
	v, err := a.OpenSession("s1")
	if err != nil {
		t.Fatal(err)
	}
	var refs []artifacts.Ref
	for _, it := range v.Items {
		if it.Tool != nil {
			refs = append(refs, it.Tool.Refs...)
		}
	}
	if len(refs) != 2 || refs[0].ToolCallID != "c1" || refs[1].Title != "Rows" || refs[0].Turn != 1 {
		t.Fatalf("refs = %+v", refs)
	}
	for _, r := range refs {
		if got := a.ArtifactView("s1", r.ID); got.State != artifacts.ViewOK {
			t.Errorf("ref %s does not resolve: %+v", r.ID, got)
		}
	}
	if _, _, err := a.core.Artifacts.Delete(sc, refs[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := a.ArtifactView("s1", refs[0].ID); got.State != artifacts.ViewDeleted || got.Title != "Flow" {
		t.Errorf("deleted ref view = %+v", got)
	}
}
