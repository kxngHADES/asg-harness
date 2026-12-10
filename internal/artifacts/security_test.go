package artifacts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeSVGRemovesActiveContent(t *testing.T) {
	cases := map[string]struct {
		in      string
		gone    []string
		kept    []string
		removed string
	}{
		"script element":   {in: `<svg><script>alert(1)</script><rect width="1"/></svg>`, gone: []string{"script", "alert"}, kept: []string{`<rect width="1"/>`}, removed: "<script> element"},
		"uppercase script": {in: `<svg><SCRIPT>alert(1)</SCRIPT></svg>`, gone: []string{"alert"}},
		"namespaced":       {in: `<svg><svg:script>alert(1)</svg:script></svg>`, gone: []string{"alert"}},
		"event handler":    {in: `<svg onload="alert(1)"><rect onclick='x()' width="2"/></svg>`, gone: []string{"onload", "onclick", "alert"}, kept: []string{`width="2"`}, removed: "event handler attribute"},
		"javascript link":  {in: `<svg><a href="javascript:alert(1)"><text>x</text></a></svg>`, gone: []string{"javascript"}, kept: []string{"<text>x</text>"}},
		"xlink external":   {in: `<svg><use xlink:href="https://evil.example/x.svg#a"/></svg>`, gone: []string{"evil"}},
		"local use kept":   {in: `<svg><use href="#a"/></svg>`, kept: []string{`href="#a"`}},
		"foreignObject":    {in: `<svg><foreignObject><iframe src="x"></iframe><p>hi</p></foreignObject><circle r="1"/></svg>`, gone: []string{"iframe", "<p>", "foreignObject"}, kept: []string{"<circle"}},
		"animate set":      {in: `<svg><a><set attributeName="href" to="javascript:alert(1)"/><text>t</text></a></svg>`, gone: []string{"<set", "javascript"}},
		"remote image":     {in: `<svg><image href="http://track.example/p.png"/></svg>`, gone: []string{"track.example"}},
		"inline image":     {in: `<svg><image href="data:image/png;base64,iVBORw0KGgo="/></svg>`, kept: []string{"data:image/png;base64,iVBORw0KGgo="}},
		"svg data image":   {in: `<svg><image href="data:image/svg+xml;base64,PHN2Zz4="/></svg>`, gone: []string{"svg+xml"}},
		"style import":     {in: `<svg><style>@import url(https://x.example/a.css);</style><rect/></svg>`, gone: []string{"@import", "x.example"}, kept: []string{"<rect/>"}},
		"style attr url":   {in: `<svg><rect style="fill:url(https://x.example/a)"/></svg>`, gone: []string{"x.example"}},
		"local fill url":   {in: `<svg><rect fill="url(#grad)"/></svg>`, kept: []string{`fill="url(#grad)"`}},
		"doctype entity":   {in: `<!DOCTYPE svg [<!ENTITY a "aaaa">]><svg><text>&a;</text></svg>`, gone: []string{"ENTITY", "DOCTYPE"}},
		"comment":          {in: `<svg><!-- <script>x</script> --><g/></svg>`, gone: []string{"script"}},
		"case preserved":   {in: `<svg viewBox="0 0 10 10"><clipPath id="c"/><linearGradient id="g"/></svg>`, kept: []string{"viewBox", "<clipPath", "<linearGradient"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			out, notes := SanitizeSVG(c.in)
			for _, g := range c.gone {
				if strings.Contains(out, g) {
					t.Errorf("%q still contains %q", out, g)
				}
			}
			for _, k := range c.kept {
				if !strings.Contains(out, k) {
					t.Errorf("%q lost %q", out, k)
				}
			}
			if c.removed != "" && !contains(notes, c.removed) {
				t.Errorf("notes %v lack %q", notes, c.removed)
			}
		})
	}
}

func TestSanitizeSVGMalformedDoesNotPanic(t *testing.T) {
	for _, in := range []string{"", "<", "<svg", "<svg><script>", "<svg><style>", "<svg><style><![CDATA[@import 'x']]></style><rect/>", "<<<>>>", `<svg a="<script>">`, strings.Repeat("<g>", 5000)} {
		out, _ := SanitizeSVG(in)
		if strings.Contains(strings.ToLower(out), "<script") {
			t.Errorf("%q -> %q", in, out)
		}
	}
}

