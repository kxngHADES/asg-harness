package artifacts

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// SchemaVersion is the artifact schema version this build writes. The rules
// for changing it are in docs/artifacts.md ("Schema evolution").
const (
	SchemaVersion      = "1.2"
	SchemaMajor        = 1
	SchemaMinor        = 2
	MaxTitleChars      = 200
	MaxSummaryChars    = 2000
	DefaultDisplay     = DisplayInline
	DefaultCreatedBy   = "assistant"
	idPrefix           = "art_"
	defaultContentMax  = 256 << 10 // 256 KiB of inline content
	defaultMetadataMax = 16 << 10  // 16 KiB of metadata
	defaultRefMax      = 100 << 20 // 100 MiB referenced object
	defaultResultMax   = 32 << 10  // 32 KiB of content returned to the model
)

// Display hints. They tell a renderer where to show an artifact; they never
// change what the artifact is.
const (
	DisplayInline     = "inline"
	DisplaySidepanel  = "sidepanel"
	DisplayAttachment = "attachment"
	// DisplayInteractive asks for the renderer's interactive inline view
	// (schema 1.2). Clients without one show a normal inline preview.
	DisplayInteractive = "interactive"
)

// Encodings say how Content is carried in the envelope.
const (
	EncodingText = "utf-8" // content is a JSON string
	EncodingJSON = "json"  // content is a JSON object or array
	EncodingRef  = "ref"   // content is absent; content_ref points at the bytes
)

// Artifact is the canonical, versioned artifact envelope shared by the tool
// layer, storage, message references and renderers.
type Artifact struct {
	SchemaVersion string `json:"schema_version"`
	ID            string `json:"id"`
	// Association and ownership. UserID and WorkspaceID were added in 1.1.
	UserID         string `json:"user_id,omitempty"`
	WorkspaceID    string `json:"workspace_id,omitempty"`
	ConversationID string `json:"conversation_id"`
	Turn           int    `json:"turn"`
	CreatedBy      string `json:"created_by"`
	Revision       int    `json:"revision"`
	// IdempotencyKey (1.1) makes a retried artifact.create return the
	// artifact the first call made instead of a duplicate.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	// What it is.
	Type     string `json:"type"`
	Format   string `json:"format"`
	Title    string `json:"title"`
	Summary  string `json:"summary,omitempty"`
	Display  string `json:"display"`
	Encoding string `json:"encoding"`
	// Exactly one of Content and ContentRef is set.
	Content    json.RawMessage `json:"content,omitempty"`
	ContentRef *ContentRef     `json:"content_ref,omitempty"`
	Metadata   json.RawMessage `json:"metadata,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
	// DeletedAt (1.1) marks a soft-deleted artifact: its id still resolves
	// so conversation history stays consistent, but it can't be changed.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// ContentRef points at content held outside the envelope: binary media and
// anything too large to pass through a tool call.
type ContentRef struct {
	URI       string `json:"uri"`
	MediaType string `json:"media_type"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
}

// Limits bounds artifact payloads. Zero fields take the defaults.
type Limits struct {
	MaxContentBytes   int   // inline content, as encoded JSON
	MaxMetadataBytes  int   // metadata object, as encoded JSON
	MaxReferenceBytes int64 // size_bytes declared by a content_ref
	MaxResultBytes    int   // content artifact.get returns inline to the model
}

// DefaultLimits returns the built-in payload limits.
func DefaultLimits() Limits {
	return Limits{MaxContentBytes: defaultContentMax, MaxMetadataBytes: defaultMetadataMax, MaxReferenceBytes: defaultRefMax, MaxResultBytes: defaultResultMax}
}

func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	if l.MaxContentBytes <= 0 {
		l.MaxContentBytes = d.MaxContentBytes
	}
	if l.MaxMetadataBytes <= 0 {
		l.MaxMetadataBytes = d.MaxMetadataBytes
	}
	if l.MaxReferenceBytes <= 0 {
		l.MaxReferenceBytes = d.MaxReferenceBytes
	}
	if l.MaxResultBytes <= 0 {
		l.MaxResultBytes = d.MaxResultBytes
	}
	return l
}

