package artifacts

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"mime"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ExportTarget is one file format an artifact can be exported to.
type ExportTarget struct {
	// Format is the name passed to Convert / artifact.export.
	Format string `json:"format"`
	// Label is a short human name, e.g. "CSV".
	Label string `json:"label"`
	// Ext is the file extension, with the dot.
	Ext string `json:"ext"`
	// Lossy is set when the conversion can drop information; Warning says
	// what is lost so a UI can ask first.
	Lossy   bool   `json:"lossy,omitempty"`
	Warning string `json:"warning,omitempty"`
}

// conversion turns an artifact's native bytes into another format.
type conversion struct {
	target ExportTarget
	media  string
	run    func(native []byte) ([]byte, error)
}

// maxConvertBytes bounds the input of a conversion, so an export never
// builds an unbounded document in memory.
const maxConvertBytes = 32 << 20

var conversions = map[string][]conversion{
	"table/json": {
		{ExportTarget{Format: "csv", Label: "CSV", Ext: ".csv", Lossy: true, Warning: "CSV has no types: numbers, booleans and null become plain text, and nested values are written as JSON text."}, "text/csv", tableToCSV("json")},
	},
	"table/csv": {
		{ExportTarget{Format: "table-json", Label: "JSON table", Ext: ".table.json"}, "application/json", tableToJSON("csv")},
	},
	"table/markdown": {
		{ExportTarget{Format: "csv", Label: "CSV", Ext: ".csv", Lossy: true, Warning: "Markdown formatting inside cells (bold, links, code) is written as its raw text."}, "text/csv", tableToCSV("markdown")},
		{ExportTarget{Format: "table-json", Label: "JSON table", Ext: ".table.json", Lossy: true, Warning: "Markdown formatting inside cells (bold, links, code) is written as its raw text."}, "application/json", tableToJSON("markdown")},
	},
	"data/json": {
		{ExportTarget{Format: "yaml", Label: "YAML", Ext: ".yaml"}, "application/yaml", jsonToYAML},
	},
	"data/yaml": {
		{ExportTarget{Format: "data-json", Label: "JSON", Ext: ".json", Lossy: true, Warning: "Comments, anchors and key order styles are not kept; aliases are expanded."}, "application/json", indentJSON(YAMLToJSON)},
	},
	"api/openapi": {
		{ExportTarget{Format: "openapi-json", Label: "OpenAPI JSON", Ext: ".json", Lossy: true, Warning: "YAML comments are not kept."}, "application/json", indentJSON(YAMLToJSON)},
	},
	"code/diff": {
		{ExportTarget{Format: "patch", Label: "Patch (.patch)", Ext: ".patch"}, "text/x-patch", same},
		{ExportTarget{Format: "txt", Label: "Text (.txt)", Ext: ".txt"}, "text/plain", same},
	},
	"code/log": {
		{ExportTarget{Format: "txt", Label: "Plain text (no colours)", Ext: ".txt", Lossy: true, Warning: "Terminal colours and other escape codes are removed."}, "text/plain", stripANSI},
	},
	"code/source": {
		{ExportTarget{Format: "txt", Label: "Text (.txt)", Ext: ".txt"}, "text/plain", same},
	},
	"document/markdown": {
		{ExportTarget{Format: "txt", Label: "Text (.txt)", Ext: ".txt"}, "text/plain", same},
	},
	"chart/vega-lite": {
		{ExportTarget{Format: "data-json", Label: "Chart data (JSON)", Ext: ".data.json", Lossy: true, Warning: "Only the inline data is exported, not the chart design."}, "application/json", chartData(false)},
		{ExportTarget{Format: "data-csv", Label: "Chart data (CSV)", Ext: ".data.csv", Lossy: true, Warning: "Only the inline data is exported, not the chart design; nested values are written as JSON text."}, "text/csv", chartData(true)},
	},
}

// ExportTargets lists the server-side exports for a type/format: the native
// file, any conversions, and the JSON envelope. Renderers may add client-side
// exports (images of what they drew). Formats that cannot be produced are
// not listed (there is no PDF conversion, so PDF is never offered).
func ExportTargets(typ, format string) []ExportTarget {
	var out []ExportTarget
	if ext, ok := nativeExt[typ+"/"+format]; ok {
		out = append(out, ExportTarget{Format: "native", Label: "Original (" + ext[0] + ")", Ext: ext[0]})
	} else if typ == "media" {
		out = append(out, ExportTarget{Format: "native", Label: "Original file", Ext: ""})
	}
	for _, c := range conversions[typ+"/"+format] {
		out = append(out, c.target)
	}
	out = append(out, ExportTarget{Format: "json", Label: "Artifact JSON", Ext: ".artifact.json"})
	return out
}

