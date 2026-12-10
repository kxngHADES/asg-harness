package artifacts

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Structured data: parsing for the data/yaml format, and the tabular form
// renderers get for CSV and Markdown tables.

// maxYAMLNodes bounds alias expansion ("billion laughs") when YAML is
// turned into JSON.
const maxYAMLNodes = 200000

// checkYAML accepts a YAML document that converts to JSON.
func checkYAML(b []byte) error {
	_, err := YAMLToJSON(b)
	return err
}

// YAMLToJSON converts a YAML document to JSON text. Numbers keep their
// exact digits (they are written as JSON numbers, not parsed into floats),
// mapping keys become strings, and alias expansion is bounded.
func YAMLToJSON(b []byte) (json.RawMessage, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("not valid YAML: %v", err)
	}
	if doc.Kind == 0 {
		return nil, fmt.Errorf("the YAML document is empty")
	}
	var buf bytes.Buffer
	n := 0
	if err := yamlNode(&buf, &doc, &n, 0); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var jsonNumber = regexp.MustCompile(`^-?(0|[1-9]\d*)(\.\d+)?([eE][+-]?\d+)?$`)

func yamlNode(w *bytes.Buffer, n *yaml.Node, count *int, depth int) error {
	*count++
	if *count > maxYAMLNodes {
		return fmt.Errorf("the YAML document expands to more than %d values", maxYAMLNodes)
	}
	if depth > 200 {
		return fmt.Errorf("the YAML document is nested more than 200 levels deep")
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			w.WriteString("null")
			return nil
		}
		return yamlNode(w, n.Content[0], count, depth+1)
	case yaml.AliasNode:
		return yamlNode(w, n.Alias, count, depth+1)
	case yaml.SequenceNode:
		w.WriteByte('[')
		for i, c := range n.Content {
			if i > 0 {
				w.WriteByte(',')
			}
			if err := yamlNode(w, c, count, depth+1); err != nil {
				return err
			}
		}
		w.WriteByte(']')
	case yaml.MappingNode:
		w.WriteByte('{')
		first := true
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind == yaml.AliasNode {
				k = k.Alias
			}
			if k.Tag == "!!merge" { // "<<: *base" merges the aliased mapping's keys
				m := v
				if m.Kind == yaml.AliasNode {
					m = m.Alias
				}
				if m.Kind == yaml.MappingNode {
					for j := 0; j+1 < len(m.Content); j += 2 {
						if !first {
							w.WriteByte(',')
						}
						first = false
						kb, _ := json.Marshal(m.Content[j].Value)
						w.Write(kb)
						w.WriteByte(':')
						if err := yamlNode(w, m.Content[j+1], count, depth+1); err != nil {
							return err
						}
					}
				}
				continue
			}
			if k.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: mapping keys must be plain values to convert to JSON", k.Line)
			}
			if !first {
				w.WriteByte(',')
			}
			first = false
			kb, _ := json.Marshal(k.Value)
			w.Write(kb)
			w.WriteByte(':')
			if err := yamlNode(w, v, count, depth+1); err != nil {
				return err
			}
		}
		w.WriteByte('}')
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!null":
			w.WriteString("null")
		case "!!bool":
			var v bool
			if err := n.Decode(&v); err != nil {
				return err
			}
			w.WriteString(strconv.FormatBool(v))
		case "!!int", "!!float":
			s := strings.ReplaceAll(n.Value, "_", "")
			if jsonNumber.MatchString(s) {
				w.WriteString(s)
				return nil
			}
			var f float64
			if err := n.Decode(&f); err != nil || f != f || f > 1.7e308 || f < -1.7e308 {
				b, _ := json.Marshal(n.Value) // .inf, .nan, 0x1F: keep the text
				w.Write(b)
				return nil
			}
			w.WriteString(strconv.FormatFloat(f, 'g', -1, 64))
		default:
			b, _ := json.Marshal(n.Value)
			w.Write(b)
		}
	default:
		return fmt.Errorf("unsupported YAML node")
	}
	return nil
}

// Tabular is the table form renderers get for table/csv and
// table/markdown: every cell is the exact source text.
type Tabular struct {
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

func parseCSV(b []byte) (json.RawMessage, error) {
	r := csv.NewReader(bytes.NewReader(b))
	r.FieldsPerRecord = -1
	recs, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, fmt.Errorf("no rows")
	}
	return tabular(recs[0], recs[1:])
}

var mdSepCell = regexp.MustCompile(`^\s*:?-{3,}:?\s*$`)

// parseMarkdownTable reads the first Markdown table in b.
func parseMarkdownTable(b []byte) (json.RawMessage, error) {
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	for i := 1; i < len(lines); i++ {
		sep := mdCells(lines[i])
		if len(sep) == 0 || !allMatch(sep, mdSepCell) {
			continue
		}
		head := mdCells(lines[i-1])
		if len(head) == 0 {
			continue
		}
		var rows [][]string
		for _, l := range lines[i+1:] {
			if !strings.Contains(l, "|") || strings.TrimSpace(l) == "" {
				break
			}
			rows = append(rows, mdCells(l))
		}
		return tabular(head, rows)
	}
	return nil, fmt.Errorf("no Markdown table found")
}

func mdCells(l string) []string {
	l = strings.TrimSpace(l)
	if !strings.Contains(l, "|") {
		return nil
	}
	l = strings.TrimPrefix(strings.TrimSuffix(l, "|"), "|")
	var out []string
	var cur strings.Builder
	for i := 0; i < len(l); i++ {
		switch {
		case l[i] == '\\' && i+1 < len(l) && l[i+1] == '|':
			cur.WriteByte('|')
			i++
		case l[i] == '|':
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(l[i])
		}
	}
	return append(out, strings.TrimSpace(cur.String()))
}

func allMatch(s []string, re *regexp.Regexp) bool {
	for _, x := range s {
		if !re.MatchString(x) {
			return false
		}
	}
	return true
}

// tabular pads or trims rows to the header width, so renderers can rely on
// a rectangle. Nothing is converted: cells stay text.
func tabular(head []string, rows [][]string) (json.RawMessage, error) {
	t := Tabular{Columns: head, Rows: make([][]string, 0, len(rows))}
	for i, c := range t.Columns {
		if strings.TrimSpace(c) == "" {
			t.Columns[i] = fmt.Sprintf("Column %d", i+1)
		}
	}
	for _, r := range rows {
		row := make([]string, len(head))
		copy(row, r)
		t.Rows = append(t.Rows, row)
	}
	return json.Marshal(t)
}

func init() {
	parsers["table/csv"] = parseCSV
	parsers["table/markdown"] = parseMarkdownTable
	parsers["data/yaml"] = YAMLToJSON
	jsonText["data/yaml"] = true
}