// Error codes returned by validation and the artifact tools.
const (
	CodeInvalidRequest     = "invalid_request"
	CodeMissingField       = "missing_field"
	CodeUnknownType        = "unknown_type"
	CodeUnsupportedFormat  = "unsupported_format"
	CodeUnsupportedVersion = "unsupported_schema_version"
	CodeInvalidContent     = "invalid_content"
	CodeInvalidReference   = "invalid_reference"
	CodeInvalidDisplay     = "invalid_display"
	CodePayloadTooLarge    = "payload_too_large"
	CodeNotFound           = "not_found"
	CodeDeleted            = "deleted"
	CodeConflict           = "conflict"
	CodeStorage            = "storage_error"
)

// Error is a validation or tool error with a stable machine-readable code.
type Error struct {
	Code    string `json:"code"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	if e.Field != "" {
		return e.Field + ": " + e.Message
	}
	return e.Message
}

func errf(code, field, format string, a ...any) *Error {
	return &Error{Code: code, Field: field, Message: fmt.Sprintf(format, a...)}
}

// formatSpec describes one supported type/format pair.
type formatSpec struct {
	encoding string               // EncodingText or EncodingJSON for inline content
	refOnly  bool                 // content must be a content_ref
	media    []string             // allowed content_ref media type prefixes (empty: any)
	check    func(c []byte) error // validates inline content (already decoded for text)
}

// registry maps type → format → spec. It is the single source of truth for
// which type/format pairs exist.
var registry = map[string]map[string]formatSpec{
	"diagram": {
		"mermaid": {encoding: EncodingText, check: checkMermaid},
		"dot":     {encoding: EncodingText, check: checkDot},
		"svg":     {encoding: EncodingText, check: checkSVG, media: []string{"image/svg+xml"}},
	},
	"chart": {
		"vega-lite": {encoding: EncodingJSON, check: checkVegaLite},
	},
	"table": {
		"json":     {encoding: EncodingJSON, check: checkTableJSON},
		"csv":      {encoding: EncodingText, check: checkCSV, media: []string{"text/csv"}},
		"markdown": {encoding: EncodingText, check: checkMarkdownTable},
	},
	"document": {
		"markdown": {encoding: EncodingText, check: nonEmpty, media: []string{"text/markdown", "text/plain"}},
		"html":     {encoding: EncodingText, check: nonEmpty, media: []string{"text/html"}},
		"text":     {encoding: EncodingText, check: nonEmpty, media: []string{"text/"}},
	},
	"code": {
		"source": {encoding: EncodingText, check: nonEmpty, media: []string{"text/"}},
		"diff":   {encoding: EncodingText, check: checkDiff, media: []string{"text/x-diff", "text/x-patch", "text/plain"}},
	},
	"media": {
		"reference": {refOnly: true, media: []string{"image/", "audio/", "video/", "application/pdf"}},
	},
	"data": {
		"json": {encoding: EncodingJSON, media: []string{"application/json"}},
		"yaml": {encoding: EncodingText, check: checkYAML, media: []string{"application/yaml", "application/x-yaml", "text/yaml", "text/x-yaml", "text/plain"}},
	},
}

// Types lists the supported artifact types, sorted.
func Types() []string { return sortedKeys(registry) }

// Formats lists the formats supported for a type, sorted (nil if unknown).
func Formats(typ string) []string {
	if f, ok := registry[typ]; ok {
		return sortedKeys(f)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// CheckVersion accepts any 1.x schema version. A newer minor version is
// readable (its extra fields are ignored); a different major is refused.
func CheckVersion(v string) error {
	if v == "" {
		return errf(CodeMissingField, "schema_version", "schema_version is required (current: %s)", SchemaVersion)
	}
	maj, _, ok := strings.Cut(v, ".")
	n, err := strconv.Atoi(maj)
	if !ok || err != nil {
		return errf(CodeUnsupportedVersion, "schema_version", "schema_version %q is not MAJOR.MINOR (current: %s)", v, SchemaVersion)
	}
	if n != SchemaMajor {
		return errf(CodeUnsupportedVersion, "schema_version", "schema_version %q is not supported; this build reads %d.x (current: %s)", v, SchemaMajor, SchemaVersion)
	}
	return nil
}

// Decode parses a stored or transmitted artifact envelope and checks its
// schema version. It does not run full validation, so a renderer can still
// show the title of an artifact whose type it does not know.
func Decode(b []byte) (*Artifact, error) {
	var probe struct {
		SchemaVersion string `json:"schema_version"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return nil, errf(CodeInvalidRequest, "", "artifact is not valid JSON: %v", err)
	}
	if err := CheckVersion(probe.SchemaVersion); err != nil {
		return nil, err
	}
	var a Artifact
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, errf(CodeInvalidRequest, "", "artifact does not match schema %s: %v", SchemaVersion, err)
	}
	return &a, nil
}

