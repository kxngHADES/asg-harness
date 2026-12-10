package dashboard

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
)

func skillZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

func upload(t *testing.T, s *Server, name string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	req := httptest.NewRequest("POST", "/api/skills/import", &body)
	req.Host = "127.0.0.1:1"
	req.Header.Set("X-ASG-Token", s.token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	s.handler().ServeHTTP(rec, req)
	return rec
}

func TestSkillAPI(t *testing.T) {
	s := testServer(t)
	data := skillZip(t, map[string]string{
		"demo/SKILL.md":          "---\nname: demo\ndescription: A demo\n---\nDo it.",
		"demo/references/ref.md": "<script>alert(1)</script>",
		"demo/scripts/run.py":    "print(1)",
	})
	if rec := upload(t, s, "demo.skill", data); rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	// Same name from another upload is a conflict.
	if rec := upload(t, s, "other.skill", data); rec.Code != 409 {
		t.Fatalf("conflict: %d %s", rec.Code, rec.Body)
	}
	bad := skillZip(t, map[string]string{"demo/SKILL.md": "x", "../evil": "x"})
	if rec := upload(t, s, "bad.zip", bad); rec.Code != 400 || !strings.Contains(rec.Body.String(), "outside") {
		t.Fatalf("malicious archive: %d %s", rec.Code, rec.Body)
	}

	rec := do(s, "GET", "/api/skills/demo", "127.0.0.1:1", s.token, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "references/ref.md") {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	rec = do(s, "GET", "/api/skills/demo/files/references/ref.md", "127.0.0.1:1", s.token, "")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("file: %d %v", rec.Code, rec.Header())
	}
	if rec := do(s, "GET", "/api/skills/demo/files/..%2F..%2Fconfig.json", "127.0.0.1:1", s.token, ""); rec.Code != 404 {
		t.Fatalf("traversal: %d %s", rec.Code, rec.Body)
	}

	if rec := do(s, "PATCH", "/api/skills/demo", "127.0.0.1:1", s.token, `{"enabled":false,"agents":["plan","cyber"]}`); rec.Code != 200 {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body)
	}
	if sk := s.app.Skills.Get("demo"); sk.Enabled || strings.Join(sk.Agents, ",") != "plan,cyber" {
		t.Fatalf("after patch: %+v", sk)
	}
	if rec := do(s, "PATCH", "/api/skills/demo", "127.0.0.1:1", s.token, `{"agents":["bogus"]}`); rec.Code != 400 {
		t.Fatalf("bad agent: %d", rec.Code)
	}
	if rec := do(s, "POST", "/api/chat", "127.0.0.1:1", s.token, `{"text":"hi","skill":"demo"}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "disabled") {
		t.Fatalf("chat with a disabled skill: %d %s", rec.Code, rec.Body)
	}
	if rec := do(s, "POST", "/api/skills/demo/update", "127.0.0.1:1", s.token, ""); rec.Code != 400 || !strings.Contains(rec.Body.String(), "uploaded") {
		t.Fatalf("update upload: %d %s", rec.Code, rec.Body)
	}

	var list struct {
		Skills []struct{ Name string }
		Agents []string
	}
	rec = do(s, "GET", "/api/skills", "127.0.0.1:1", s.token, "")
	json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Skills) == 0 || len(list.Agents) == 0 {
		t.Fatalf("list: %s", rec.Body)
	}
	if rec := do(s, "POST", "/api/skills/reload", "127.0.0.1:1", s.token, ""); rec.Code != 200 {
		t.Fatalf("reload: %d", rec.Code)
	}
	if rec := do(s, "DELETE", "/api/skills/demo", "127.0.0.1:1", s.token, ""); rec.Code != 200 || s.app.Skills.Get("demo") != nil {
		t.Fatalf("delete: %d", rec.Code)
	}
}
