package artifacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/user"
	"sort"
	"strings"
	"sync"
	"time"
)

// Scope is who is asking: an artifact is visible only to the scope that
// created it (same user, workspace and conversation).
type Scope struct {
	User         string
	Workspace    string
	Conversation string
}

// CurrentUser names the local OS user, for Scope.User.
func CurrentUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	for _, k := range []string{"USER", "USERNAME"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return "local"
}

func (sc Scope) owns(a *Artifact) bool {
	return sc.Conversation != "" && a.ConversationID == sc.Conversation && a.UserID == sc.User && a.WorkspaceID == sc.Workspace
}

// Retention says how long artifacts are kept. Zero values keep the defaults.
type Retention struct {
	// DeletedDays is how long a soft-deleted artifact keeps its content
	// before it is purged (default 30; negative purges at once).
	DeletedDays int
	// Days purges any artifact not updated for this many days (0 = never).
	Days int
}

const defaultDeletedDays = 30

// Store holds artifacts in memory (NewStore) or on disk (OpenStore). It keeps
// an in-memory index of envelopes without content; content is read from the
// backend on demand.
type Store struct {
	mu      sync.RWMutex
	index   map[string]Artifact // content stripped
	backend Backend
	// Limits returns the payload limits to enforce; it is read on every call
	// so configuration changes apply at once. Nil uses DefaultLimits.
	Limits func() Limits
	// Retention returns the retention rules Purge applies.
	Retention func() Retention
	now       func() time.Time
}

// NewStore returns a store that keeps artifacts in memory only.
func NewStore() *Store { return newStore(newMemBackend()) }

// OpenStore opens (or lazily creates) an on-disk store in dir, loads its
// index and removes orphaned files left by interrupted writes.
func OpenStore(dir string) (*Store, error) {
	return OpenBackend(newFileBackend(dir), time.Hour)
}

// OpenBackend opens a store over any backend. Directories without committed
// metadata that are older than grace are treated as failed writes and removed.
func OpenBackend(b Backend, grace time.Duration) (*Store, error) {
	s := newStore(b)
	if _, err := b.Cleanup(grace); err != nil {
		return nil, err
	}
	all, err := b.Load()
	if err != nil {
		return nil, err
	}
	for _, a := range all {
		s.index[a.ID] = a
	}
	return s, nil
}

func newStore(b Backend) *Store {
	return &Store{index: map[string]Artifact{}, backend: b, now: func() time.Time { return time.Now().UTC() }}
}

func (s *Store) limits() Limits {
	if s.Limits == nil {
		return DefaultLimits()
	}
	return s.Limits().withDefaults()
}

func (s *Store) retention() Retention {
	r := Retention{}
	if s.Retention != nil {
		r = s.Retention()
	}
	if r.DeletedDays == 0 {
		r.DeletedDays = defaultDeletedDays
	}
	return r
}

func storageErr(op string, err error) error {
	return errf(CodeStorage, "", "could not %s the artifact; nothing was changed: %v", op, err)
}

// lookup finds an artifact the scope may see. The caller holds s.mu.
func (s *Store) lookup(sc Scope, id string) (Artifact, error) {
	a, ok := s.index[id]
	if !ok || !sc.owns(&a) {
		return Artifact{}, notFound(id)
	}
	return a, nil
}

func notFound(id string) error {
	return errf(CodeNotFound, "id", "artifact %q not found in this conversation", id)
}

func deletedErr(a Artifact) error {
	return errf(CodeDeleted, "id", "artifact %q was deleted at %s", a.ID, a.DeletedAt.Format(time.RFC3339))
}

// Input is a request to create or change an artifact.
type Input struct {
	ID             string          `json:"id"`
	SchemaVersion  string          `json:"schema_version"`
	Type           string          `json:"type"`
	Format         string          `json:"format"`
	Title          string          `json:"title"`
	Summary        *string         `json:"summary"`
	Display        string          `json:"display"`
	Content        json.RawMessage `json:"content"`
	ContentRef     *ContentRef     `json:"content_ref"`
	Metadata       json.RawMessage `json:"metadata"`
	IdempotencyKey string          `json:"idempotency_key"`
	// Update only.
	Mode             string `json:"mode"`              // "merge" (default) or "replace"
	ExpectedRevision int    `json:"expected_revision"` // 0 skips the check
}

