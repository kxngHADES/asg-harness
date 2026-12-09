package artifacts

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fileURI(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

func mustCreate(t *testing.T, s *Store, sc Scope, in Input) Artifact {
	t.Helper()
	a, created, err := s.Create(sc, 1, in)
	if err != nil || !created {
		t.Fatalf("create: %v (created=%v)", err, created)
	}
	return a
}

func text(s string) json.RawMessage { b, _ := json.Marshal(s); return b }

func TestPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := mustCreate(t, s, scopeA, Input{Type: "code", Format: "diff", Title: "Fix", Content: text("@@ -1 +1 @@\n-a\n+b")})
	if _, _, err := s.Update(scopeA, 2, Input{ID: a.ID, Content: text("@@ -1 +1 @@\n-a\n+c")}); err != nil {
		t.Fatal(err)
	}

	re, err := OpenStore(dir) // a fresh process
	if err != nil {
		t.Fatal(err)
	}
	got, err := re.Get(scopeA, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != a.ID || got.Revision != 2 || got.Turn != 2 || !strings.Contains(string(got.Content), "+c") {
		t.Fatalf("reloaded artifact: %+v %s", got, got.Content)
	}
	if l := re.List(scopeA, Filter{}); len(l) != 1 || l[0].Content != nil {
		t.Fatalf("list after restart must hold metadata only: %+v", l)
	}
	// Metadata and content live in separate files; old revisions are gone.
	ents, _ := os.ReadDir(filepath.Join(dir, a.ID))
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "content.2.json,meta.json" {
		t.Fatalf("files on disk: %v", names)
	}
	meta, _ := os.ReadFile(filepath.Join(dir, a.ID, "meta.json"))
	if bytes.Contains(meta, []byte("+c")) {
		t.Fatal("meta.json must not hold the content")
	}
}

func TestBinaryContentIsImported(t *testing.T) {
	dir := t.TempDir()
	s, _ := OpenStore(dir)
	src := filepath.Join(t.TempDir(), "shot 1.png")
	png := []byte("\x89PNG fake image bytes")
	if err := os.WriteFile(src, png, 0o644); err != nil {
		t.Fatal(err)
	}
	a := mustCreate(t, s, scopeA, Input{Type: "media", Format: "reference", Title: "Shot", ContentRef: &ContentRef{URI: fileURI(src), MediaType: "image/png"}})
	sum := sha256.Sum256(png)
	if !strings.HasPrefix(a.ContentRef.URI, "asg://artifacts/"+a.ID+"/blobs/") || a.ContentRef.SizeBytes != int64(len(png)) || a.ContentRef.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("ref not rewritten to storage: %+v", a.ContentRef)
	}
	_ = os.Remove(src) // the stored copy must not depend on the original
	_, f, err := s.Export(scopeA, a.ID, "native")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f.Path); !bytes.Equal(b, png) || filepath.Base(f.Path) != "shot-1.png" {
		t.Fatalf("exported blob %s: %q", f.Path, b)
	}

	bad := filepath.Join(t.TempDir(), "x.png")
	_ = os.WriteFile(bad, png, 0o644)
	_, _, err = s.Create(scopeA, 1, Input{Type: "media", Format: "reference", Title: "Bad", ContentRef: &ContentRef{URI: fileURI(bad), MediaType: "image/png", SHA256: strings.Repeat("0", 64)}})
	if code(err) != CodeInvalidReference {
		t.Fatalf("hash mismatch: %v", err)
	}
	_, _, err = s.Create(scopeA, 1, Input{Type: "media", Format: "reference", Title: "Missing", ContentRef: &ContentRef{URI: fileURI(filepath.Join(dir, "nope.png")), MediaType: "image/png"}})
	if code(err) != CodeInvalidReference {
		t.Fatalf("missing file: %v", err)
	}
	if n := len(s.List(scopeA, Filter{})); n != 1 {
		t.Fatalf("failed creates must not be stored: %d artifacts", n)
	}
	assertOnlyDirs(t, dir, a.ID, exportsDir)
}

func assertOnlyDirs(t *testing.T, dir string, want ...string) {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	var got []string
	for _, e := range ents {
		got = append(got, e.Name())
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("store holds %v, want %v", got, want)
	}
}

// failing wraps a backend and fails Save on demand.
type failing struct {
	Backend
	fail bool
}

func (f *failing) Save(a Artifact) error {
	if f.fail {
		return errors.New("disk full")
	}
	return f.Backend.Save(a)
}

