package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// registryFile sits in the install folder; List skips dot files, so it is
// never mistaken for a skill.
const registryFile = ".registry.json"

// record is what ASG remembers about a skill beyond its SKILL.md: where it
// came from, when, and whether and for which agents it is switched on.
// Built-in and project skills can have a record too (to disable them).
type record struct {
	Source      string    `json:"source,omitempty"`
	Version     string    `json:"version,omitempty"`
	InstalledAt time.Time `json:"installed_at,omitzero"`
	UpdatedAt   time.Time `json:"updated_at,omitzero"`
	Disabled    bool      `json:"disabled,omitempty"`
	Agents      []string  `json:"agents,omitempty"`
}

type registry struct {
	Skills map[string]*record `json:"skills"`
}

func (m *Manager) registryPath() string { return filepath.Join(m.InstallDir(), registryFile) }

// loadRegistry reads the registry; a missing or unreadable file is empty.
func (m *Manager) loadRegistry() *registry {
	r := &registry{Skills: map[string]*record{}}
	data, err := os.ReadFile(m.registryPath())
	if err != nil {
		return r
	}
	if json.Unmarshal(data, r) != nil || r.Skills == nil {
		r.Skills = map[string]*record{}
	}
	return r
}

func (m *Manager) saveRegistry(r *registry) error {
	if err := os.MkdirAll(m.InstallDir(), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.registryPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, m.registryPath())
}

// editRecord changes the record of name under the manager's lock.
func (m *Manager) editRecord(name string, fn func(*record)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.loadRegistry()
	rec := r.Skills[name]
	if rec == nil {
		rec = &record{}
		r.Skills[name] = rec
	}
	fn(rec)
	return m.saveRegistry(r)
}

// SetEnabled switches a skill on or off. A disabled skill stays installed
// but is hidden from the model, the slash menu and its script tools.
func (m *Manager) SetEnabled(name string, on bool) error {
	if m.Get(name) == nil {
		return fmt.Errorf("skill %q not found", name)
	}
	return m.editRecord(name, func(r *record) { r.Disabled = !on })
}

// SetAgents limits a skill to the given agents (modes such as "plan",
// domains such as "cyber", or "domain/flavor"). No agents means every
// agent may use it. Callers validate the names; see agent.App.AssignSkill.
func (m *Manager) SetAgents(name string, agents []string) error {
	if m.Get(name) == nil {
		return fmt.Errorf("skill %q not found", name)
	}
	var clean []string
	for _, a := range agents {
		a = strings.ToLower(strings.TrimSpace(a))
		if a != "" && a != "all" && !slices.Contains(clean, a) {
			clean = append(clean, a)
		}
	}
	return m.editRecord(name, func(r *record) { r.Agents = clean })
}

// ErrConflict is returned when an import would replace a different skill
// of the same name, or downgrade one.
var ErrConflict = errors.New("skill conflict")

// compareVersions compares dotted versions such as "1.2.10" and "v1.3";
// numeric parts compare as numbers, others as text.
func compareVersions(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(strings.TrimSpace(a), "v"), ".")
	pb := strings.Split(strings.TrimPrefix(strings.TrimSpace(b), "v"), ".")
	for i := range max(len(pa), len(pb)) {
		x, y := "0", "0"
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		nx, ex := strconv.Atoi(x)
		ny, ey := strconv.Atoi(y)
		switch {
		case ex == nil && ey == nil:
			if nx != ny {
				if nx < ny {
					return -1
				}
				return 1
			}
		case x != y:
			return strings.Compare(x, y)
		}
	}
	return 0
}
