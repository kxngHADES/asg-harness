package skills

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type zfile struct {
	name string
	body string
	mode fs.FileMode // 0 = regular file
}

func makeZip(t *testing.T, files []zfile) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		if f.mode != 0 {
			h.SetMode(f.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(f.body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeZip(t *testing.T, name string, files []zfile) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, makeZip(t, files), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

const pdfSkill = "---\nname: pdf-tools\ndescription: Work with PDF files\nlicense: MIT\nallowed-tools: Read, Bash\nmetadata:\n  version: \"1.2.0\"\n---\n# PDF\nSee references/forms.md\n"

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	return &Manager{Dirs: []string{t.TempDir()}}
}

func TestImportSkillArchive(t *testing.T) {
	// A .skill file from Claude: a zip holding one top-level skill folder.
	p := writeZip(t, "pdf-tools.skill", []zfile{
		{name: "pdf-tools/"},
		{name: "pdf-tools/SKILL.md", body: pdfSkill},
		{name: "pdf-tools/scripts/fill.py", body: "print('hi')", mode: 0o755},
		{name: "pdf-tools/references/forms.md", body: "forms"},
		{name: "pdf-tools/assets/logo.txt", body: "logo"},
		{name: "__MACOSX/pdf-tools/._SKILL.md", body: "junk"},
	})
	m := newTestManager(t)
	got, err := m.Import(context.Background(), p)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(got) != 1 || got[0].Name != "pdf-tools" || got[0].Version != "1.2.0" || got[0].License != "MIT" {
		t.Fatalf("got %+v", got)
	}
	if strings.Join(got[0].AllowedTools, ",") != "Read,Bash" {
		t.Errorf("allowed tools = %v", got[0].AllowedTools)
	}
	sk := m.Get("pdf-tools")
	if sk == nil || !sk.Enabled || sk.Source != p || sk.InstalledAt.IsZero() {
		t.Fatalf("installed skill = %+v", sk)
	}
	want := []string{"SKILL.md", "assets/logo.txt", "references/forms.md", "scripts/fill.py"}
	if files := sk.Files(); strings.Join(files, ",") != strings.Join(want, ",") {
		t.Errorf("files = %v, want %v", files, want)
	}
	data, _, err := sk.ReadFile("references/forms.md", 1<<20)
	if err != nil || string(data) != "forms" {
		t.Errorf("read reference: %q %v", data, err)
	}
	if info, err := os.Stat(filepath.Join(sk.Dir, "scripts", "fill.py")); err != nil || info.Mode().Perm()&0o111 != 0 {
		t.Errorf("script should be installed without execute bits: %v %v", info.Mode(), err)
	}
}

func TestImportZipRootSkill(t *testing.T) {
	// SKILL.md at the archive root: the name must come from the front matter.
	ok := writeZip(t, "x.zip", []zfile{{name: "SKILL.md", body: "---\nname: rooted\ndescription: d\n---\nbody"}})
	m := newTestManager(t)
	if got, err := m.Import(context.Background(), ok); err != nil || len(got) != 1 || got[0].Name != "rooted" {
		t.Fatalf("root skill: %v %v", got, err)
	}
	noName := writeZip(t, "y.zip", []zfile{{name: "SKILL.md", body: "---\ndescription: d\n---\nbody"}})
	if _, err := m.Import(context.Background(), noName); err == nil || !strings.Contains(err.Error(), "no name") {
		t.Fatalf("want a missing-name error, got %v", err)
	}
}

func TestImportArchiveRejectsMalicious(t *testing.T) {
	good := zfile{name: "s/SKILL.md", body: "---\nname: s\ndescription: d\n---\n"}
	cases := []struct {
		name  string
		files []zfile
		want  string
	}{
		{"zip slip", []zfile{good, {name: "../evil.txt", body: "x"}}, "outside"},
		{"nested slip", []zfile{good, {name: "s/../../evil.txt", body: "x"}}, "outside"},
		{"backslash slip", []zfile{good, {name: `s\..\..\evil.txt`, body: "x"}}, "outside"},
		{"absolute", []zfile{good, {name: "/etc/evil", body: "x"}}, "absolute"},
		{"drive letter", []zfile{good, {name: "C:/evil", body: "x"}}, "absolute"},
		{"symlink", []zfile{good, {name: "s/link", body: "/etc/passwd", mode: fs.ModeSymlink | 0o777}}, "link"},
		{"duplicate", []zfile{good, {name: "s/a.md", body: "1"}, {name: "S/A.md", body: "2"}}, "repeats"},
		{"no description", []zfile{{name: "s/SKILL.md", body: "---\nname: s\n---\n"}}, "no description"},
		{"bad name", []zfile{{name: "s/SKILL.md", body: "---\nname: Bad Name!\ndescription: d\n---\n"}}, "lowercase"},
		{"two of a name", []zfile{good, {name: "t/SKILL.md", body: good.body}}, "both define"},
		{"no skill", []zfile{{name: "readme.txt", body: "x"}}, "no SKILL.md"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newTestManager(t)
			_, err := m.Import(context.Background(), writeZip(t, "bad.skill", c.files))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
			if len(m.List()) != len(Builtins()) {
				t.Fatalf("a rejected archive installed something: %v", m.List())
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(m.InstallDir()), "evil.txt")); err == nil {
				t.Fatal("zip slip wrote outside the folder")
			}
		})
	}
}