var (
	idPattern     = regexp.MustCompile(`^art_[0-9a-f]{32}$`)
	sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Validate checks an artifact against the schema and the given limits.
// It fills Encoding when it is empty.
func Validate(a *Artifact, lim Limits) error {
	lim = lim.withDefaults()
	if err := CheckVersion(a.SchemaVersion); err != nil {
		return err
	}
	if !idPattern.MatchString(a.ID) {
		return errf(CodeInvalidRequest, "id", "id %q must look like art_ followed by 32 hex digits", a.ID)
	}
	if a.ConversationID == "" {
		return errf(CodeMissingField, "conversation_id", "conversation_id is required")
	}
	if a.Revision < 1 {
		return errf(CodeInvalidRequest, "revision", "revision must be 1 or more")
	}
	if strings.TrimSpace(a.Title) == "" {
		return errf(CodeMissingField, "title", "title is required")
	}
	if n := utf8.RuneCountInString(a.Title); n > MaxTitleChars {
		return errf(CodePayloadTooLarge, "title", "title is %d characters; the limit is %d", n, MaxTitleChars)
	}
	if n := utf8.RuneCountInString(a.Summary); n > MaxSummaryChars {
		return errf(CodePayloadTooLarge, "summary", "summary is %d characters; the limit is %d", n, MaxSummaryChars)
	}
	switch a.Display {
	case DisplayInline, DisplaySidepanel, DisplayAttachment, DisplayInteractive:
	default:
		return errf(CodeInvalidDisplay, "display", "display %q is not one of inline, sidepanel, attachment, interactive", a.Display)
	}
	if a.Type == "" {
		return errf(CodeMissingField, "type", "type is required; supported types: %s", strings.Join(Types(), ", "))
	}
	formats, ok := registry[a.Type]
	if !ok {
		return errf(CodeUnknownType, "type", "unknown artifact type %q; supported types: %s", a.Type, strings.Join(Types(), ", "))
	}
	if a.Format == "" {
		return errf(CodeMissingField, "format", "format is required for type %q; supported formats: %s", a.Type, strings.Join(Formats(a.Type), ", "))
	}
	spec, ok := formats[a.Format]
	if !ok {
		return errf(CodeUnsupportedFormat, "format", "format %q is not supported for type %q; supported formats: %s", a.Format, a.Type, strings.Join(Formats(a.Type), ", "))
	}
	if len(a.Metadata) > 0 && !isNull(a.Metadata) {
		if len(a.Metadata) > lim.MaxMetadataBytes {
			return errf(CodePayloadTooLarge, "metadata", "metadata is %d bytes; the limit is %d", len(a.Metadata), lim.MaxMetadataBytes)
		}
		var m map[string]any
		if err := json.Unmarshal(a.Metadata, &m); err != nil {
			return errf(CodeInvalidRequest, "metadata", "metadata must be a JSON object")
		}
	}
	hasContent := len(a.Content) > 0 && !isNull(a.Content)
	switch {
	case hasContent && a.ContentRef != nil:
		return errf(CodeInvalidRequest, "content", "give content or content_ref, not both")
	case a.ContentRef != nil:
		return validateRef(a, spec, lim)
	case spec.refOnly:
		return errf(CodeMissingField, "content_ref", "%s/%s artifacts carry their bytes in content_ref, not inline content", a.Type, a.Format)
	case !hasContent:
		return errf(CodeMissingField, "content", "content or content_ref is required")
	}
	if len(a.Content) > lim.MaxContentBytes {
		return errf(CodePayloadTooLarge, "content", "content is %d bytes; the inline limit is %d — store it and pass a content_ref instead", len(a.Content), lim.MaxContentBytes)
	}
	if a.Encoding == "" {
		a.Encoding = spec.encoding
	}
	if a.Encoding != spec.encoding {
		return errf(CodeInvalidRequest, "encoding", "%s/%s content uses encoding %q, not %q", a.Type, a.Format, spec.encoding, a.Encoding)
	}
	var payload []byte
	switch spec.encoding {
	case EncodingText:
		var s string
		if err := json.Unmarshal(a.Content, &s); err != nil {
			return errf(CodeInvalidContent, "content", "%s/%s content must be a string", a.Type, a.Format)
		}
		payload = []byte(s)
	case EncodingJSON:
		t := bytes.TrimSpace(a.Content)
		if len(t) == 0 || (t[0] != '{' && t[0] != '[') || !json.Valid(t) {
			return errf(CodeInvalidContent, "content", "%s/%s content must be a JSON object", a.Type, a.Format)
		}
		payload = t
	}
	if spec.check != nil {
		if err := spec.check(payload); err != nil {
			return errf(CodeInvalidContent, "content", "invalid %s/%s content: %v", a.Type, a.Format, err)
		}
	}
	return nil
}

func validateRef(a *Artifact, spec formatSpec, lim Limits) error {
	r := a.ContentRef
	if a.Encoding == "" {
		a.Encoding = EncodingRef
	}
	if a.Encoding != EncodingRef {
		return errf(CodeInvalidRequest, "encoding", "an artifact with content_ref uses encoding %q", EncodingRef)
	}
	u, err := url.Parse(r.URI)
	if r.URI == "" || err != nil {
		return errf(CodeInvalidReference, "content_ref.uri", "content_ref.uri must be a valid URI")
	}
	switch u.Scheme {
	case "asg", "file", "https":
	default:
		return errf(CodeInvalidReference, "content_ref.uri", "content_ref.uri scheme %q is not supported; use asg:, file: or https:", u.Scheme)
	}
	if r.MediaType == "" {
		return errf(CodeMissingField, "content_ref.media_type", "content_ref.media_type is required")
	}
	if len(spec.media) > 0 && !hasPrefixAny(strings.ToLower(r.MediaType), spec.media) {
		return errf(CodeInvalidReference, "content_ref.media_type", "media type %q is not allowed for %s/%s; allowed: %s", r.MediaType, a.Type, a.Format, strings.Join(spec.media, ", "))
	}
	if r.SizeBytes < 0 {
		return errf(CodeInvalidReference, "content_ref.size_bytes", "size_bytes cannot be negative")
	}
	if r.SizeBytes > lim.MaxReferenceBytes {
		return errf(CodePayloadTooLarge, "content_ref.size_bytes", "referenced content is %d bytes; the limit is %d", r.SizeBytes, lim.MaxReferenceBytes)
	}
	if r.SHA256 != "" && !sha256Pattern.MatchString(r.SHA256) {
		return errf(CodeInvalidReference, "content_ref.sha256", "sha256 must be 64 lowercase hex digits")
	}
	return nil
}

func hasPrefixAny(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func isNull(b json.RawMessage) bool { return string(bytes.TrimSpace(b)) == "null" }

// ---------- per-format content checks ----------

func nonEmpty(b []byte) error {
	if len(bytes.TrimSpace(b)) == 0 {
		return fmt.Errorf("content is empty")
	}
	return nil
}

var mermaidKinds = map[string]bool{
	"flowchart": true, "graph": true, "sequenceDiagram": true, "classDiagram": true,
	"stateDiagram": true, "stateDiagram-v2": true, "erDiagram": true, "journey": true,
	"gantt": true, "pie": true, "quadrantChart": true, "requirementDiagram": true,
	"gitGraph": true, "C4Context": true, "C4Container": true, "C4Component": true,
	"C4Dynamic": true, "C4Deployment": true, "mindmap": true, "timeline": true,
	"zenuml": true, "sankey-beta": true, "xychart-beta": true, "block-beta": true,
	"packet-beta": true, "kanban": true, "architecture-beta": true, "radar-beta": true,
}

func checkMermaid(b []byte) error {
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	inFront := false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if i == 0 && t == "---" { // YAML front matter
			inFront = true
			continue
		}
		if inFront {
			inFront = t != "---"
			continue
		}
		if t == "" || strings.HasPrefix(t, "%%") {
			continue
		}
		kind := strings.Fields(t)[0]
		if mermaidKinds[kind] {
			return nil
		}
		return fmt.Errorf("first statement %q is not a Mermaid diagram type", kind)
	}
	return fmt.Errorf("no Mermaid diagram found")
}

var dotStart = regexp.MustCompile(`(?is)^\s*(strict\s+)?(di)?graph\b`)

func checkDot(b []byte) error {
	if !dotStart.Match(b) {
		return fmt.Errorf("must start with graph or digraph")
	}
	return nil
}

var svgUnsafe = regexp.MustCompile(`(?i)<script|javascript:|\son[a-z]+\s*=`)

func checkSVG(b []byte) error {
	if !bytes.Contains(bytes.ToLower(b), []byte("<svg")) {
		return fmt.Errorf("no <svg> element")
	}
	if svgUnsafe.Match(b) {
		return fmt.Errorf("scripts and event handlers are not allowed in SVG")
	}
	return nil
}

func checkVegaLite(b []byte) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("spec must be a JSON object")
	}
	for _, k := range []string{"mark", "layer", "concat", "hconcat", "vconcat", "facet", "repeat"} {
		if _, ok := m[k]; ok {
			return nil
		}
	}
	return fmt.Errorf("spec needs one of mark, layer, concat, hconcat, vconcat, facet or repeat")
}

