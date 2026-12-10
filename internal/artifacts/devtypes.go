package artifacts

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Developer artifact formats (schema 1.2): terminal output, HTTP exchanges,
// OpenAPI documents, test results, coverage, git history and database
// schemas. They are displayed, never executed.

func init() {
	registry["code"]["log"] = formatSpec{encoding: EncodingText, check: nonEmpty, media: []string{"text/"}}
	registry["api"] = map[string]formatSpec{
		"http":    {encoding: EncodingJSON, check: checkHTTP},
		"openapi": {encoding: EncodingText, check: checkOpenAPI, media: []string{"application/json", "application/yaml", "application/x-yaml", "text/yaml", "text/x-yaml", "text/plain"}},
	}
	registry["test"] = map[string]formatSpec{
		"results":  {encoding: EncodingJSON, check: checkTestResults},
		"coverage": {encoding: EncodingJSON, check: checkCoverage},
	}
	registry["git"] = map[string]formatSpec{"graph": {encoding: EncodingJSON, check: checkGitGraph}}
	registry["database"] = map[string]formatSpec{"schema": {encoding: EncodingJSON, check: checkDBSchema}}
	parsers["api/openapi"] = YAMLToJSON // JSON is YAML, so one parser reads both
	jsonText["api/openapi"] = true
	for k, v := range map[string][2]string{
		"code/log":        {".log", "text/plain"},
		"api/http":        {".http.json", "application/json"},
		"api/openapi":     {".yaml", "application/yaml"},
		"test/results":    {".json", "application/json"},
		"test/coverage":   {".json", "application/json"},
		"git/graph":       {".json", "application/json"},
		"database/schema": {".json", "application/json"},
	} {
		nativeExt[k] = v
	}
}

func checkHTTP(b []byte) error {
	var x struct {
		Request *struct {
			Method string `json:"method"`
			URL    string `json:"url"`
		} `json:"request"`
		Response *struct {
			Status int `json:"status"`
		} `json:"response"`
	}
	if err := json.Unmarshal(b, &x); err != nil {
		return fmt.Errorf(`want {"request": {"method", "url", "headers", "body"}, "response": {"status", "headers", "body"}}: %v`, err)
	}
	if x.Request == nil && x.Response == nil {
		return fmt.Errorf("needs a request, a response or both")
	}
	if x.Request != nil && (x.Request.Method == "" || x.Request.URL == "") {
		return fmt.Errorf("request needs method and url")
	}
	if x.Response != nil && (x.Response.Status < 100 || x.Response.Status > 599) {
		return fmt.Errorf("response.status must be an HTTP status code")
	}
	return nil
}

func checkOpenAPI(b []byte) error {
	j, err := YAMLToJSON(b)
	if err != nil {
		return err
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(j, &m) != nil {
		return fmt.Errorf("an OpenAPI document must be an object")
	}
	if _, ok := m["openapi"]; !ok {
		if _, ok := m["swagger"]; !ok {
			return fmt.Errorf("no openapi (or swagger) version field")
		}
	}
	if _, ok := m["paths"]; !ok {
		if _, ok := m["webhooks"]; !ok {
			return fmt.Errorf("no paths")
		}
	}
	return nil
}

var testStatuses = map[string]bool{"passed": true, "failed": true, "skipped": true, "error": true}

func checkTestResults(b []byte) error {
	var x struct {
		Tests []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"tests"`
	}
	if err := json.Unmarshal(b, &x); err != nil || x.Tests == nil {
		return fmt.Errorf(`want {"tests": [{"name", "status", "duration_ms", "message", "output"}], "summary": {...}}`)
	}
	for i, t := range x.Tests {
		if t.Name == "" {
			return fmt.Errorf("test %d has no name", i)
		}
		if !testStatuses[strings.ToLower(t.Status)] {
			return fmt.Errorf("test %q: status %q is not passed, failed, skipped or error", t.Name, t.Status)
		}
	}
	return nil
}

func checkCoverage(b []byte) error {
	var x struct {
		Files []struct {
			Path    string   `json:"path"`
			Covered *float64 `json:"covered"`
			Total   *float64 `json:"total"`
			Percent *float64 `json:"percent"`
		} `json:"files"`
	}
	if err := json.Unmarshal(b, &x); err != nil || x.Files == nil {
		return fmt.Errorf(`want {"files": [{"path", "covered", "total"} or {"path", "percent"}]}`)
	}
	for i, f := range x.Files {
		if f.Path == "" {
			return fmt.Errorf("file %d has no path", i)
		}
		if f.Percent == nil && (f.Covered == nil || f.Total == nil) {
			return fmt.Errorf("%s needs covered and total, or percent", f.Path)
		}
	}
	return nil
}

func checkGitGraph(b []byte) error {
	var x struct {
		Commits []struct {
			ID string `json:"id"`
		} `json:"commits"`
	}
	if err := json.Unmarshal(b, &x); err != nil || len(x.Commits) == 0 {
		return fmt.Errorf(`want {"commits": [{"id", "message", "parents", "author", "date", "refs"}], newest first}`)
	}
	seen := map[string]bool{}
	for i, c := range x.Commits {
		if c.ID == "" {
			return fmt.Errorf("commit %d has no id", i)
		}
		if seen[c.ID] {
			return fmt.Errorf("commit %s appears twice", c.ID)
		}
		seen[c.ID] = true
	}
	return nil
}

func checkDBSchema(b []byte) error {
	var x struct {
		Tables []struct {
			Name    string `json:"name"`
			Columns []struct {
				Name string `json:"name"`
			} `json:"columns"`
		} `json:"tables"`
	}
	if err := json.Unmarshal(b, &x); err != nil || len(x.Tables) == 0 {
		return fmt.Errorf(`want {"tables": [{"name", "columns": [{"name", "type", "pk", "fk", "nullable"}]}]}`)
	}
	for i, t := range x.Tables {
		if t.Name == "" {
			return fmt.Errorf("table %d has no name", i)
		}
		for j, c := range t.Columns {
			if c.Name == "" {
				return fmt.Errorf("table %s column %d has no name", t.Name, j)
			}
		}
	}
	return nil
}
