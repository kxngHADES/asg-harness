package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/kxngHADES/asg-harness/internal/artifacts"
)

// Structured artifacts (internal/artifacts) shown in the chat. The security
// model is in docs/artifact-renderers.md: the UI only gets content through
// ArtifactView, which validates and sanitises it, and stored files only
// through artifactFiles, which serves them under a sandbox CSP.

// artifactFilePrefix is the URL path the UI loads stored artifact files
// from: /asg-artifact/<session>/<artifact>.
const artifactFilePrefix = "/asg-artifact/"

func (a *App) artifactScope(sessionID string) (artifacts.Scope, bool) {
	if !validID(sessionID) {
		return artifacts.Scope{}, false
	}
	ls, err := a.loadLive(sessionID)
	if err != nil {
		return artifacts.Scope{}, false
	}
	return ls.sess.ArtifactScope(), true
}

// ArtifactView returns one of a session's artifacts prepared for a
// renderer. Artifacts of other conversations come back as "missing".
func (a *App) ArtifactView(sessionID, id string) artifacts.View {
	sc, ok := a.artifactScope(sessionID)
	if !ok || a.core.Artifacts == nil {
		return artifacts.View{ID: id, State: artifacts.ViewMissing, Message: "This conversation's artifacts are not available."}
	}
	v := a.core.Artifacts.View(sc, id, artifacts.RenderLimits{})
	decorate(&v)
	return v
}

// decorate fills View.HTML for formats the Go side renders to safe markup:
// Markdown (goldmark drops raw HTML; remote images are blocked) and
// highlighted source.
func decorate(v *artifacts.View) {
	if v.State != artifacts.ViewOK || v.Text == "" {
		return
	}
	switch v.Type + "/" + v.Format {
	case "document/markdown", "table/markdown":
		v.HTML = artifacts.BlockRemoteImages(RenderMarkdown(v.Text))
	case "code/source":
		var m struct {
			Language string `json:"language"`
		}
		_ = json.Unmarshal(v.Metadata, &m)
		v.HTML = highlight(v.Text, strings.ToLower(m.Language))
	}
}

// artifactFiles serves stored artifact files (images, audio, video, PDFs)
// to the UI. Only files of the named session's conversation are served,
// with a sandbox CSP and nosniff, so a file can never run script in the
// app's origin even when opened directly.
func (a *App) artifactFiles(w http.ResponseWriter, r *http.Request) {
	rest, ok := strings.CutPrefix(r.URL.Path, artifactFilePrefix)
	parts := strings.Split(rest, "/")
	if !ok || len(parts) != 2 || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	sc, ok := a.artifactScope(parts[0])
	if !ok || a.core.Artifacts == nil {
		http.NotFound(w, r)
		return
	}
	p, mt, err := a.core.Artifacts.BlobFile(sc, parts[1])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", mt)
	h.Set("Content-Security-Policy", artifacts.BlobCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Disposition", "inline")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	http.ServeContent(w, r, "", st.ModTime(), f) // supports Range for audio/video seeking
}

// assetHandler serves requests the embedded UI files don't cover.
func (a *App) assetHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, artifactFilePrefix) {
			a.artifactFiles(w, r)
			return
		}
		http.NotFound(w, r)
	})
}