// commit validates a, imports any local file it references, and saves it.
// On any failure nothing is stored and the index is unchanged. The caller
// holds s.mu for writing.
func (s *Store) commit(a *Artifact, lim Limits) error {
	if err := Validate(a, lim); err != nil {
		return err
	}
	var imported *ContentRef
	if a.ContentRef != nil {
		ref, err := s.backend.ImportBlob(a.ID, *a.ContentRef, lim.MaxReferenceBytes)
		if err != nil {
			var e *Error
			if errors.As(err, &e) {
				return e
			}
			return storageErr("store the content of", err)
		}
		if ref != *a.ContentRef {
			imported = &ref
		}
		a.ContentRef = &ref
	}
	if err := s.backend.Save(*a); err != nil {
		if imported != nil {
			s.backend.DropBlob(*imported)
		}
		return storageErr("save", err)
	}
	meta := *a
	meta.Content = nil
	s.index[a.ID] = meta
	return nil
}

// Create makes a new artifact. A retry with the same idempotency key, or an
// identical create in the same turn, returns the existing artifact and
// created=false.
func (s *Store) Create(sc Scope, turn int, in Input) (a Artifact, created bool, err error) {
	if sc.Conversation == "" {
		return a, false, errf(CodeInvalidRequest, "", "no conversation scope")
	}
	key, err := newID()
	if err != nil {
		return a, false, storageErr("create", err)
	}
	now := s.now()
	a = Artifact{SchemaVersion: SchemaVersion, ID: key, UserID: sc.User, WorkspaceID: sc.Workspace, ConversationID: sc.Conversation,
		Turn: turn, CreatedBy: DefaultCreatedBy, Revision: 1, IdempotencyKey: strings.TrimSpace(in.IdempotencyKey),
		Type: strings.TrimSpace(in.Type), Format: strings.TrimSpace(in.Format), Title: strings.TrimSpace(in.Title), Display: in.Display,
		Content: clone(in.Content), ContentRef: in.ContentRef, Metadata: clone(in.Metadata), CreatedAt: now, UpdatedAt: now}
	if in.Summary != nil {
		a.Summary = *in.Summary
	}
	if a.Display == "" {
		a.Display = DefaultDisplay
	}
	if isNull(a.Content) {
		a.Content = nil
	}
	lim := s.limits()
	if err := Validate(&a, lim); err != nil {
		return Artifact{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if prev, ok := s.duplicate(sc, &a); ok {
		if a.IdempotencyKey != "" && !s.sameRequest(&prev, &a) {
			return Artifact{}, false, errf(CodeConflict, "idempotency_key", "idempotency key %q was already used for artifact %s with different content", a.IdempotencyKey, prev.ID)
		}
		return prev, false, nil
	}
	if err := s.commit(&a, lim); err != nil {
		return Artifact{}, false, err
	}
	return a, true, nil
}

// duplicate finds an earlier create this one repeats. The caller holds s.mu.
func (s *Store) duplicate(sc Scope, a *Artifact) (Artifact, bool) {
	for _, p := range s.index {
		if !sc.owns(&p) || p.DeletedAt != nil {
			continue
		}
		if a.IdempotencyKey != "" {
			if p.IdempotencyKey == a.IdempotencyKey {
				return p, true
			}
			continue
		}
		if p.Turn == a.Turn && p.Revision == 1 && s.sameRequest(&p, a) {
			return p, true
		}
	}
	return Artifact{}, false
}

func (s *Store) sameRequest(p, a *Artifact) bool {
	if p.Type != a.Type || p.Format != a.Format || p.Title != a.Title || (p.ContentRef != nil) != (a.ContentRef != nil) {
		return false
	}
	if a.ContentRef != nil {
		// A local file is rewritten to an asg: ref when it is imported.
		return p.ContentRef.URI == a.ContentRef.URI ||
			strings.HasPrefix(p.ContentRef.URI, "asg:") && (a.ContentRef.SHA256 == "" || a.ContentRef.SHA256 == p.ContentRef.SHA256)
	}
	c, err := s.backend.Content(p.ID)
	return err == nil && jsonEqual(c, a.Content)
}

func sameRef(a, b *ContentRef) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return bytes.Equal(a, b)
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return bytes.Equal(xb, yb)
}

// Update changes an artifact. Mode "merge" changes only the fields given;
// "replace" sets the whole payload (type, format, title and content or
// content_ref are required, everything else resets). An update that changes
// nothing returns changed=false and keeps the revision.
func (s *Store) Update(sc Scope, turn int, in Input) (a Artifact, changed bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.lookup(sc, in.ID)
	if err != nil {
		return a, false, err
	}
	if cur.DeletedAt != nil {
		return a, false, deletedErr(cur)
	}
	if in.ExpectedRevision != 0 && in.ExpectedRevision != cur.Revision {
		return a, false, errf(CodeConflict, "expected_revision", "artifact %s is at revision %d, not %d; get it again and retry", cur.ID, cur.Revision, in.ExpectedRevision)
	}
	if cur.ContentRef == nil {
		if cur.Content, err = s.backend.Content(cur.ID); err != nil {
			return a, false, storageErr("read", err)
		}
	}
	a = cur
	hasContent := len(in.Content) > 0 && !isNull(in.Content)
	switch in.Mode {
	case "", "merge":
		if in.Type != "" {
			a.Type = strings.TrimSpace(in.Type)
		}
		if in.Format != "" {
			a.Format = strings.TrimSpace(in.Format)
		}
		if in.Title != "" {
			a.Title = strings.TrimSpace(in.Title)
		}
		if in.Summary != nil {
			a.Summary = *in.Summary
		}
		if in.Display != "" {
			a.Display = in.Display
		}
		if len(in.Metadata) > 0 {
			a.Metadata = clone(in.Metadata)
		}
	case "replace":
		if in.Type == "" || in.Format == "" || in.Title == "" || (!hasContent && in.ContentRef == nil) {
			return Artifact{}, false, errf(CodeMissingField, "", "mode replace needs type, format, title and content or content_ref")
		}
		a.Type, a.Format, a.Title = strings.TrimSpace(in.Type), strings.TrimSpace(in.Format), strings.TrimSpace(in.Title)
		a.Summary, a.Display, a.Metadata = "", DefaultDisplay, clone(in.Metadata)
		if in.Summary != nil {
			a.Summary = *in.Summary
		}
		if in.Display != "" {
			a.Display = in.Display
		}
	default:
		return Artifact{}, false, errf(CodeInvalidRequest, "mode", "mode %q is not merge or replace", in.Mode)
	}
	if hasContent {
		a.Content, a.ContentRef = clone(in.Content), nil
	}
	if in.ContentRef != nil {
		a.Content, a.ContentRef = nil, in.ContentRef
	}
	a.Encoding = ""
	if unchanged(&cur, &a) {
		cur.Content = nil
		return cur, false, nil
	}
	a.SchemaVersion = SchemaVersion
	a.Revision++
	a.Turn = turn
	a.UpdatedAt = s.now()
	if err := s.commit(&a, s.limits()); err != nil {
		return Artifact{}, false, err
	}
	return a, true, nil
}

func unchanged(old, a *Artifact) bool {
	return old.Type == a.Type && old.Format == a.Format && old.Title == a.Title && old.Summary == a.Summary &&
		old.Display == a.Display && sameRef(old.ContentRef, a.ContentRef) && jsonEqual(old.Content, a.Content) &&
		(len(old.Metadata) == 0 && len(a.Metadata) == 0 || jsonEqual(old.Metadata, a.Metadata))
}

// Get returns an artifact with its content. Soft-deleted artifacts return
// their envelope (without content) and a CodeDeleted error.
func (s *Store) Get(sc Scope, id string) (Artifact, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, err := s.lookup(sc, id)
	if err != nil {
		return a, err
	}
	if a.DeletedAt != nil {
		return a, deletedErr(a)
	}
	if a.ContentRef == nil {
		if a.Content, err = s.backend.Content(id); err != nil {
			return Artifact{}, storageErr("read", err)
		}
	}
	return a, nil
}

// Filter narrows List.
type Filter struct {
	Turn           int
	Type           string
	IncludeDeleted bool
}

// List returns the scope's artifacts, oldest first, without content.
func (s *Store) List(sc Scope, f Filter) []Artifact {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Artifact
	for _, a := range s.index {
		if sc.owns(&a) && (f.Turn == 0 || a.Turn == f.Turn) && (f.Type == "" || a.Type == f.Type) && (f.IncludeDeleted || a.DeletedAt == nil) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Delete soft-deletes an artifact: it stays resolvable (as deleted) so the
// conversation history stays consistent, and is purged after the retention
// period. Deleting it again returns deleted=false.
func (s *Store) Delete(sc Scope, id string) (a Artifact, deleted bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err = s.lookup(sc, id)
	if err != nil {
		return a, false, err
	}
	if a.DeletedAt != nil {
		return a, false, nil
	}
	if a.CreatedBy != DefaultCreatedBy && a.CreatedBy != "" {
		return Artifact{}, false, errf(CodeInvalidRequest, "id", "artifact %s was created by %s and can only be deleted by them", a.ID, a.CreatedBy)
	}
	full := a
	if full.ContentRef == nil {
		if full.Content, err = s.backend.Content(id); err != nil {
			return Artifact{}, false, storageErr("read", err)
		}
	}
	t := s.now()
	full.DeletedAt = &t
	if err := s.backend.Save(full); err != nil {
		return Artifact{}, false, storageErr("delete", err)
	}
	full.Content = nil
	s.index[id] = full
	return full, true, nil
}

// DeleteConversation removes every artifact of a conversation at once, for
// a host deleting the conversation itself.
func (s *Store) DeleteConversation(conversation string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, a := range s.index {
		if a.ConversationID != conversation {
			continue
		}
		if err := s.backend.Remove(id); err != nil {
			return n, storageErr("remove", err)
		}
		delete(s.index, id)
		n++
	}
	return n, nil
}

// Purge applies the retention rules: it removes soft-deleted artifacts past
// their grace period and, when Retention.Days is set, artifacts not updated
// for that long. It also clears orphaned files.
func (s *Store) Purge() (int, error) {
	r := s.retention()
	now := s.now()
	s.mu.Lock()
	n := 0
	for id, a := range s.index {
		expired := a.DeletedAt != nil && (r.DeletedDays < 0 || now.Sub(*a.DeletedAt) >= time.Duration(r.DeletedDays)*24*time.Hour)
		if r.Days > 0 && now.Sub(a.UpdatedAt) >= time.Duration(r.Days)*24*time.Hour {
			expired = true
		}
		if !expired {
			continue
		}
		if err := s.backend.Remove(id); err != nil {
			s.mu.Unlock()
			return n, storageErr("purge", err)
		}
		delete(s.index, id)
		n++
	}
	s.mu.Unlock()
	m, err := s.backend.Cleanup(time.Hour)
	return n + m, err
}

// ExportFile is a file artifact.export wrote.
type ExportFile struct {
	Path      string `json:"path"`
	MediaType string `json:"media_type"`
	SizeBytes int64  `json:"size_bytes"`
}

// ExportFormats lists the formats artifact.export accepts for every
// artifact; ExportTargets adds the conversions a type/format supports.
var ExportFormats = []string{"json", "native"}

// Export writes an artifact to a file: "json" is the full envelope, "native"
// the content in its own format (e.g. .mmd, .csv, .diff, or the stored blob),
// and any other format one of the conversions ExportTargets lists (csv, yaml,
// patch, …). Files get safe names and go to the store's export directory.
func (s *Store) Export(sc Scope, id, format string) (Artifact, ExportFile, error) {
	a, err := s.Get(sc, id)
	if err != nil {
		return Artifact{}, ExportFile{}, err
	}
	var data []byte
	var name, mt string
	switch strings.ToLower(format) {
	case "json":
		data, _ = json.MarshalIndent(a, "", "  ")
		name, mt = safeName(a.Title)+".artifact.json", "application/json"
	case "native":
		if data, name, mt, err = s.native(&a); err != nil {
			return Artifact{}, ExportFile{}, err
		}
	default:
		native, _, _, err := s.native(&a)
		if err != nil {
			return Artifact{}, ExportFile{}, err
		}
		var ext string
		if data, ext, mt, err = Convert(a.Type, a.Format, strings.ToLower(format), native); err != nil {
			return Artifact{}, ExportFile{}, err
		}
		name = safeName(a.Title) + ext
	}
	p, err := s.backend.WriteExport(a.ID, name, data)
	if err != nil {
		return Artifact{}, ExportFile{}, storageErr("export", err)
	}
	a.Content = nil
	return a, ExportFile{Path: p, MediaType: mt, SizeBytes: int64(len(data))}, nil
}

var nativeExt = map[string][2]string{
	"diagram/mermaid":   {".mmd", "text/vnd.mermaid"},
	"diagram/dot":       {".dot", "text/vnd.graphviz"},
	"diagram/svg":       {".svg", "image/svg+xml"},
	"chart/vega-lite":   {".vl.json", "application/json"},
	"table/json":        {".json", "application/json"},
	"table/csv":         {".csv", "text/csv"},
	"table/markdown":    {".md", "text/markdown"},
	"document/markdown": {".md", "text/markdown"},
	"document/html":     {".html", "text/html"},
	"document/text":     {".txt", "text/plain"},
	"code/source":       {".txt", "text/plain"},
	"code/diff":         {".diff", "text/x-diff"},
	"data/json":         {".json", "application/json"},
	"data/yaml":         {".yaml", "application/yaml"},
}

var langExt = map[string]string{
	"go": ".go", "python": ".py", "py": ".py", "javascript": ".js", "js": ".js", "typescript": ".ts", "ts": ".ts",
	"rust": ".rs", "java": ".java", "c": ".c", "cpp": ".cpp", "c++": ".cpp", "csharp": ".cs", "c#": ".cs",
	"ruby": ".rb", "php": ".php", "shell": ".sh", "bash": ".sh", "sh": ".sh", "powershell": ".ps1",
	"sql": ".sql", "html": ".html", "css": ".css", "json": ".json", "yaml": ".yaml", "toml": ".toml",
	"kotlin": ".kt", "swift": ".swift", "lua": ".lua",
}

func (s *Store) native(a *Artifact) (data []byte, name, mediaType string, err error) {
	if a.ContentRef != nil {
		p, perr := s.backend.BlobPath(*a.ContentRef)
		if perr != nil {
			return nil, "", "", errf(CodeUnsupportedFormat, "format", "artifact %s points at %s, which is not held in artifact storage; open that URI directly or export as json", a.ID, a.ContentRef.URI)
		}
		if data, err = os.ReadFile(p); err != nil {
			return nil, "", "", storageErr("read", err)
		}
		_, base, _ := parseBlobURI(a.ContentRef.URI)
		if _, rest, ok := strings.Cut(base, "-"); ok {
			base = rest
		}
		return data, base, a.ContentRef.MediaType, nil
	}
	ext, ok := nativeExt[a.Type+"/"+a.Format]
	if !ok {
		return nil, "", "", errf(CodeUnsupportedFormat, "format", "no native export for %s/%s; export as json", a.Type, a.Format)
	}
	if a.Encoding == EncodingJSON {
		var buf bytes.Buffer // indent as-is, so long numbers keep their digits
		if json.Indent(&buf, a.Content, "", "  ") != nil {
			buf.Reset()
			buf.Write(a.Content)
		}
		data = buf.Bytes()
	} else {
		var str string
		if err := json.Unmarshal(a.Content, &str); err != nil {
			return nil, "", "", storageErr("read", err)
		}
		data = []byte(str)
	}
	e := ext[0]
	if a.Type == "api" && a.Format == "openapi" && strings.HasPrefix(strings.TrimSpace(string(data)), "{") {
		e = ".json"
	}
	if a.Type == "code" && a.Format == "source" {
		var m struct {
			Language string `json:"language"`
		}
		_ = json.Unmarshal(a.Metadata, &m)
		if le, ok := langExt[strings.ToLower(m.Language)]; ok {
			e = le
		}
	}
	return data, safeName(a.Title) + e, ext[1], nil
}

// Summary is what tools return instead of full content.
type Summary struct {
	ID           string      `json:"id"`
	Type         string      `json:"type"`
	Format       string      `json:"format"`
	Title        string      `json:"title"`
	Summary      string      `json:"summary,omitempty"`
	Display      string      `json:"display"`
	Encoding     string      `json:"encoding"`
	Revision     int         `json:"revision"`
	Turn         int         `json:"turn"`
	ContentBytes int         `json:"content_bytes,omitempty"`
	ContentRef   *ContentRef `json:"content_ref,omitempty"`
	CreatedAt    time.Time   `json:"created_at"`
	UpdatedAt    time.Time   `json:"updated_at"`
	DeletedAt    *time.Time  `json:"deleted_at,omitempty"`
}

// Summarize drops the payload from an artifact. size is the stored content
// size when known (0 otherwise).
func Summarize(a Artifact, size int) Summary {
	if size == 0 {
		size = len(a.Content)
	}
	return Summary{ID: a.ID, Type: a.Type, Format: a.Format, Title: a.Title, Summary: a.Summary, Display: a.Display,
		Encoding: a.Encoding, Revision: a.Revision, Turn: a.Turn, ContentBytes: size, ContentRef: a.ContentRef,
		CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt, DeletedAt: a.DeletedAt}
}

func (s *Store) contentSize(a Artifact) int {
	if a.ContentRef != nil {
		return 0
	}
	if len(a.Content) > 0 {
		return len(a.Content)
	}
	c, _ := s.backend.Content(a.ID)
	return len(c)
}
