package artifacts

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExamplesValidate(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("testdata", "examples", "*.json"))
	if len(files) < 5 {
		t.Fatalf("found %d examples, want at least 5", len(files))
	}
	seen := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		a, err := Decode(b)
		if err != nil {
			t.Fatalf("%s: decode: %v", f, err)
		}
		if err := Validate(a, Limits{}); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		seen[a.Type+"/"+a.Format] = true
	}
	for _, want := range []string{"diagram/mermaid", "chart/vega-lite", "table/json", "code/diff", "media/reference"} {
		if !seen[want] {
			t.Errorf("no example for %s", want)
		}
	}
}

func valid() Artifact {
	return Artifact{SchemaVersion: SchemaVersion, ID: "art_0123456789abcdef0123456789abcdef", ConversationID: "c", Revision: 1,
		Type: "document", Format: "text", Title: "t", Display: DisplayInline, Content: json.RawMessage(`"hello"`)}
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestCheckVersion(t *testing.T) {
	for v, want := range map[string]string{"1.0": "", "1.7": "", "2.0": CodeUnsupportedVersion, "0.9": CodeUnsupportedVersion, "one": CodeUnsupportedVersion, "": CodeMissingField} {
		if got := code(CheckVersion(v)); got != want {
			t.Errorf("CheckVersion(%q) = %q, want %q", v, got, want)
		}
	}
}

func TestDecodeFutureVersions(t *testing.T) {
	if _, err := Decode([]byte(`{"schema_version":"1.3","id":"art_x","type":"hologram","future_field":true}`)); err != nil {
		t.Fatalf("a newer minor version must still decode: %v", err)
	}
	if _, err := Decode([]byte(`{"schema_version":"2.0"}`)); code(err) != CodeUnsupportedVersion {
		t.Fatalf("a new major version must be refused: %v", err)
	}
}

func TestValidateFormats(t *testing.T) {
	cases := []struct {
		typ, format, content string
		ok                   bool
	}{
		{"diagram", "mermaid", `"---\ntitle: x\n---\n%% note\nsequenceDiagram\n A->>B: hi"`, true},
		{"diagram", "mermaid", `"A --> B"`, false},
		{"diagram", "dot", `"strict digraph { a -> b }"`, true},
		{"diagram", "dot", `"a -> b"`, false},
		{"diagram", "svg", `"<svg xmlns='http://www.w3.org/2000/svg'></svg>"`, true},
		{"diagram", "svg", `"<svg onload='x()'></svg>"`, false},
		{"diagram", "svg", `"<svg><script>alert(1)</script></svg>"`, false},
		{"chart", "vega-lite", `{"layer":[]}`, true},
		{"chart", "vega-lite", `{"data":{}}`, false},
		{"chart", "vega-lite", `"mark: bar"`, false},
		{"table", "json", `{"columns":["a","b"],"rows":[[1,2]]}`, true},
		{"table", "json", `{"columns":["a","b"],"rows":[[1]]}`, false},
		{"table", "json", `{"columns":[],"rows":[]}`, false},
		{"table", "csv", `"a,b\n1,2"`, true},
		{"table", "csv", `"a,b\n1"`, false},
		{"table", "markdown", `"| a | b |\n|---|:---:|\n| 1 | 2 |"`, true},
		{"table", "markdown", `"just text"`, false},
		{"document", "markdown", `"   "`, false},
		{"code", "source", `"package main"`, true},
		{"code", "diff", `"--- a\n+++ b\n@@ -1 +1 @@\n-x\n+y"`, true},
		{"code", "diff", `"x changed to y"`, false},
		{"media", "reference", `"aGVsbG8="`, false},
	}
	for _, c := range cases {
		a := valid()
		a.Type, a.Format, a.Content = c.typ, c.format, json.RawMessage(c.content)
		err := Validate(&a, Limits{})
		if (err == nil) != c.ok {
			t.Errorf("%s/%s %s: err=%v, want ok=%v", c.typ, c.format, c.content, err, c.ok)
		}
	}
}

func TestValidateReferences(t *testing.T) {
	a := valid()
	a.Type, a.Format, a.Content = "media", "reference", nil
	a.ContentRef = &ContentRef{URI: "file:///tmp/a.mp4", MediaType: "video/mp4", SizeBytes: 10}
	if err := Validate(&a, Limits{}); err != nil || a.Encoding != EncodingRef {
		t.Fatalf("valid ref: %v (encoding %q)", err, a.Encoding)
	}
	a.ContentRef.MediaType = "application/zip"
	if code(Validate(&a, Limits{})) != CodeInvalidReference {
		t.Fatal("media type outside the allowed list must be refused")
	}
	a.ContentRef.MediaType = "image/png"
	a.ContentRef.SizeBytes = 2048
	if code(Validate(&a, Limits{MaxReferenceBytes: 1024})) != CodePayloadTooLarge {
		t.Fatal("reference size over the limit must be refused")
	}
	a.ContentRef.SizeBytes = 1
	a.Content = json.RawMessage(`"x"`)
	if code(Validate(&a, Limits{})) != CodeInvalidRequest {
		t.Fatal("content and content_ref together must be refused")
	}
}

func TestValidateEnvelope(t *testing.T) {
	mut := map[string]func(*Artifact){
		CodeMissingField:    func(a *Artifact) { a.Title = " " },
		CodePayloadTooLarge: func(a *Artifact) { a.Title = strings.Repeat("x", MaxTitleChars+1) },
		CodeInvalidRequest:  func(a *Artifact) { a.ID = "artifact-1" },
		CodeInvalidDisplay:  func(a *Artifact) { a.Display = "" },
		CodeUnknownType:     func(a *Artifact) { a.Type = "spreadsheet" },
	}
	for want, f := range mut {
		a := valid()
		f(&a)
		if got := code(Validate(&a, Limits{})); got != want {
			t.Errorf("want %s, got %s", want, got)
		}
	}
	a := valid()
	a.Metadata = json.RawMessage(`[1,2]`)
	if code(Validate(&a, Limits{})) != CodeInvalidRequest {
		t.Error("metadata must be an object")
	}
	a.Metadata = json.RawMessage(`{"k":"` + strings.Repeat("x", 100) + `"}`)
	if code(Validate(&a, Limits{MaxMetadataBytes: 50})) != CodePayloadTooLarge {
		t.Error("metadata over the limit must be refused")
	}
}