func TestImportArchiveNotZip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "fake.skill")
	os.WriteFile(p, []byte("not a zip"), 0o644)
	if _, err := newTestManager(t).Import(context.Background(), p); err == nil || !strings.Contains(err.Error(), "not a valid skill archive") {
		t.Fatalf("got %v", err)
	}
	if _, err := newTestManager(t).ImportArchive(strings.NewReader("nope"), "x.skill", ImportOptions{}); err == nil {
		t.Fatal("ImportArchive accepted a non-zip")
	}
}

func TestImportArchiveUpload(t *testing.T) {
	data := makeZip(t, []zfile{{name: "up/SKILL.md", body: "---\nname: up\ndescription: d\n---\nhi"}})
	m := newTestManager(t)
	got, err := m.ImportArchive(bytes.NewReader(data), "up.skill", ImportOptions{})
	if err != nil || len(got) != 1 || got[0].Source != "upload:up.skill" {
		t.Fatalf("upload: %v %v", got, err)
	}
	if _, err := m.Update(context.Background(), "up"); err == nil || !strings.Contains(err.Error(), "uploaded") {
		t.Fatalf("update of an upload: %v", err)
	}
}

func TestArchivePath(t *testing.T) {
	for _, n := range []string{"a/../../x", "/abs", "c:/x", "..", "a/\x00b"} {
		if _, _, err := archivePath(n); err == nil {
			t.Errorf("archivePath(%q) accepted", n)
		}
	}
	if c, skip, err := archivePath(`dir\sub\f.md`); err != nil || skip || c != "dir/sub/f.md" {
		t.Errorf("backslashes: %q %v %v", c, skip, err)
	}
	if _, skip, _ := archivePath("__MACOSX/x"); !skip {
		t.Error("__MACOSX not skipped")
	}
}

func TestImportConflicts(t *testing.T) {
	ctx := context.Background()
	m := newTestManager(t)
	v1 := writeZip(t, "a.skill", []zfile{{name: "s/SKILL.md", body: "---\nname: s\ndescription: d\nversion: 1.0.0\n---\nv1"}})
	if _, err := m.Import(ctx, v1); err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled("s", false); err != nil {
		t.Fatal(err)
	}

	// Same name from another source: refused unless forced.
	other := writeZip(t, "b.skill", []zfile{{name: "s/SKILL.md", body: "---\nname: s\ndescription: d\n---\nother"}})
	if _, err := m.Import(ctx, other); !errors.Is(err, ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}

	// Same source, newer version: an update that keeps the user's settings.
	os.WriteFile(v1, makeZip(t, []zfile{{name: "s/SKILL.md", body: "---\nname: s\ndescription: d\nversion: 1.1.0\n---\nv2"}}), 0o644)
	if _, err := m.Update(ctx, "s"); err != nil {
		t.Fatalf("update: %v", err)
	}
	sk := m.Get("s")
	if sk.Body != "v2" || sk.Version != "1.1.0" || sk.Enabled || sk.UpdatedAt.IsZero() {
		t.Fatalf("after update: %+v", sk)
	}

	// Same source, older version: a downgrade, refused unless forced.
	os.WriteFile(v1, makeZip(t, []zfile{{name: "s/SKILL.md", body: "---\nname: s\ndescription: d\nversion: 0.9.0\n---\nold"}}), 0o644)
	if _, err := m.Import(ctx, v1); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("want downgrade conflict, got %v", err)
	}
	if _, err := m.ImportWith(ctx, other, ImportOptions{Force: true}); err != nil {
		t.Fatalf("forced import: %v", err)
	}
	if m.Get("s").Body != "other" {
		t.Fatal("force did not replace the skill")
	}
}

