package artifacts

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestYAMLToJSON(t *testing.T) {
	in := "name: demo\ncount: 12345678901234567890\nratio: 0.10\nbig: 1_000\nok: true\nnone: ~\ntags: [a, 'b']\nbase: &b {x: 1}\nderived:\n  <<: *b\n  y: 2\nwhen: 2026-12-10\n"
	out, err := YAMLToJSON([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{`"count":12345678901234567890`, `"ratio":0.10`, `"big":1000`, `"ok":true`, `"none":null`, `"tags":["a","b"]`, `"derived":{"x":1,"y":2}`, `"when":"2026-12-10"`} {
		if !strings.Contains(s, want) {
			t.Errorf("%s lacks %s", s, want)
		}
	}
	if !json.Valid(out) {
		t.Errorf("invalid JSON %s", s)
	}
	for _, bad := range []string{"a: [1, 2", "", "? [a, b]\n: c\n"} {
		if _, err := YAMLToJSON([]byte(bad)); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	// Alias bombs are bounded.
	bomb := "a: &a [x,x,x,x,x,x,x,x,x,x]\nb: &b [*a,*a,*a,*a,*a,*a,*a,*a,*a,*a]\nc: &c [*b,*b,*b,*b,*b,*b,*b,*b,*b,*b]\nd: &d [*c,*c,*c,*c,*c,*c,*c,*c,*c,*c]\ne: &e [*d,*d,*d,*d,*d,*d,*d,*d,*d,*d]\nf: [*e,*e,*e,*e,*e,*e,*e,*e,*e,*e]\n"
	if _, err := YAMLToJSON([]byte(bomb)); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("alias bomb: %v", err)
	}
}

func TestTabularForms(t *testing.T) {
	v := Prepare(sample(t, "table", "csv", "name,qty,price\nwidget,3,0.10\n\"a, b\",12345678901234567890,\n"), nil, nil, Limits{}, RenderLimits{})
	if v.State != ViewOK {
		t.Fatalf("csv view %+v", v)
	}
	var tb Tabular
	if err := json.Unmarshal(v.Data, &tb); err != nil {
		t.Fatal(err)
	}
	if strings.Join(tb.Columns, "|") != "name|qty|price" || len(tb.Rows) != 2 || tb.Rows[0][2] != "0.10" || tb.Rows[1][0] != "a, b" || tb.Rows[1][1] != "12345678901234567890" || tb.Rows[1][2] != "" {
		t.Errorf("csv table = %+v", tb)
	}
	v = Prepare(sample(t, "table", "markdown", "Intro\n\n| A | B \\| C |\n|---|:---:|\n| 1 | x |\n| 2 |\n\nafter"), nil, nil, Limits{}, RenderLimits{})
	tb = Tabular{}
	if err := json.Unmarshal(v.Data, &tb); err != nil {
		t.Fatal(err)
	}
	if strings.Join(tb.Columns, "|") != "A|B | C" || len(tb.Rows) != 2 || tb.Rows[1][1] != "" {
		t.Errorf("markdown table = %+v", tb)
	}
}

func TestDataFormats(t *testing.T) {
	v := Prepare(sample(t, "data", "yaml", "a: 1\nb: [x]\n"), nil, nil, Limits{}, RenderLimits{})
	if v.State != ViewOK || v.JSON != `{"a":1,"b":["x"]}` {
		t.Errorf("yaml view = %s %s %s", v.State, v.Message, v.JSON)
	}
	if v := Prepare(sample(t, "data", "yaml", "a: [1"), nil, nil, Limits{}, RenderLimits{}); v.State != ViewRejected {
		t.Errorf("bad yaml view = %+v", v)
	}
	v = Prepare(sample(t, "data", "json", `{"n": 12345678901234567890, "f": 0.10}`), nil, nil, Limits{}, RenderLimits{})
	if v.State != ViewOK || !strings.Contains(v.Text, "12345678901234567890") {
		t.Errorf("json view = %+v", v)
	}
}