func checkTableJSON(b []byte) error {
	var t struct {
		Columns []json.RawMessage   `json:"columns"`
		Rows    [][]json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(b, &t); err != nil {
		return fmt.Errorf(`want {"columns": [...], "rows": [[...], ...]}`)
	}
	if len(t.Columns) == 0 {
		return fmt.Errorf("columns must not be empty")
	}
	for i, c := range t.Columns {
		var name string
		var obj struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(c, &name) == nil && name != "" {
			continue
		}
		if json.Unmarshal(c, &obj) == nil && obj.Name != "" {
			continue
		}
		return fmt.Errorf("column %d must be a name or an object with a name", i)
	}
	for i, r := range t.Rows {
		if len(r) != len(t.Columns) {
			return fmt.Errorf("row %d has %d cells; want %d", i, len(r), len(t.Columns))
		}
	}
	return nil
}

func checkCSV(b []byte) error {
	recs, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		return err
	}
	if len(recs) == 0 {
		return fmt.Errorf("no rows")
	}
	return nil
}

var mdTableSep = regexp.MustCompile(`(?m)^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)*\|?\s*$`)

func checkMarkdownTable(b []byte) error {
	if !mdTableSep.Match(b) || !bytes.Contains(b, []byte("|")) {
		return fmt.Errorf("no Markdown table (header row and |---| separator)")
	}
	return nil
}

func checkDiff(b []byte) error {
	s := string(b)
	if strings.HasPrefix(s, "@@") || strings.Contains(s, "\n@@") {
		return nil
	}
	return fmt.Errorf("not a unified diff (no @@ hunk header)")
}
