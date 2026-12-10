package artifacts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConvertKeepsExactValues(t *testing.T) {
	cases := []struct{ kind, to, in, want string }{
		{"table/json", "csv", `{"columns":["id",{"name":"total"},"tags"],"rows":[[12345678901234567890,0.10,["a","b"]],["x, y",null,true]]}`,
			"id,total,tags\n12345678901234567890,0.10,\"[\"\"a\"\",\"\"b\"\"]\"\n\"x, y\",,true\n"},
		{"table/csv", "table-json", "a,b\n007,1e3\n", "{\n  \"columns\": [\n    \"a\",\n    \"b\"\n  ],\n  \"rows\": [\n    [\n      \"007\",\n      \"1e3\"\n    ]\n  ]\n}"},
		{"table/markdown", "csv", "| a | b |\n|---|---|\n| **x** | 2 |\n", "a,b\n**x**,2\n"},
		{"data/json", "yaml", `{"big":12345678901234567890,"r":0.10,"s":"yes","n":null,"l":[1,{"k":true}]}`,
			"big: 12345678901234567890\nr: 0.10\ns: \"yes\"\n\"n\": null\nl:\n  - 1\n  - k: true\n"},
		{"data/yaml", "data-json", "a: 0.10\nb: [1, 2]\n", "{\n  \"a\": 0.10,\n  \"b\": [\n    1,\n    2\n  ]\n}\n"},
		{"code/log", "txt", "\x1b[31mFAIL\x1b[0m done\x1b]0;t\x07", "FAIL done"},
		{"code/diff", "patch", "@@ -1 +1 @@\n-a\n+b\n", "@@ -1 +1 @@\n-a\n+b\n"},
		{"chart/vega-lite", "data-csv", `{"mark":"bar","data":{"values":[{"m":"Jan","v":0.10},{"m":"Feb","v":2,"extra":"x"}]}}`, "m,v,extra\nJan,0.10,\nFeb,2,x\n"},
		{"chart/vega-lite", "data-json", `{"mark":"bar","data":{"values":[{"v":12345678901234567890}]}}`, "[\n  {\n    \"v\": 12345678901234567890\n  }\n]\n"},
	}
	for _, c := range cases {
		typ, format, _ := strings.Cut(c.kind, "/")
		out, ext, mt, err := Convert(typ, format, c.to, []byte(c.in))
		if err != nil {
			t.Errorf("%s → %s: %v", c.kind, c.to, err)
			continue
		}
		if string(out) != c.want {
			t.Errorf("%s → %s:\n got %q\nwant %q", c.kind, c.to, out, c.want)
		}
		if ext == "" || mt == "" {
			t.Errorf("%s → %s: ext %q media %q", c.kind, c.to, ext, mt)
		}
	}
}

func TestConvertRefusesWhatIsNotOffered(t *testing.T) {
	for _, c := range [][3]string{{"diagram", "mermaid", "pdf"}, {"document", "markdown", "pdf"}, {"table", "csv", "csv"}, {"media", "reference", "png"}} {
		if _, _, _, err := Convert(c[0], c[1], c[2], []byte("x")); code(err) != CodeUnsupportedFormat || !strings.Contains(err.Error(), "supported:") {
			t.Errorf("%v: %v", c, err)
		}
	}
	if _, _, _, err := Convert("chart", "vega-lite", "data-csv", []byte(`{"mark":"bar","data":{"url":"x.csv"}}`)); code(err) != CodeInvalidContent {
		t.Errorf("chart without inline data: %v", err)
	}
	big := make([]byte, maxConvertBytes+1)
	if _, _, _, err := Convert("code", "diff", "txt", big); code(err) != CodePayloadTooLarge {
		t.Errorf("over the limit: %v", err)
	}
}

func TestExportTargetsMatchConversions(t *testing.T) {
	for kind := range registry {
		for format := range registry[kind] {
			for _, x := range ExportTargets(kind, format) {
				if x.Format == "json" || x.Format == "native" {
					continue
				}
				if x.Lossy != (x.Warning != "") {
					t.Errorf("%s/%s %s: lossy %v with warning %q", kind, format, x.Format, x.Lossy, x.Warning)
				}
				if strings.Contains(strings.ToLower(x.Label), "pdf") {
					t.Errorf("%s/%s offers PDF, which is not supported", kind, format)
				}
			}
		}
	}
	for kind := range registry {
		for format := range registry[kind] {
			seen := map[string]bool{}
			for _, x := range ExportTargets(kind, format) {
				if seen[x.Format] {
					t.Errorf("%s/%s lists export %q twice", kind, format, x.Format)
				}
				seen[x.Format] = true
			}
		}
	}
	if !hasExport(ExportTargets("table", "json"), "csv") || !hasExport(ExportTargets("data", "json"), "yaml") || !hasExport(ExportTargets("code", "diff"), "patch") {
		t.Fatal("expected conversions missing")
	}
}

func TestStoreExportConverts(t *testing.T) {
	s, _ := OpenStore(t.TempDir())
	a := mustCreate(t, s, scopeA, Input{Type: "table", Format: "json", Title: "Q3 / sales <final>", Content: json.RawMessage(`{"columns":["n"],"rows":[[12345678901234567890]]}`)})
	_, f, err := s.Export(scopeA, a.ID, "CSV")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(f.Path)
	if string(b) != "n\n12345678901234567890\n" || f.MediaType != "text/csv" {
		t.Fatalf("csv export %q %s", b, f.MediaType)
	}
	if base := filepath.Base(f.Path); strings.ContainsAny(base, `/\<>:"|?* `) || !strings.HasSuffix(base, ".csv") {
		t.Fatalf("unsafe file name %q", base)
	}
	if _, _, err := s.Export(scopeA, a.ID, "yaml"); code(err) != CodeUnsupportedFormat || !strings.Contains(err.Error(), "csv") {
		t.Fatalf("unsupported export: %v", err)
	}
}