func TestIsolatedHTML(t *testing.T) {
	doc, notes := IsolatedHTML(`<html><head><meta http-equiv="refresh" content="0;url=https://x"><base href="https://x/"><title>t</title></head><body><script>steal()</script><p>Hi</p></body></html>`)
	for _, g := range []string{"steal", "refresh", "<base"} {
		if strings.Contains(doc, g) {
			t.Errorf("doc still contains %q: %s", g, doc)
		}
	}
	if !strings.Contains(doc, RendererCSP) || !strings.Contains(doc, "<p>Hi</p>") {
		t.Errorf("doc = %s", doc)
	}
	if len(notes) != 2 {
		t.Errorf("notes = %v", notes)
	}
	frag, _ := IsolatedHTML("<p>fragment</p>")
	if !strings.HasPrefix(frag, "<!doctype html><html><head><meta http-equiv=\"Content-Security-Policy\"") {
		t.Errorf("fragment = %s", frag)
	}
	if strings.Contains(RendererCSP, "script-src") || !strings.Contains(RendererCSP, "default-src 'none'") {
		t.Error("renderer CSP must not allow scripts")
	}
}

func TestSafeLinkAndRemoteImages(t *testing.T) {
	for u, want := range map[string]bool{
		"https://example.com/a": true, "http://x.y": true, "mailto:a@b.c": true,
		"javascript:alert(1)": false, "JAVASCRIPT:alert(1)": false, "file:///etc/passwd": false, "data:text/html,x": false,
		"vbscript:x": false, "//evil.example": false, "https://": false, "asg://artifacts/x": false,
	} {
		if got := SafeLink(u); got != want {
			t.Errorf("SafeLink(%q) = %v", u, got)
		}
	}
	html := `<p><img src="https://track.example/p.gif" alt="logo"> <img src="data:image/png;base64,AAAA" alt="ok"> <img src="file:///c:/x.png"></p>`
	out := BlockRemoteImages(html)
	if strings.Contains(out, `<img src="https://`) || strings.Contains(out, "file:///") {
		t.Errorf("remote image kept: %s", out)
	}
	if !strings.Contains(out, `<img src="data:image/png;base64,AAAA"`) || !strings.Contains(out, "[logo]") {
		t.Errorf("out = %s", out)
	}
}

func TestPrepareValidatesBeforeRendering(t *testing.T) {
	good := sample(t, "diagram", "svg", `<svg onload="x()"><script>alert(1)</script><rect/></svg>`)
	v := Prepare(good, nil, nil, Limits{}, RenderLimits{})
	if v.State != ViewRejected || v.Code != CodeInvalidContent {
		t.Fatalf("hostile svg state = %s %s", v.State, v.Code)
	}
	if !strings.Contains(v.Text, "onload") || v.Frame != "" || v.Data != nil {
		t.Errorf("rejected view should carry escaped source only: %+v", v)
	}

	html := sample(t, "document", "html", `<p onclick="x">hi</p><script>alert(1)</script>`)
	v = Prepare(html, nil, nil, Limits{}, RenderLimits{})
	if v.State != ViewOK || strings.Contains(v.Frame, "<script") || !strings.Contains(v.Frame, RendererCSP) {
		t.Errorf("html view = %+v", v)
	}

	big := sample(t, "document", "text", strings.Repeat("é", 2000))
	v = Prepare(big, nil, nil, Limits{}, RenderLimits{MaxTextBytes: 101})
	if !v.Truncated || len(v.Text) > 101 || !json.Valid([]byte(`"`+v.Text+`"`)) {
		t.Errorf("truncation: %d bytes truncated=%v", len(v.Text), v.Truncated)
	}

	malformed := sample(t, "chart", "vega-lite", `{"mark":"bar"}`)
	malformed.Content = json.RawMessage(`{"mark":`)
	v = Prepare(malformed, nil, nil, Limits{}, RenderLimits{})
	if v.State != ViewRejected || v.Data != nil {
		t.Errorf("malformed chart view = %+v", v)
	}

	tooBig := sample(t, "document", "text", strings.Repeat("x", 300))
	v = Prepare(tooBig, nil, nil, Limits{MaxContentBytes: 100}, RenderLimits{})
	if v.State != ViewRejected || v.Code != CodePayloadTooLarge {
		t.Errorf("oversized view = %s %s", v.State, v.Code)
	}
}

