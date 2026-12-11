// Package skills manages skills in the open Agent Skills format (the format
// Claude uses): loading them from disk, importing them from folders, .skill
// and .zip archives, URLs and GitHub, and remembering which are switched on
// and for which agents.
//
// A skill is a folder containing SKILL.md with YAML front matter, plus any
// supporting files (scripts/, references/, assets/ …):
//
//	---
//	name: my-skill
//	description: What it does and when to use it
//	---
//	Instructions for the model...
//
// Skill content is third-party: nothing in a skill runs on import, and the
// agent treats its instructions as untrusted (see agent.SkillPrompt).
package skills

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kxngHADES/asg-harness/internal/fetch"
)

type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Dir         string `json:"dir"`
	Body        string `json:"-"`
	Source      string `json:"source,omitempty"`
	Builtin     bool   `json:"builtin,omitempty"` // ships inside the binary; Dir is empty
	Project     bool   `json:"project,omitempty"` // lives in the project's .asg/skills
	License     string `json:"license,omitempty"`
	Version     string `json:"version,omitempty"`
	// AllowedTools is the skill's allowed-tools front matter: the tools it
	// expects. ASG does not grant them; the model only has its own tools.
	AllowedTools []string `json:"allowed_tools,omitempty"`
	// Enabled is false when the user switched the skill off.
	Enabled bool `json:"enabled"`
	// Agents limits the skill to these agents (modes, domains or
	// domain/flavor); empty means every agent.
	Agents      []string  `json:"agents,omitempty"`
	InstalledAt time.Time `json:"installed_at,omitzero"`
	UpdatedAt   time.Time `json:"updated_at,omitzero"`

	embedDir string // built-ins: folder name inside builtinFS
}

// AvailableTo reports whether the skill is assigned to any of the scopes.
func (s *Skill) AvailableTo(scopes ...string) bool {
	if len(s.Agents) == 0 {
		return true
	}
	for _, a := range s.Agents {
		for _, sc := range scopes {
			if strings.EqualFold(a, sc) {
				return true
			}
		}
	}
	return false
}

type Manager struct {
	Dirs []string // searched in order; the first is where imports go

	mu sync.Mutex // guards installs and the registry file
}

// NewManager uses ~/.asg/skills plus ./.asg/skills for project-local skills.
func NewManager(home string) *Manager {
	return &Manager{Dirs: []string{filepath.Join(home, "skills"), filepath.Join(".asg", "skills")}}
}

func (m *Manager) InstallDir() string { return m.Dirs[0] }