// exportFormatsFor names the formats artifact.export accepts for a kind.
func exportFormatsFor(typ, format string) []string {
	var f []string
	for _, t := range ExportTargets(typ, format) {
		f = append(f, t.Format)
	}
	return f
}

// Convert turns native content into another export format. It fails with
// CodeUnsupportedFormat for a conversion that is not offered.
func Convert(typ, format, to string, native []byte) (data []byte, ext, mediaType string, err error) {
	for _, c := range conversions[typ+"/"+format] {
		if c.target.Format != to {
			continue
		}
		if len(native) > maxConvertBytes {
			return nil, "", "", errf(CodePayloadTooLarge, "content", "content is %d bytes, over the %d-byte conversion limit; export native instead", len(native), maxConvertBytes)
		}
		out, err := c.run(native)
		if err != nil {
			return nil, "", "", errf(CodeInvalidContent, "content", "could not convert %s/%s to %s: %v", typ, format, to, err)
		}
		return out, c.target.Ext, c.media, nil
	}
	return nil, "", "", errf(CodeUnsupportedFormat, "format", "%s/%s cannot be exported as %q; supported: %s", typ, format, to, strings.Join(exportFormatsFor(typ, format), ", "))
}

func same(b []byte) ([]byte, error) { return b, nil }

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func stripANSI(b []byte) ([]byte, error) { return ansiRe.ReplaceAll(b, nil), nil }

func indentJSON(f func([]byte) (json.RawMessage, error)) func([]byte) ([]byte, error) {
	return func(b []byte) ([]byte, error) {
		j, err := f(b)
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err := json.Indent(&buf, j, "", "  "); err != nil {
			return nil, err
		}
		buf.WriteByte('\n')
		return buf.Bytes(), nil
	}
}

// cellText writes a JSON value as a CSV cell: strings as they are, numbers
// with their exact digits, null as empty, anything nested as JSON text.
func cellText(raw json.RawMessage) string {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return ""
	}
	if t[0] == '"' {
		var s string
		if json.Unmarshal(t, &s) == nil {
			return s
		}
	}
	return string(t)
}

func writeCSV(cols []string, rows [][]string) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(cols); err != nil {
		return nil, err
	}
	if err := w.WriteAll(rows); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// tableCells reads any table form into column names and text cells.
func tableCells(form string, b []byte) ([]string, [][]string, error) {
	if form == "json" {
		var t struct {
			Columns []json.RawMessage   `json:"columns"`
			Rows    [][]json.RawMessage `json:"rows"`
		}
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, nil, err
		}
		cols := make([]string, len(t.Columns))
		for i, c := range t.Columns {
			var named struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(c, &named) == nil && named.Name != "" {
				cols[i] = named.Name
			} else {
				cols[i] = cellText(c)
			}
		}
		rows := make([][]string, len(t.Rows))
		for i, r := range t.Rows {
			rows[i] = make([]string, len(r))
			for j, c := range r {
				rows[i][j] = cellText(c)
			}
		}
		return cols, rows, nil
	}
	tb, err := tabularOf(form, b)
	if err != nil {
		return nil, nil, err
	}
	return tb.Columns, tb.Rows, nil
}

func tabularOf(form string, b []byte) (Tabular, error) {
	parse := parseMarkdownTable
	if form == "csv" {
		parse = parseCSV
	}
	var t Tabular
	j, err := parse(b)
	if err == nil {
		err = json.Unmarshal(j, &t)
	}
	return t, err
}

func tableToCSV(form string) func([]byte) ([]byte, error) {
	return func(b []byte) ([]byte, error) {
		cols, rows, err := tableCells(form, b)
		if err != nil {
			return nil, err
		}
		return writeCSV(cols, rows)
	}
}

func tableToJSON(form string) func([]byte) ([]byte, error) {
	return func(b []byte) ([]byte, error) {
		cols, rows, err := tableCells(form, b)
		if err != nil {
			return nil, err
		}
		if rows == nil {
			rows = [][]string{}
		}
		return json.MarshalIndent(map[string]any{"columns": cols, "rows": rows}, "", "  ")
	}
}

// jsonToYAML writes JSON as YAML without passing numbers through float64,
// so 12345678901234567890 and 0.10 come out exactly as written.
func jsonToYAML(b []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	n, err := jsonYAMLNode(dec, 0)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{n}}); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

