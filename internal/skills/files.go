package skills

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const maxListedFiles = 500

// Files lists the files bundled with a skill (scripts/, references/,
// assets/ …) as slash-separated paths relative to its folder. It skips
// ASG's own bookkeeping and version-control folders.
func (s *Skill) Files() []string {
	if s.Dir == "" {
		return []string{"SKILL.md"}
	}
	var out []string
	root := os.DirFS(s.Dir)
	_ = fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return nil
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "__pycache__") {
			return fs.SkipDir
		}
		if d.IsDir() || d.Name() == ".source" || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		out = append(out, p)
		if len(out) >= maxListedFiles {
			return fs.SkipAll
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// ReadFile reads a file bundled with the skill. rel must stay inside the
// skill's folder: absolute paths, ".." and links that lead out are
// refused. At most limit bytes are returned; truncated reports whether
// the file was longer.
func (s *Skill) ReadFile(rel string, limit int64) (data []byte, truncated bool, err error) {
	rel = strings.TrimSpace(strings.ReplaceAll(rel, `\`, "/"))
	clean := path.Clean(strings.TrimPrefix(rel, "./"))
	if rel == "" || clean == "." || !filepath.IsLocal(filepath.FromSlash(clean)) {
		return nil, false, fmt.Errorf("%q is not a file inside skill %s", rel, s.Name)
	}
	if s.Dir == "" { // built-in: only SKILL.md exists
		if !strings.EqualFold(clean, "SKILL.md") {
			return nil, false, fmt.Errorf("built-in skill %s has no file %q", s.Name, rel)
		}
		data, err := builtinFS.ReadFile(path.Join("builtin", s.embedDir, "SKILL.md"))
		if err != nil {
			return nil, false, err
		}
		return clip(data, limit)
	}
	root, err := os.OpenRoot(s.Dir) // os.Root refuses paths and links that escape
	if err != nil {
		return nil, false, err
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(clean))
	if err != nil {
		return nil, false, fmt.Errorf("skill %s has no file %q", s.Name, rel)
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || info.IsDir() {
		return nil, false, fmt.Errorf("%q in skill %s is a folder, not a file", rel, s.Name)
	}
	data, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, err
	}
	return clip(data, limit)
}

func clip(data []byte, limit int64) ([]byte, bool, error) {
	if int64(len(data)) > limit {
		return data[:limit], true, nil
	}
	return data, false, nil
}
