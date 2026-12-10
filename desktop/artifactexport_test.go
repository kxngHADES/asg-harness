package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kxngHADES/asg-harness/internal/artifacts"
)

func TestArtifactExportSavesConvertedAndClientFiles(t *testing.T) {
	a := testDesktopApp(t)
	sc := testSession(t, a, "s1")
	testSession(t, a, "s2")
	art, _, err := a.core.Artifacts.Create(sc, 1, artifacts.Input{Type: "table", Format: "json", Title: "Sales: Q3",
		Content: json.RawMessage(`{"columns":["n"],"rows":[[12345678901234567890]]}`)})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var asked string
	a.saveHook = func(name string) (string, error) { asked = name; return filepath.Join(dir, name), nil }

	f, err := a.ArtifactExport("s1", art.ID, "csv")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f.Path); !f.Saved || string(b) != "n\n12345678901234567890\n" || strings.ContainsAny(asked, `:/\`) {
		t.Fatalf("csv export %+v %q (asked %q)", f, b, asked)
	}

	png := []byte("\x89PNG fake")
	f, err = a.ArtifactSaveData("s1", art.ID, "../../evil name.png", base64.StdEncoding.EncodeToString(png))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f.Path); string(b) != string(png) || filepath.Dir(f.Path) != dir || f.Name != "evil-name.png" {
		t.Fatalf("client export %+v", f)
	}

	a.saveHook = func(string) (string, error) { return "", nil }
	if f, err := a.ArtifactExport("s1", art.ID, "native"); err != nil || !f.Cancelled || f.Saved {
		t.Fatalf("cancelled dialog: %+v %v", f, err)
	}
	if _, err := a.ArtifactExport("s2", art.ID, "csv"); err == nil {
		t.Fatal("another conversation's artifact was exported")
	}
	if _, err := a.ArtifactExport("s1", art.ID, "pdf"); err == nil || !strings.Contains(err.Error(), "supported") {
		t.Fatalf("pdf export: %v", err)
	}
	if _, err := a.ArtifactSaveData("s1", art.ID, "noext", base64.StdEncoding.EncodeToString(png)); err == nil {
		t.Fatal("a file without an extension was saved")
	}
}
