package skills

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// meta is the part of SKILL.md front matter ASG understands. It follows
// the open Agent Skills format: name and description are required, the
// rest is optional.
type meta struct {
	Name         string
	Description  string
	License      string
	Version      string
	AllowedTools []string
}

// parseSkill splits SKILL.md into its front matter and body. It parses the
// front matter as YAML and falls back to a forgiving line parser when the
// YAML is malformed, so a slightly broken skill still loads.
func parseSkill(text string) (meta, string) {
	block, body, ok := splitFrontMatter(text)
	if !ok {
		return meta{}, strings.TrimPrefix(text, "\uFEFF")
	}
	var raw struct {
		Name         string         `yaml:"name"`
		Description  string         `yaml:"description"`
		License      string         `yaml:"license"`
		Version      any            `yaml:"version"`
		AllowedTools any            `yaml:"allowed-tools"`
		Metadata     map[string]any `yaml:"metadata"`
	}
	if err := yaml.Unmarshal([]byte(block), &raw); err != nil {
		m, b := parseFrontMatter(text)
		return meta{Name: m["name"], Description: m["description"], License: m["license"], Version: m["version"], AllowedTools: splitTools(m["allowed-tools"])}, b
	}
	out := meta{
		Name:        strings.TrimSpace(raw.Name),
		Description: strings.Join(strings.Fields(raw.Description), " "),
		License:     strings.TrimSpace(raw.License),
		Version:     scalar(raw.Version),
	}
	if out.Version == "" && raw.Metadata != nil {
		out.Version = scalar(raw.Metadata["version"])
	}
	switch v := raw.AllowedTools.(type) {
	case string:
		out.AllowedTools = splitTools(v)
	case []any:
		for _, t := range v {
			if s := scalar(t); s != "" {
				out.AllowedTools = append(out.AllowedTools, s)
			}
		}
	}
	return out, body
}

func scalar(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case int, int64, float64, bool:
		return fmt.Sprint(v)
	}
	return ""
}

// splitTools accepts "Read Grep", "Read, Grep" or "Bash(git:*) Read".
func splitTools(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// splitFrontMatter returns the YAML between the leading --- lines and the
// text after them.
func splitFrontMatter(text string) (block, body string, ok bool) {
	text = strings.TrimPrefix(text, "\uFEFF")
	if !strings.HasPrefix(text, "---") {
		return "", text, false
	}
	rest := strings.TrimPrefix(text[3:], "\r")
	rest = strings.TrimPrefix(rest, "\n")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", text, false
	}
	body = rest[end+4:]
	body = strings.TrimPrefix(strings.TrimPrefix(body, "\r"), "\n")
	return rest[:end], body, true
}

// parseFrontMatter is the forgiving line parser: key: value pairs, with
// indented lines folded into the previous value.
func parseFrontMatter(text string) (map[string]string, string) {
	m := map[string]string{}
	block, body, ok := splitFrontMatter(text)
	if !ok {
		return m, body
	}
	var lastKey string
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimRight(line, "\r")
		if k, v, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			lastKey = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if v == "|" || v == ">" || v == ">-" || v == "|-" {
				v = ""
			}
			m[lastKey] = strings.Trim(v, `"'`)
		} else if lastKey != "" && strings.TrimSpace(line) != "" {
			m[lastKey] = strings.TrimSpace(m[lastKey] + " " + strings.TrimSpace(line))
		}
	}
	return m, body
}

// maxDescriptionLen is a sanity cap, not the format's recommended 1024:
// some published skills (Anthropic's own among them) run longer. The
// system prompt clips descriptions anyway.
const (
	maxNameLen        = 64
	maxDescriptionLen = 8192
)

var reName = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*$`)

// validate checks the fields the Agent Skills format requires. Imports
// reject a skill that fails; skills already on disk still load.
func validate(m meta) error {
	switch {
	case m.Name == "":
		return fmt.Errorf("SKILL.md front matter has no name")
	case len(m.Name) > maxNameLen:
		return fmt.Errorf("skill name %q is longer than %d characters", m.Name, maxNameLen)
	case !reName.MatchString(m.Name):
		return fmt.Errorf("skill name %q must use lowercase letters, digits and hyphens", m.Name)
	case strings.TrimSpace(m.Description) == "":
		return fmt.Errorf("skill %q has no description in its front matter", m.Name)
	case utf8.RuneCountInString(m.Description) > maxDescriptionLen:
		return fmt.Errorf("skill %q description is longer than %d characters", m.Name, maxDescriptionLen)
	}
	return nil
}