// List loads every skill found in the skill directories, enabled or not.
func (m *Manager) List() []*Skill {
	reg := m.loadRegistry()
	seen := map[string]bool{}
	out := []*Skill{} // never nil: the dashboard expects a JSON array
	for i, dir := range m.Dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			s, err := Load(filepath.Join(dir, e.Name()))
			if err != nil || seen[s.Name] {
				continue
			}
			s.Project = i > 0
			seen[s.Name] = true
			out = append(out, s)
		}
	}
	// Built-ins come last, so a user skill with the same name replaces one.
	for _, b := range Builtins() {
		if !seen[b.Name] {
			seen[b.Name] = true
			out = append(out, b)
		}
	}
	for _, s := range out {
		if rec := reg.Skills[s.Name]; rec != nil {
			s.Enabled = !rec.Disabled
			s.Agents = rec.Agents
			s.InstalledAt, s.UpdatedAt = rec.InstalledAt, rec.UpdatedAt
			if rec.Source != "" && !s.Builtin {
				s.Source = rec.Source
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Active returns the enabled skills. With scopes it keeps only skills
// assigned to one of them (or to every agent).
func (m *Manager) Active(scopes ...string) []*Skill {
	out := []*Skill{}
	for _, s := range m.List() {
		if s.Enabled && (len(scopes) == 0 || s.AvailableTo(scopes...)) {
			out = append(out, s)
		}
	}
	return out
}

// Get returns the named skill, enabled or not.
func (m *Manager) Get(name string) *Skill {
	for _, s := range m.List() {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// Load parses SKILL.md inside dir. It is forgiving, so skills already on
// disk keep working; imports are checked more strictly.
func Load(dir string) (*Skill, error) {
	data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return nil, err
	}
	s := fromMeta(parseSkill(string(data)))
	s.Dir, s.Enabled = dir, true
	if s.Name == "" {
		s.Name = filepath.Base(dir)
	}
	if src, err := os.ReadFile(filepath.Join(dir, ".source")); err == nil {
		s.Source = strings.TrimSpace(string(src))
	}
	return s, nil
}

func fromMeta(m meta, body string) *Skill {
	return &Skill{Name: m.Name, Description: m.Description, License: m.License, Version: m.Version,
		AllowedTools: m.AllowedTools, Body: strings.TrimSpace(body)}
}

// Remove deletes an installed skill and what ASG remembers about it.
func (m *Manager) Remove(name string) error {
	s := m.Get(name)
	if s == nil {
		return fmt.Errorf("skill %q not found", name)
	}
	if s.Builtin {
		return fmt.Errorf("%q is a built-in skill and can't be removed; disable it, or create a skill with the same name to replace it", name)
	}
	if err := os.RemoveAll(s.Dir); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	reg := m.loadRegistry()
	delete(reg.Skills, name)
	return m.saveRegistry(reg)
}

// Create writes a new skill from a name, description and body.
func (m *Manager) Create(name, description, body string) (*Skill, error) {
	name = slug(name)
	if name == "" {
		return nil, fmt.Errorf("skill name required")
	}
	dir := filepath.Join(m.InstallDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	content := fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\n%s\n", name, strings.ReplaceAll(description, "\n", " "), body)
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		return nil, err
	}
	return Load(dir)
}

// ImportOptions tune an import.
type ImportOptions struct {
	// Force replaces a skill of the same name even when it came from a
	// different source, lives in the project, or has a newer version.
	Force bool
}

// Import installs skills from src with default options. src may be:
//   - a local folder containing SKILL.md (or many skill folders)
//   - a local .skill or .zip archive (as downloaded from Claude)
//   - a local SKILL.md / .md file
//   - github:owner/repo[/path][@ref] or owner/repo shorthand
//   - https://github.com/owner/repo[/tree/ref/path]
//   - an https URL to a raw SKILL.md / .md file or a .skill / .zip archive
//
// It returns the skills that were installed.
func (m *Manager) Import(ctx context.Context, src string) ([]*Skill, error) {
	return m.ImportWith(ctx, src, ImportOptions{})
}

// ImportWith is Import with options.
func (m *Manager) ImportWith(ctx context.Context, src string, opts ImportOptions) ([]*Skill, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, fmt.Errorf("source required")
	}
	if info, err := os.Stat(expand(src)); err == nil {
		return m.importLocal(expand(src), info, opts)
	}
	if owner, repo, ref, sub, ok := parseGitHub(src); ok {
		return m.importGitHub(ctx, owner, repo, ref, sub, src, opts)
	}
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		return m.importURL(ctx, src, opts)
	}
	return nil, fmt.Errorf("don't know how to import %q", src)
}

// ImportArchive installs the skills in a .skill / .zip archive read from r
// (e.g. an upload). name is the original file name, kept as the source.
func (m *Manager) ImportArchive(r io.Reader, name string, opts ImportOptions) ([]*Skill, error) {
	tmp, err := os.CreateTemp("", "asg-upload-*.zip")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(r, maxArchiveBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if n > maxArchiveBytes {
		return nil, fmt.Errorf("skill archive is larger than %d MB", maxArchiveBytes>>20)
	}
	if !fileIsZip(tmp.Name()) {
		return nil, fmt.Errorf("%s is not a skill archive (expected a .skill or .zip file)", filepath.Base(name))
	}
	return m.importArchive(tmp.Name(), "upload:"+filepath.Base(name), opts)
}

// Update re-imports a skill from the source it was installed from.
func (m *Manager) Update(ctx context.Context, name string) ([]*Skill, error) {
	s := m.Get(name)
	switch {
	case s == nil:
		return nil, fmt.Errorf("skill %q not found", name)
	case s.Builtin:
		return nil, fmt.Errorf("%q is built in; it updates with ASG", name)
	case s.Project:
		return nil, fmt.Errorf("%q is a project skill in %s; update it in the project", name, s.Dir)
	case s.Source == "":
		return nil, fmt.Errorf("%q has no recorded source to update from", name)
	case strings.HasPrefix(s.Source, "upload:"):
		return nil, fmt.Errorf("%q was uploaded from %s; import the new file to update it", name, strings.TrimPrefix(s.Source, "upload:"))
	}
	return m.ImportWith(ctx, s.Source, ImportOptions{})
}

var parseGitHub = fetch.ParseGitHub

func (m *Manager) importLocal(path string, info fs.FileInfo, opts ImportOptions) ([]*Skill, error) {
	if info.IsDir() {
		return m.installTree(path, path, true, opts)
	}
	if isArchiveName(path) || fileIsZip(path) {
		return m.importArchive(path, path, opts)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return m.installSingleFile(string(data), strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), path, opts)
}

func (m *Manager) importArchive(path, source string, opts ImportOptions) ([]*Skill, error) {
	tmp, err := extractArchive(path)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	return m.installTree(tmp, source, false, opts)
}

const maxSkillFileBytes = 2 << 20

func (m *Manager) importURL(ctx context.Context, url string, opts ImportOptions) ([]*Skill, error) {
	data, err := fetch.Get(ctx, url, maxArchiveBytes+1)
	if err != nil {
		return nil, err
	}
	if isArchiveName(url) || isZip(data) {
		if len(data) > maxArchiveBytes {
			return nil, fmt.Errorf("skill archive at %s is larger than %d MB", url, maxArchiveBytes>>20)
		}
		tmp, err := os.CreateTemp("", "asg-download-*.zip")
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp.Name())
		_, err = tmp.Write(data)
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, err
		}
		return m.importArchive(tmp.Name(), url, opts)
	}
	if len(data) > maxSkillFileBytes {
		return nil, fmt.Errorf("%s is larger than %d MB; a SKILL.md should be far smaller", url, maxSkillFileBytes>>20)
	}
	base := filepath.Base(strings.SplitN(url, "?", 2)[0])
	name := strings.TrimSuffix(base, filepath.Ext(base))
	if strings.EqualFold(name, "SKILL") {
		name = filepath.Base(filepath.Dir(strings.SplitN(url, "?", 2)[0]))
	}
	return m.installSingleFile(string(data), name, url, opts)
}

// installSingleFile installs a skill that is just a markdown file. Plain
// markdown without front matter gets a generated name and description.
func (m *Manager) installSingleFile(content, fallbackName, source string, opts ImportOptions) ([]*Skill, error) {
	mt, _ := parseSkill(content)
	name := slug(mt.Name)
	if name == "" {
		name = slug(fallbackName)
	}
	if name == "" {
		return nil, fmt.Errorf("can't work out a skill name for %s", source)
	}
	if !strings.HasPrefix(strings.TrimPrefix(content, "\uFEFF"), "---") {
		content = fmt.Sprintf("---\nname: %s\ndescription: Imported from %s\n---\n\n%s", name, source, content)
	}
	tmp, err := os.MkdirTemp("", "asg-skill-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	dir := filepath.Join(tmp, name) // so a skill without a name in its front matter is named after the file
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		return nil, err
	}
	return m.installTree(tmp, source, false, opts)
}

// installTree installs every folder under root that contains a SKILL.md.
// It is all or nothing: every skill is validated and checked for conflicts
// before any is installed. Each skill is copied to a staging folder and
// then moved into place, so a failed copy never leaves half a skill.
// A SKILL.md without a name takes its folder's name, except at the root of
// an archive or download, whose folder is a temporary one: there the name
// is required (nameRoot is false).
func (m *Manager) installTree(root, source string, nameRoot bool, opts ImportOptions) ([]*Skill, error) {
	var dirs []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "__MACOSX") {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "SKILL.md" && d.Type().IsRegular() {
			dirs = append(dirs, filepath.Dir(path))
		}
		return nil
	})
	if len(dirs) == 0 {
		return nil, fmt.Errorf("no SKILL.md found in %s", source)
	}

	var found []*Skill
	var problems []string
	names := map[string]string{}
	for _, d := range dirs {
		rel, _ := filepath.Rel(root, d)
		where := filepath.ToSlash(rel)
		if where == "." {
			where = "SKILL.md"
		} else {
			where += "/SKILL.md"
		}
		data, err := os.ReadFile(filepath.Join(d, "SKILL.md"))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", where, err))
			continue
		}
		mt, _ := parseSkill(string(data))
		if mt.Name == "" && (nameRoot || d != root) {
			mt.Name = filepath.Base(d)
		}
		if err := validate(mt); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", where, err))
			continue
		}
		if prev, dup := names[mt.Name]; dup {
			problems = append(problems, fmt.Sprintf("%s and %s both define a skill named %q", prev, where, mt.Name))
			continue
		}
		names[mt.Name] = where
		s, err := Load(d)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", where, err))
			continue
		}
		s.Name = mt.Name
		found = append(found, s)
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("invalid skill in %s:\n  %s", source, strings.Join(problems, "\n  "))
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range found {
		if err := m.checkConflict(s, source, opts); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(m.InstallDir(), 0o755); err != nil {
		return nil, err
	}
	reg := m.loadRegistry()
	now := time.Now().UTC().Truncate(time.Second)
	var out []*Skill
	for _, s := range found {
		dest := filepath.Join(m.InstallDir(), s.Name)
		if abs(dest) != abs(s.Dir) {
			if err := m.place(s.Dir, dest, source); err != nil {
				return out, err
			}
		}
		rec := reg.Skills[s.Name]
		if rec == nil {
			rec = &record{InstalledAt: now}
			reg.Skills[s.Name] = rec
		} else {
			if rec.InstalledAt.IsZero() {
				rec.InstalledAt = now
			}
			rec.UpdatedAt = now
		}
		rec.Source, rec.Version = source, s.Version
		if err := m.saveRegistry(reg); err != nil {
			return out, err
		}
		if got, err := Load(dest); err == nil {
			got.Enabled, got.Agents = !rec.Disabled, rec.Agents
			got.InstalledAt, got.UpdatedAt, got.Source = rec.InstalledAt, rec.UpdatedAt, rec.Source
			out = append(out, got)
		}
	}
	return out, nil
}