func TestPrepareMissingAndDeleted(t *testing.T) {
	s := NewStore()
	sc := Scope{User: "u", Conversation: "c1"}
	a, _, err := s.Create(sc, 1, Input{Type: "document", Format: "text", Title: "Notes", Content: json.RawMessage(`"hi"`)})
	if err != nil {
		t.Fatal(err)
	}
	if v := s.View(sc, a.ID, RenderLimits{}); v.State != ViewOK || v.Text != "hi" || len(v.Exports) == 0 {
		t.Errorf("view = %+v", v)
	}
	if v := s.View(Scope{User: "u", Conversation: "other"}, a.ID, RenderLimits{}); v.State != ViewMissing || v.Text != "" || v.Title != "" {
		t.Errorf("other conversation view = %+v", v)
	}
	if _, _, err := s.Delete(sc, a.ID); err != nil {
		t.Fatal(err)
	}
	if v := s.View(sc, a.ID, RenderLimits{}); v.State != ViewDeleted || v.Title != "Notes" || v.Text != "" {
		t.Errorf("deleted view = %+v", v)
	}
	if v := s.View(sc, "art_00000000000000000000000000000000", RenderLimits{}); v.State != ViewMissing {
		t.Errorf("unknown view = %+v", v)
	}
}

func TestViewMediaAndBlobFile(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	png := filepath.Join(dir, "p.png")
	if err := os.WriteFile(png, []byte("\x89PNG\r\n\x1a\nfake"), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := Scope{User: "u", Conversation: "c"}
	ref := json.RawMessage(`{"uri":"` + fileURI(png) + `","media_type":"image/png"}`)
	var cr ContentRef
	_ = json.Unmarshal(ref, &cr)
	a, _, err := s.Create(sc, 1, Input{Type: "media", Format: "reference", Title: "Pic", ContentRef: &cr})
	if err != nil {
		t.Fatal(err)
	}
	v := s.View(sc, a.ID, RenderLimits{})
	if v.State != ViewOK || v.Media == nil || v.Media.Kind != "image" || !v.Media.Stored || !v.Media.Previewable {
		t.Fatalf("media view = %+v %+v", v, v.Media)
	}
	if v := s.View(sc, a.ID, RenderLimits{MaxMediaBytes: 3}); v.Media.Previewable {
		t.Error("media over the render limit should not be previewable")
	}
	p, mt, err := s.BlobFile(sc, a.ID)
	if err != nil || mt != "image/png" {
		t.Fatalf("BlobFile = %q %q %v", p, mt, err)
	}
	if _, _, err := s.BlobFile(Scope{User: "u", Conversation: "x"}, a.ID); err == nil {
		t.Error("BlobFile served another conversation's file")
	}
	ext, _, err := s.Create(sc, 1, Input{Type: "media", Format: "reference", Title: "Remote", ContentRef: &ContentRef{URI: "https://example.com/v.mp4", MediaType: "video/mp4"}})
	if err != nil {
		t.Fatal(err)
	}
	if v := s.View(sc, ext.ID, RenderLimits{}); v.Media.Stored || v.Media.Previewable {
		t.Errorf("external media must not be previewed: %+v", v.Media)
	}
	if _, _, err := s.BlobFile(sc, ext.ID); err == nil {
		t.Error("BlobFile served an external URI")
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func sample(t *testing.T, typ, format, content string) Artifact {
	t.Helper()
	a := valid()
	a.Type, a.Format, a.Encoding = typ, format, ""
	if registry[typ][format].encoding == EncodingJSON {
		a.Content = json.RawMessage(content)
	} else {
		a.Content = text(content)
	}
	return a
}
