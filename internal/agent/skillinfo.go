package agent

import (
	"fmt"
	"strings"

	"github.com/kxngHADES/asg-harness/internal/skills"
)

// SkillTags are the short labels shown next to a skill in lists: off,
// built-in, project, its version and the agents it is limited to.
func SkillTags(s *skills.Skill) []string {
	var tags []string
	if !s.Enabled {
		tags = append(tags, "off")
	}
	switch {
	case s.Builtin:
		tags = append(tags, "built-in")
	case s.Project:
		tags = append(tags, "project")
	}
	if s.Version != "" {
		tags = append(tags, "v"+strings.TrimPrefix(s.Version, "v"))
	}
	if len(s.Agents) > 0 {
		tags = append(tags, "only "+strings.Join(s.Agents, ","))
	}
	return tags
}

// SkillLine is one plain-text line for `asg skill list`.
func SkillLine(s *skills.Skill) string {
	line := fmt.Sprintf("%-24s %s", s.Name, s.Description)
	if tags := SkillTags(s); len(tags) > 0 {
		line += "  [" + strings.Join(tags, " · ") + "]"
	}
	return line
}

// SkillDetails is the plain-text summary for `asg skill show`.
func SkillDetails(s *skills.Skill) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s — %s\n", s.Name, s.Description)
	field := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "  %-10s %s\n", k+":", v)
		}
	}
	state := "enabled"
	if !s.Enabled {
		state = "disabled"
	}
	agents := "all"
	if len(s.Agents) > 0 {
		agents = strings.Join(s.Agents, ", ")
	}
	field("status", state)
	field("agents", agents)
	field("version", s.Version)
	field("license", s.License)
	field("source", s.Source)
	field("folder", s.Dir)
	field("tools", strings.Join(s.AllowedTools, ", "))
	if !s.InstalledAt.IsZero() {
		field("installed", s.InstalledAt.Local().Format("2006-01-02 15:04"))
	}
	if !s.UpdatedAt.IsZero() {
		field("updated", s.UpdatedAt.Local().Format("2006-01-02 15:04"))
	}
	if files := s.Files(); len(files) > 1 {
		fmt.Fprintf(&b, "  files:\n")
		for _, f := range files {
			fmt.Fprintf(&b, "    %s\n", f)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// UpdatableSkills names the installed skills that can be re-imported from
// where they came from (not built-in, project or uploaded skills). Skills
// that share a source (one repository) are named once, since updating one
// re-imports them all.
func UpdatableSkills(m *skills.Manager) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range m.List() {
		if !s.Builtin && !s.Project && s.Source != "" && !strings.HasPrefix(s.Source, "upload:") && !seen[s.Source] {
			seen[s.Source] = true
			out = append(out, s.Name)
		}
	}
	return out
}
