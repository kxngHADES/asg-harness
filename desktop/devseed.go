//go:build devserve

package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kxngHADES/asg-harness/internal/llm"
)

// seedDemo creates a chat ("Artifact gallery") whose assistant turn made one
// artifact of every kind the desktop renders, so renderers can be checked in
// a browser: go run -tags devserve . -seed
func seedDemo(a *App) (string, error) {
	id := "demo-artifacts"
	f := &SessionFile{SessionMeta: SessionMeta{ID: id, Title: "Artifact gallery", Kind: KindChat, Mode: "build", Created: time.Now(), Updated: time.Now()}}
	if err := a.store.SaveSession(f); err != nil {
		return "", err
	}
	delete(a.live, id)
	ls, err := a.loadLive(id)
	if err != nil {
		return "", err
	}
	sc := ls.sess.ArtifactScope()
	run := map[string]func(context.Context, json.RawMessage) (string, error){}
	for _, t := range a.core.Artifacts.Tools(sc, func() int { return 1 }) {
		run[t.Spec.Name] = t.Run
	}
	media := seedMedia()
	calls := demoArtifacts(media)
	asst := llm.Message{Role: llm.RoleAssistant, Content: "Here is one artifact of each kind."}
	var results []llm.Message
	for i, args := range calls {
		cid := fmt.Sprintf("seed_%d", i)
		out, err := run["artifact.create"](context.Background(), json.RawMessage(args))
		if err != nil {
			return "", err
		}
		asst.ToolCalls = append(asst.ToolCalls, llm.ToolCall{ID: cid, Name: "artifact.create", Args: json.RawMessage(args)})
		results = append(results, llm.Message{Role: llm.RoleTool, ToolCallID: cid, Content: out})
	}
	missing := `{"status":"created","artifact":{"id":"art_00000000000000000000000000000000","type":"chart","format":"vega-lite","title":"A purged chart","display":"inline","revision":1}}`
	asst.ToolCalls = append(asst.ToolCalls, llm.ToolCall{ID: "seed_missing", Name: "artifact.create", Args: json.RawMessage(`{}`)})
	results = append(results, llm.Message{Role: llm.RoleTool, ToolCallID: "seed_missing", Content: missing})
	hist := append([]llm.Message{{Role: llm.RoleUser, Content: "Show me every kind of artifact."}, asst}, results...)
	hist = append(hist, llm.Message{Role: llm.RoleAssistant, Content: "That's the gallery."})
	f.History = hist
	f.Messages = 2
	ls.mu.Lock()
	ls.file, ls.sess.History = f, hist
	ls.mu.Unlock()
	return id, a.store.SaveSession(f)
}

// seedMedia writes a small PNG next to the store and returns its path.
func seedMedia() string {
	p := filepath.Join(os.TempDir(), "asg-seed.png")
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 2, 0, 0, 0, 2, 8, 2, 0, 0, 0, 0xfd, 0xd4, 0x9a, 0x73, 0, 0, 0, 22, 'I', 'D', 'A', 'T', 0x78, 0x9c, 0x63, 0xf8, 0xcf, 0xc0, 0xf0, 0x9f, 0x81, 0xe1, 0x3f, 0x03, 0x03, 0x03, 0x00, 0x1d, 0xf0, 0x04, 0x7d, 0xa4, 0x91, 0x8c, 0x4d, 0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}
	_ = os.WriteFile(p, png, 0o644)
	return p
}

