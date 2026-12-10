package artifacts

import (
	"encoding/json"
	"strings"
)

// Ref is a structured reference from a conversation message to an
// artifact: the assistant turn's tool call that created or changed it.
//
// Refs are not stored separately. They are derived from the artifact tool
// results already kept in the conversation history (RefsFromResult), so
// they survive saving, loading, exporting and syncing a conversation
// exactly as the history does, and old conversations need no migration.
type Ref struct {
	ID string `json:"id"`
	// Action is the tool result status: created, exists, updated or unchanged.
	Action string `json:"action"`
	// Revision is the artifact's revision right after the tool call.
	Revision int `json:"revision,omitempty"`
	// Turn is the user turn the artifact was produced in.
	Turn int `json:"turn,omitempty"`
	// ToolCallID ties the ref to the assistant message's tool call.
	ToolCallID string `json:"tool_call_id,omitempty"`
	// Envelope fields from the result, so a UI can say what was there when
	// the artifact itself is gone.
	Type    string `json:"type,omitempty"`
	Format  string `json:"format,omitempty"`
	Title   string `json:"title,omitempty"`
	Display string `json:"display,omitempty"`
}

// IsTool reports whether a tool name is one of the artifact tools. Names
// are matched with either separator (artifact.create or artifact_create),
// since some providers rewrite dots.
func IsTool(name string) bool {
	n := strings.ReplaceAll(name, "_", ".")
	return strings.HasPrefix(n, "artifact.")
}

// refActions are the result statuses that put an artifact in front of the
// user. Reads (get, list), exports and deletes don't.
var refActions = map[string]bool{"created": true, "exists": true, "updated": true, "unchanged": true}

// RefsFromResult returns the artifact references in one tool result. It
// returns nil for other tools, failed calls and results that are not
// artifact tool responses.
func RefsFromResult(tool, toolCallID, result string) []Ref {
	if !IsTool(tool) {
		return nil
	}
	var r struct {
		Status   string          `json:"status"`
		Artifact json.RawMessage `json:"artifact"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(result)), &r) != nil || !refActions[r.Status] || len(r.Artifact) == 0 {
		return nil
	}
	var s Summary
	if json.Unmarshal(r.Artifact, &s) != nil || !idPattern.MatchString(s.ID) {
		return nil
	}
	return []Ref{{ID: s.ID, Action: r.Status, Revision: s.Revision, Turn: s.Turn, ToolCallID: toolCallID,
		Type: s.Type, Format: s.Format, Title: s.Title, Display: s.Display}}
}