// place copies src into a staging folder next to dest and swaps it in.
func (m *Manager) place(src, dest, source string) error {
	staging, err := os.MkdirTemp(m.InstallDir(), ".staging-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := copySkill(src, staging); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(staging, ".source"), []byte(source), 0o644); err != nil {
		return err
	}
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	return os.Rename(staging, dest)
}

// checkConflict refuses to replace a different skill of the same name: one
// from another source, a hand-written or project skill, or a newer version.
// Re-importing from the same source is an update.
func (m *Manager) checkConflict(s *Skill, source string, opts ImportOptions) error {
	if opts.Force {
		return nil
	}
	old := m.Get(s.Name)
	if old == nil || old.Builtin || abs(old.Dir) == abs(s.Dir) {
		return nil
	}
	hint := "; pass --force to replace it"
	switch {
	case old.Project:
		return fmt.Errorf("%w: a project skill named %q already exists in %s%s", ErrConflict, s.Name, old.Dir, hint)
	case old.Source == "":
		return fmt.Errorf("%w: a skill named %q you created already exists in %s%s", ErrConflict, s.Name, old.Dir, hint)
	case !sameSource(old.Source, source):
		return fmt.Errorf("%w: skill %q is already installed from %s%s", ErrConflict, s.Name, old.Source, hint)
	case old.Version != "" && s.Version != "" && compareVersions(s.Version, old.Version) < 0:
		return fmt.Errorf("%w: importing would downgrade %q from %s to %s%s", ErrConflict, s.Name, old.Version, s.Version, hint)
	}
	return nil
}