func TestFailedWritesReportErrors(t *testing.T) {
	dir := t.TempDir()
	fb := &failing{Backend: newFileBackend(dir)}
	s, err := OpenBackend(fb, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	a := mustCreate(t, s, scopeA, Input{Type: "document", Format: "text", Title: "Keep", Content: text("v1")})
	fb.fail = true
	if _, _, err := s.Create(scopeA, 1, Input{Type: "document", Format: "text", Title: "Lost", Content: text("x")}); code(err) != CodeStorage {
		t.Fatalf("failed create must be a storage_error: %v", err)
	}
	if _, _, err := s.Update(scopeA, 2, Input{ID: a.ID, Content: text("v2")}); code(err) != CodeStorage {
		t.Fatalf("failed update must be a storage_error: %v", err)
	}
	if _, _, err := s.Delete(scopeA, a.ID); code(err) != CodeStorage {
		t.Fatalf("failed delete must be a storage_error: %v", err)
	}
	got, err := s.Get(scopeA, a.ID)
	if err != nil || got.Revision != 1 || string(got.Content) != `"v1"` || got.DeletedAt != nil {
		t.Fatalf("failed writes must leave the last good version: %+v %v", got, err)
	}
	if n := len(s.List(scopeA, Filter{})); n != 1 {
		t.Fatalf("failed create left %d artifacts", n)
	}
}

func TestCleanupRemovesOrphans(t *testing.T) {
	dir := t.TempDir()
	s, _ := OpenStore(dir)
	a := mustCreate(t, s, scopeA, Input{Type: "document", Format: "text", Title: "Live", Content: text("ok")})
	// A create that crashed before committing meta.json.
	orphan := filepath.Join(dir, "art_ffffffffffffffffffffffffffffffff")
	_ = os.MkdirAll(orphan, 0o755)
	_ = os.WriteFile(filepath.Join(orphan, "content.1.json"), []byte(`"x"`), 0o644)
	// Leftovers inside a live artifact: a temp file, an old revision and a stray blob.
	live := filepath.Join(dir, a.ID)
	_ = os.WriteFile(filepath.Join(live, "meta.json.tmp"), []byte("{"), 0o644)
	_ = os.WriteFile(filepath.Join(live, "content.0.json"), []byte(`"old"`), 0o644)
	_ = os.MkdirAll(filepath.Join(live, "blobs"), 0o755)
	_ = os.WriteFile(filepath.Join(live, "blobs", "1-stray.png"), []byte("x"), 0o644)
	// Exports of an artifact that no longer exists.
	_ = os.MkdirAll(filepath.Join(dir, exportsDir, "art_eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"), 0o755)

	if _, err := OpenBackend(newFileBackend(dir), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatal("orphan directory survived cleanup")
	}
	ents, _ := os.ReadDir(live)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "blobs,content.1.json,meta.json" {
		t.Fatalf("live artifact after cleanup: %v", names)
	}
	if b, _ := os.ReadDir(filepath.Join(live, "blobs")); len(b) != 0 {
		t.Fatal("unreferenced blob survived cleanup")
	}
	if e, _ := os.ReadDir(filepath.Join(dir, exportsDir)); len(e) != 0 {
		t.Fatal("orphaned exports survived cleanup")
	}
	// A recent partial write is left alone (it may still be in progress).
	_ = os.MkdirAll(orphan, 0o755)
	if _, err := OpenStore(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); err != nil {
		t.Fatal("cleanup must respect the grace period")
	}
}

func TestRetentionAndDeletion(t *testing.T) {
	dir := t.TempDir()
	s, _ := OpenStore(dir)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	gone := mustCreate(t, s, scopeA, Input{Type: "document", Format: "text", Title: "Gone", Content: text("a")})
	kept := mustCreate(t, s, scopeA, Input{Type: "document", Format: "text", Title: "Kept", Content: text("b")})
	if _, deleted, err := s.Delete(scopeA, gone.ID); err != nil || !deleted {
		t.Fatal(err)
	}
	// The soft delete survives a restart and the content is still on disk.
	re, _ := OpenStore(dir)
	if _, err := re.Get(scopeA, gone.ID); code(err) != CodeDeleted {
		t.Fatalf("deleted after restart: %v", err)
	}
	re.now = func() time.Time { return now.Add(29 * 24 * time.Hour) }
	if n, _ := re.Purge(); n != 0 {
		t.Fatalf("purged %d before the retention period ended", n)
	}
	re.now = func() time.Time { return now.Add(31 * 24 * time.Hour) }
	if n, _ := re.Purge(); n != 1 {
		t.Fatalf("purged %d, want 1", n)
	}
	if _, err := re.Get(scopeA, gone.ID); code(err) != CodeNotFound {
		t.Fatalf("purged artifact: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, gone.ID)); !os.IsNotExist(err) {
		t.Fatal("purged artifact still on disk")
	}
	// Retention.Days expires artifacts not updated for that long.
	re.Retention = func() Retention { return Retention{Days: 7} }
	re.now = func() time.Time { return now.Add(6 * 24 * time.Hour) }
	if n, _ := re.Purge(); n != 0 {
		t.Fatalf("purged %d too early", n)
	}
	re.now = func() time.Time { return now.Add(8 * 24 * time.Hour) }
	if n, _ := re.Purge(); n != 1 {
		t.Fatalf("expired %d, want 1 (%s)", n, kept.ID)
	}
}

func TestDeleteConversation(t *testing.T) {
	dir := t.TempDir()
	s, _ := OpenStore(dir)
	other := Scope{User: "u1", Conversation: "conv-b"}
	mustCreate(t, s, scopeA, Input{Type: "document", Format: "text", Title: "A", Content: text("a")})
	b := mustCreate(t, s, other, Input{Type: "document", Format: "text", Title: "B", Content: text("b")})
	if n, err := s.DeleteConversation("conv-a"); err != nil || n != 1 {
		t.Fatalf("DeleteConversation: %d %v", n, err)
	}
	if len(s.List(scopeA, Filter{IncludeDeleted: true})) != 0 || len(s.List(other, Filter{})) != 1 {
		t.Fatal("DeleteConversation removed the wrong artifacts")
	}
	assertOnlyDirs(t, dir, b.ID)
}

func TestDecodeReadsOlderMinorVersions(t *testing.T) {
	// A 1.0 envelope (no user/workspace fields) still loads and validates.
	b, _ := os.ReadFile(filepath.Join("testdata", "examples", "diagram-mermaid.json"))
	a, err := Decode(b)
	if err != nil || a.SchemaVersion != "1.0" || a.UserID != "" {
		t.Fatalf("decode 1.0: %+v %v", a, err)
	}
	if err := Validate(a, Limits{}); err != nil {
		t.Fatal(err)
	}
}
