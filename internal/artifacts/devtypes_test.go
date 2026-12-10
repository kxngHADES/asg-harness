package artifacts

import (
	"strings"
	"testing"
)

func TestDeveloperFormats(t *testing.T) {
	good := map[string]string{
		"code/log":        "\x1b[32mok\x1b[0m build\nERROR boom",
		"api/http":        `{"request":{"method":"GET","url":"https://api.example/v1/x","headers":{"Accept":"application/json"}},"response":{"status":200,"headers":{},"body":{"ok":true}}}`,
		"api/openapi":     "openapi: 3.1.0\ninfo: {title: Demo, version: '1'}\npaths:\n  /items:\n    get: {summary: List items}\n",
		"test/results":    `{"summary":{"duration_ms":120},"tests":[{"name":"a","status":"passed"},{"name":"b","status":"failed","message":"want 1"}]}`,
		"test/coverage":   `{"files":[{"path":"a.go","covered":8,"total":10},{"path":"b.go","percent":50}]}`,
		"git/graph":       `{"commits":[{"id":"c2","message":"merge","parents":["c1","b1"]},{"id":"b1","parents":["c0"]},{"id":"c1","parents":["c0"]},{"id":"c0","parents":[]}]}`,
		"database/schema": `{"tables":[{"name":"users","columns":[{"name":"id","type":"int","pk":true}]},{"name":"orders","columns":[{"name":"user_id","type":"int","fk":"users.id"}]}]}`,
	}
	for k, c := range good {
		typ, format, _ := strings.Cut(k, "/")
		v := Prepare(sample(t, typ, format, c), nil, nil, Limits{}, RenderLimits{})
		if v.State != ViewOK {
			t.Errorf("%s: %s %s", k, v.State, v.Message)
		}
		if !hasExport(v.Exports, "native") {
			t.Errorf("%s: no native export", k)
		}
	}
	if v := Prepare(sample(t, "api", "openapi", good["api/openapi"]), nil, nil, Limits{}, RenderLimits{}); !strings.Contains(v.JSON, `"/items"`) {
		t.Errorf("openapi json = %s", v.JSON)
	}
	bad := map[string]string{
		"api/http":        `{"request":{"method":"GET"}}`,
		"api/openapi":     "info: {title: x}\n",
		"test/results":    `{"tests":[{"name":"a","status":"green"}]}`,
		"test/coverage":   `{"files":[{"path":"a.go"}]}`,
		"git/graph":       `{"commits":[{"id":"a"},{"id":"a"}]}`,
		"database/schema": `{"tables":[{"columns":[]}]}`,
	}
	for k, c := range bad {
		typ, format, _ := strings.Cut(k, "/")
		if v := Prepare(sample(t, typ, format, c), nil, nil, Limits{}, RenderLimits{}); v.State != ViewRejected {
			t.Errorf("%s accepted %s", k, c)
		}
	}
}