func TestEnableAndAssign(t *testing.T) {
	m := newTestManager(t)
	for _, n := range []string{"a", "b"} {
		if _, err := m.Create(n, "desc "+n, "body"); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SetEnabled("a", false); err != nil {
		t.Fatal(err)
	}
	if err := m.SetAgents("b", []string{"Cyber", "plan", "cyber"}); err != nil {
		t.Fatal(err)
	}
	names := func(list []*Skill) string {
		var out []string
		for _, s := range list {
			if !s.Builtin {
				out = append(out, s.Name)
			}
		}
		return strings.Join(out, ",")
	}
	if got := names(m.Active()); got != "b" {
		t.Errorf("Active() = %q", got)
	}
	if got := names(m.Active("build", "software")); got != "" {
		t.Errorf("Active(build, software) = %q", got)
	}
	if got := names(m.Active("build", "cyber")); got != "b" {
		t.Errorf("Active(build, cyber) = %q", got)
	}
	if got := m.Get("b").Agents; strings.Join(got, ",") != "cyber,plan" {
		t.Errorf("agents = %v", got)
	}
	m.SetAgents("b", []string{"all"})
	if len(m.Get("b").Agents) != 0 {
		t.Error("\"all\" should clear the assignment")
	}
	if err := m.SetEnabled("missing", true); err == nil {
		t.Error("enabled a missing skill")
	}
	// Built-ins can be switched off but not removed.
	if b := Builtins(); len(b) > 0 {
		if err := m.SetEnabled(b[0].Name, false); err != nil || m.Get(b[0].Name).Enabled {
			t.Errorf("disable built-in: %v", err)
		}
	}
	if err := m.Remove("a"); err != nil || m.Get("a") != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, ok := m.loadRegistry().Skills["a"]; ok {
		t.Error("remove left a registry record")
	}
}

func TestReadFileStaysInside(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "s")
	os.MkdirAll(filepath.Join(dir, "references"), 0o755)
	os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: s\ndescription: d\n---\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "references", "r.md"), []byte("0123456789"), 0o644)
	os.WriteFile(filepath.Join(root, "secret.txt"), []byte("secret"), 0o644)
	sk, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../secret.txt", "references/../../secret.txt", filepath.Join(root, "secret.txt"), "", ".", "references"} {
		if _, _, err := sk.ReadFile(bad, 100); err == nil {
			t.Errorf("ReadFile(%q) succeeded", bad)
		}
	}
	if os.Symlink(filepath.Join(root, "secret.txt"), filepath.Join(dir, "link.txt")) == nil {
		if _, _, err := sk.ReadFile("link.txt", 100); err == nil {
			t.Error("ReadFile followed a link out of the skill")
		}
	}
	data, trunc, err := sk.ReadFile(`references\r.md`, 4)
	if err != nil || string(data) != "0123" || !trunc {
		t.Errorf("truncated read: %q %v %v", data, trunc, err)
	}
}

func TestSameSource(t *testing.T) {
	if !sameSource("github:anthropics/skills/skills/pdf", "https://github.com/Anthropics/skills") {
		t.Error("folders of one GitHub repo should be one source")
	}
	if sameSource("github:anthropics/skills", "github:someone/skills") {
		t.Error("different repos treated as one source")
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.2.10", "1.2.9", 1}, {"v1.0", "1.0.0", 0}, {"0.9", "1.0", -1}, {"1.0.0-beta", "1.0.0-alpha", 1},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q, %q) = %d", c.a, c.b, got)
		}
	}
}

func TestParseSkillYAML(t *testing.T) {
	mt, body := parseSkill("---\nname: x\ndescription: |\n  multi\n  line\nallowed-tools:\n  - Read\n  - Grep\nversion: 2\n---\nBody")
	if mt.Name != "x" || mt.Description != "multi line" || strings.Join(mt.AllowedTools, ",") != "Read,Grep" || mt.Version != "2" || body != "Body" {
		t.Fatalf("got %+v %q", mt, body)
	}
	// Malformed YAML falls back to the line parser.
	mt, _ = parseSkill("---\nname: y\ndescription: has: colons: [unbalanced\n---\n")
	if mt.Name != "y" || mt.Description == "" {
		t.Fatalf("fallback: %+v", mt)
	}
}