func jsonYAMLNode(dec *json.Decoder, depth int) (*yaml.Node, error) {
	if depth > 200 {
		return nil, fmt.Errorf("nested more than 200 levels")
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := jsonYAMLNode(dec, depth+1)
				if err != nil {
					return nil, err
				}
				m.Content = append(m.Content, yamlString(k.(string)), v)
			}
			_, err = dec.Token()
			return m, err
		}
		s := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for dec.More() {
			v, err := jsonYAMLNode(dec, depth+1)
			if err != nil {
				return nil, err
			}
			s.Content = append(s.Content, v)
		}
		_, err = dec.Token()
		return s, err
	case json.Number:
		tag := "!!int"
		if strings.ContainsAny(t.String(), ".eE") {
			tag = "!!float"
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: t.String()}, nil
	case string:
		return yamlString(t), nil
	case bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprint(t)}, nil
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	}
	return nil, fmt.Errorf("unexpected token %v", tok)
}

// chartData exports a Vega-Lite spec's inline data.values.
func chartData(asCSV bool) func([]byte) ([]byte, error) {
	return func(b []byte) ([]byte, error) {
		var spec struct {
			Data *struct {
				Values json.RawMessage `json:"values"`
			} `json:"data"`
		}
		if err := json.Unmarshal(b, &spec); err != nil {
			return nil, err
		}
		if spec.Data == nil || len(spec.Data.Values) == 0 {
			return nil, fmt.Errorf("the chart has no inline data.values")
		}
		if !asCSV {
			var buf bytes.Buffer
			if err := json.Indent(&buf, spec.Data.Values, "", "  "); err != nil {
				return nil, err
			}
			buf.WriteByte('\n')
			return buf.Bytes(), nil
		}
		var rows []map[string]json.RawMessage
		if err := json.Unmarshal(spec.Data.Values, &rows); err != nil {
			return nil, fmt.Errorf("data.values must be a list of objects for CSV")
		}
		seen := map[string]bool{}
		var cols []string
		for _, r := range rows {
			var keys []string
			for k := range r {
				if !seen[k] {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys) // a new key's place is stable, if not its source order
			for _, k := range keys {
				seen[k] = true
				cols = append(cols, k)
			}
		}
		out := make([][]string, len(rows))
		for i, r := range rows {
			out[i] = make([]string, len(cols))
			for j, c := range cols {
				out[i][j] = cellText(r[c])
			}
		}
		return writeCSV(cols, out)
	}
}

// yaml11 are plain words YAML 1.1 readers turn into booleans or null.
var yaml11 = map[string]bool{"y": true, "yes": true, "n": true, "no": true, "on": true, "off": true, "true": true, "false": true, "null": true, "~": true, "": true}

var numberLike = regexp.MustCompile(`^[-+]?(\.?[0-9]|0[xob]|\.inf|\.nan)`)

// yamlString quotes a string that any YAML reader (1.1 or 1.2) could take
// for something else, so it stays a string.
func yamlString(s string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if yaml11[strings.ToLower(s)] || numberLike.MatchString(strings.ToLower(s)) {
		n.Style = yaml.DoubleQuotedStyle
	}
	return n
}

// MaxClientExportBytes bounds a file a renderer made (a PNG of a diagram,
// say) and hands to SaveExport.
const MaxClientExportBytes = 50 << 20

// SaveExport writes a file a renderer produced for an artifact (an image of
// what it drew) into the same export directory artifact.export uses, under
// a safe name. The artifact must be visible in sc.
func (s *Store) SaveExport(sc Scope, id, name string, data []byte) (ExportFile, error) {
	a, err := s.Get(sc, id)
	if err != nil {
		return ExportFile{}, err
	}
	if len(data) > MaxClientExportBytes {
		return ExportFile{}, errf(CodePayloadTooLarge, "data", "the exported file is %d bytes, over the %d-byte limit", len(data), MaxClientExportBytes)
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext == "" || len(ext) > 12 || safeName(ext[1:]) != ext[1:] {
		return ExportFile{}, errf(CodeInvalidRequest, "name", "the export needs a file extension")
	}
	base := safeName(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
	if base == "file" {
		base = safeName(a.Title)
	}
	p, err := s.backend.WriteExport(a.ID, base+ext, data)
	if err != nil {
		return ExportFile{}, storageErr("export", err)
	}
	mt := mime.TypeByExtension(ext)
	if mt == "" {
		mt = "application/octet-stream"
	}
	return ExportFile{Path: p, MediaType: mt, SizeBytes: int64(len(data))}, nil
}