func sameSource(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if strings.EqualFold(strings.TrimSuffix(a, "/"), strings.TrimSuffix(b, "/")) {
		return true
	}
	// One GitHub repository is one source, whichever folder of it was named.
	if oa, ra, _, _, ok := parseGitHub(a); ok {
		if ob, rb, _, _, ok := parseGitHub(b); ok {
			return strings.EqualFold(oa, ob) && strings.EqualFold(ra, rb)
		}
	}
	if _, err := os.Stat(a); err == nil {
		return abs(a) == abs(b)
	}
	return false
}

// copySkill copies a skill folder. It skips links, devices and
// version-control folders, writes files without execute bits, and stops
// at the same size limits as archives.
func copySkill(src, dst string) error {
	var total int64
	files := 0
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != src && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "__pycache__") {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() || d.Name() == ".source" {
			return nil // links and special files never come along
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		files++
		switch {
		case info.Size() > maxFileBytes:
			return fmt.Errorf("%s is larger than %d MB", rel, maxFileBytes>>20)
		case total > maxExtractBytes:
			return fmt.Errorf("skill is larger than %d MB", maxExtractBytes>>20)
		case files > maxArchiveFiles:
			return fmt.Errorf("skill has more than %d files", maxArchiveFiles)
		}
		return copyFile(p, filepath.Join(dst, rel))
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func (m *Manager) importGitHub(ctx context.Context, owner, repo, ref, sub, source string, opts ImportOptions) ([]*Skill, error) {
	root, tmp, err := fetch.GitHub(ctx, owner, repo, ref)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if sub != "" {
		root = filepath.Join(root, filepath.FromSlash(sub))
		if !strings.HasPrefix(abs(root), abs(tmp)) {
			return nil, fmt.Errorf("path %q leaves the repository", sub)
		}
		if info, err := os.Stat(root); err == nil && !info.IsDir() {
			name := strings.TrimSuffix(filepath.Base(root), filepath.Ext(root))
			if strings.EqualFold(name, "SKILL") {
				return m.installTree(filepath.Dir(root), source, true, opts)
			}
			if isArchiveName(root) {
				return m.importArchive(root, source, opts)
			}
			data, err := os.ReadFile(root)
			if err != nil {
				return nil, err
			}
			return m.installSingleFile(string(data), name, source, opts)
		}
	}
	return m.installTree(root, source, sub != "", opts)
}

var reSlug = regexp.MustCompile(`[^a-z0-9._-]+`)

func slug(s string) string {
	return strings.Trim(reSlug.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-"), "-.")
}

func abs(p string) string { return fetch.Abs(p) }

func expand(p string) string { return fetch.Expand(p) }
