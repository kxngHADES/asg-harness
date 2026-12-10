package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kxngHADES/asg-harness/internal/artifacts"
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