func demoArtifacts(png string) []string {
	u := "file:///" + filepath.ToSlash(png)
	if filepath.ToSlash(png)[0] == '/' {
		u = "file://" + filepath.ToSlash(png)
	}
	j := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	return []string{
		j(map[string]any{"type": "diagram", "format": "mermaid", "title": "Request flow", "content": "flowchart LR\n  U[User] -->|asks| A{Agent}\n  A -->|tool call| T[(Tools)]\n  A -->|reply| U"}),
		j(map[string]any{"type": "diagram", "format": "mermaid", "title": "Turn sequence", "content": "sequenceDiagram\n  participant U as User\n  participant A as Agent\n  U->>A: question\n  A-->>U: answer"}),
		j(map[string]any{"type": "diagram", "format": "mermaid", "title": "Broken diagram", "content": "flowchart LR\n  A --> \n  ((( nope"}),
		j(map[string]any{"type": "diagram", "format": "svg", "title": "Sanitised SVG", "content": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 60"><image href="https://tracker.example/pixel.png"/><rect width="120" height="60" rx="8" fill="#4c8dff"/><text x="60" y="36" text-anchor="middle" fill="#fff" font-size="16">safe</text></svg>`}),
		j(map[string]any{"type": "chart", "format": "vega-lite", "title": "Revenue by month", "content": map[string]any{"mark": "bar", "data": map[string]any{"values": []map[string]any{{"month": "Jan", "region": "EU", "rev": 12}, {"month": "Jan", "region": "US", "rev": 18}, {"month": "Feb", "region": "EU", "rev": 15}, {"month": "Feb", "region": "US", "rev": 21}, {"month": "Mar", "region": "EU", "rev": 9}, {"month": "Mar", "region": "US", "rev": 25}}}, "encoding": map[string]any{"x": map[string]any{"field": "month", "type": "ordinal"}, "y": map[string]any{"field": "rev", "type": "quantitative", "title": "Revenue (k)"}, "color": map[string]any{"field": "region", "type": "nominal"}}}}),
		j(map[string]any{"type": "chart", "format": "vega-lite", "title": "Latency", "content": map[string]any{"mark": map[string]any{"type": "line", "point": true}, "data": map[string]any{"values": []map[string]any{{"t": "2026-12-01", "ms": 120}, {"t": "2026-12-02", "ms": 95}, {"t": "2026-12-03", "ms": 140}, {"t": "2026-12-04", "ms": 80}}}, "encoding": map[string]any{"x": map[string]any{"field": "t", "type": "temporal"}, "y": map[string]any{"field": "ms", "type": "quantitative"}}}}),
		j(map[string]any{"type": "chart", "format": "vega-lite", "title": "Share", "content": map[string]any{"mark": map[string]any{"type": "arc", "innerRadius": 50}, "data": map[string]any{"values": []map[string]any{{"k": "Docs", "n": 4}, {"k": "Code", "n": 9}, {"k": "Data", "n": 3}}}, "encoding": map[string]any{"theta": map[string]any{"field": "n", "type": "quantitative"}, "color": map[string]any{"field": "k", "type": "nominal"}}}}),
		j(map[string]any{"type": "table", "format": "json", "title": "Orders", "content": json.RawMessage(`{"columns":["id","customer","total"],"rows":[[1,"Acme",1250.50],[2,"Globex",12345678901234567890],[3,"Initech",0.10],[4,"Umbrella",-42]]}`)}),
		j(map[string]any{"type": "table", "format": "csv", "title": "Cities", "content": "city,country,population\nLagos,Nigeria,15388000\nCairo,Egypt,10100000\nJohannesburg,South Africa,5635000\n"}),
		j(map[string]any{"type": "media", "format": "reference", "title": "Tiny image", "content_ref": map[string]any{"uri": u, "media_type": "image/png"}}),
		j(map[string]any{"type": "media", "format": "reference", "title": "Beep", "metadata": map[string]any{"transcript": "[0:00] A one-second 440 Hz tone."}, "content_ref": map[string]any{"uri": fileURI(seedFile("asg-seed.wav", wavTone())), "media_type": "audio/wav"}}),
		j(map[string]any{"type": "media", "format": "reference", "title": "One-page PDF", "content_ref": map[string]any{"uri": fileURI(seedFile("asg-seed.pdf", tinyPDF())), "media_type": "application/pdf"}}),
		j(map[string]any{"type": "media", "format": "reference", "title": "Scan (TIFF)", "content_ref": map[string]any{"uri": fileURI(seedFile("asg-seed.tif", []byte("II*\x00not really a tiff"))), "media_type": "image/tiff"}}),
		j(map[string]any{"type": "document", "format": "markdown", "title": "Release notes", "content": "# Release 1.2\n\n- **Charts** render inline.\n- Tables sort and filter.\n\n![tracker](https://tracker.example/p.gif)\n\nSee [the docs](https://example.com/docs).\n\n<script>alert(1)</script>\n"}),
		j(map[string]any{"type": "document", "format": "text", "title": "notes.txt", "content": "Plain text keeps   spacing\nand <b>tags</b> as text.\n"}),
		j(map[string]any{"type": "document", "format": "html", "title": "Sandboxed page", "content": "<!doctype html><html><body style='font-family:sans-serif'><h1>Hello</h1><p>This page runs in a sandbox.</p><script>document.body.innerHTML='script ran'</script><img src='https://tracker.example/p.gif' alt='remote'></body></html>"}),
		j(map[string]any{"type": "document", "format": "markdown", "display": "sidepanel", "title": "Design doc", "summary": "Routing proposal, 3 sections", "content": "# Routing\n\n## Inline\nCompact previews.\n\n## Side panel\nLarge or workspace-like artifacts.\n\n## Attachment\nFiles to download.\n"}),
		j(map[string]any{"type": "table", "format": "csv", "display": "attachment", "title": "export.csv", "summary": "3 rows", "content": "a,b\n1,2\n3,4\n5,6\n"}),
		j(map[string]any{"type": "chart", "format": "vega-lite", "display": "interactive", "title": "Interactive points", "content": map[string]any{"mark": "point", "data": map[string]any{"values": []map[string]any{{"x": 1, "y": 3}, {"x": 2, "y": 5}, {"x": 3, "y": 2}}}, "encoding": map[string]any{"x": map[string]any{"field": "x", "type": "quantitative"}, "y": map[string]any{"field": "y", "type": "quantitative"}}}}),
		j(map[string]any{"type": "code", "format": "source", "title": "long.go", "metadata": map[string]any{"language": "go"}, "content": "package long\n" + strings.Repeat("\n// filler line\n", 260)}),
		j(map[string]any{"type": "data", "format": "yaml", "title": "Config", "content": "server:\n  port: 8080\n  hosts: [a.example, b.example]\nlimits:\n  max: 12345678901234567890\n  ratio: 0.10\nenabled: true\n"}),
		j(map[string]any{"type": "code", "format": "source", "title": "main.go", "metadata": map[string]any{"language": "go"}, "content": "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n"}),
		j(map[string]any{"type": "code", "format": "diff", "title": "Fix rounding", "content": "diff --git a/calc.go b/calc.go\n--- a/calc.go\n+++ b/calc.go\n@@ -10,4 +10,5 @@ func total(xs []float64) float64 {\n \tsum := 0.0\n-\tfor _, x := range xs { sum += x }\n+\tfor _, x := range xs {\n+\t\tsum += x\n+\t}\n \treturn sum\n"}),
		j(map[string]any{"type": "code", "format": "log", "title": "go test output", "content": "=== RUN   TestAdd\n--- PASS: TestAdd (0.00s)\n=== RUN   TestDiv\n\x1b[31m--- FAIL: TestDiv (0.01s)\x1b[0m\n    calc_test.go:22: want 2, got 0\nWARN cache miss\nFAIL\nexit status 1\n"}),
		j(map[string]any{"type": "api", "format": "http", "title": "GET /v1/items", "content": json.RawMessage(`{"request":{"method":"GET","url":"https://api.example/v1/items?limit=2","headers":{"Accept":"application/json"}},"response":{"status":200,"status_text":"OK","duration_ms":84,"headers":{"Content-Type":"application/json"},"body":{"items":[{"id":12345678901234567890,"price":0.10}]}}}`)}),
		j(map[string]any{"type": "api", "format": "openapi", "title": "Items API", "content": "openapi: 3.1.0\ninfo:\n  title: Items API\n  version: '1.2'\n  description: A small demo API.\npaths:\n  /items:\n    get:\n      tags: [items]\n      summary: List items\n      parameters:\n        - {name: limit, in: query}\n      responses:\n        '200': {description: A page of items}\n    post:\n      tags: [items]\n      summary: Create an item\n      responses:\n        '201': {description: Created}\n  /items/{id}:\n    delete:\n      tags: [items]\n      summary: Delete an item\n      parameters:\n        - {name: id, in: path, required: true}\n      responses:\n        '204': {description: Deleted}\n"}),
		j(map[string]any{"type": "test", "format": "results", "title": "Unit tests", "content": json.RawMessage(`{"summary":{"duration_ms":412},"tests":[{"name":"TestAdd","status":"passed","duration_ms":1},{"name":"TestDiv","status":"failed","duration_ms":10,"file":"calc_test.go:22","message":"want 2, got 0"},{"name":"TestBig","status":"skipped","message":"needs -long"},{"name":"TestSub","status":"passed","duration_ms":2}]}`)}),
		j(map[string]any{"type": "test", "format": "coverage", "title": "Coverage", "content": json.RawMessage(`{"files":[{"path":"internal/calc/calc.go","covered":45,"total":50},{"path":"internal/calc/div.go","covered":6,"total":20},{"path":"cmd/app/main.go","percent":66.7}]}`)}),
		j(map[string]any{"type": "git", "format": "graph", "title": "Recent history", "content": json.RawMessage(`{"commits":[{"id":"e5f6a7b8","message":"Merge branch 'feature'","parents":["c3d4e5f6","f1e2d3c4"],"author":"dev","date":"2026-12-09","refs":["main"]},{"id":"f1e2d3c4","message":"Add division","parents":["a1b2c3d4"],"author":"dev","refs":["feature"]},{"id":"c3d4e5f6","message":"Fix README","parents":["a1b2c3d4"],"author":"dev"},{"id":"a1b2c3d4","message":"Initial commit","parents":[],"author":"dev"}]}`)}),
		j(map[string]any{"type": "database", "format": "schema", "title": "Shop schema", "content": json.RawMessage(`{"tables":[{"name":"users","columns":[{"name":"id","type":"int","pk":true},{"name":"email","type":"text","nullable":false}]},{"name":"orders","columns":[{"name":"id","type":"int","pk":true},{"name":"user_id","type":"int","fk":"users.id"},{"name":"total","type":"numeric"}]}]}`)}),
	}
}

func seedFile(name string, b []byte) string {
	p := filepath.Join(os.TempDir(), name)
	_ = os.WriteFile(p, b, 0o644)
	return p
}

func fileURI(p string) string {
	p = filepath.ToSlash(p)
	if p[0] == '/' {
		return "file://" + p
	}
	return "file:///" + p
}

// wavTone is one second of a quiet 440 Hz tone, 8 kHz mono 8-bit.
func wavTone() []byte {
	const rate = 8000
	data := make([]byte, rate)
	for i := range data {
		data[i] = byte(128 + 40*math.Sin(2*math.Pi*440*float64(i)/rate))
	}
	b := []byte("RIFF")
	b = binary.LittleEndian.AppendUint32(b, uint32(36+len(data)))
	b = append(b, "WAVEfmt "...)
	b = binary.LittleEndian.AppendUint32(b, 16)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint32(b, rate)
	b = binary.LittleEndian.AppendUint32(b, rate)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, 8)
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

// tinyPDF builds a valid one-page PDF with correct xref offsets.
func tinyPDF() []byte {
	stream := "BT /F1 24 Tf 72 720 Td (ASG artifact PDF preview) Tj ET"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return []byte(b.String())
}
