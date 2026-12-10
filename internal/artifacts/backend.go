package artifacts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Backend persists artifacts. Metadata (the envelope without content) and
// content are stored separately so listing never loads payloads.
//
// Save must be atomic per artifact: after a failed Save the previous version
// (or nothing, for a new artifact) is what Load and Content return.
type Backend interface {
	// Load returns every stored envelope with Content stripped.
	Load() ([]Artifact, error)
	// Save stores the full envelope, replacing any previous version.
	Save(a Artifact) error
	// Content returns the inline content of a stored artifact (nil if it
	// uses content_ref).
	Content(id string) (json.RawMessage, error)
	// Remove deletes an artifact and everything stored for it.
	Remove(id string) error
	// ImportBlob copies a local file into storage for artifact id and
	// returns a ref to the stored copy. Backends without blob storage
	// return the ref unchanged.
	ImportBlob(id string, ref ContentRef, maxBytes int64) (ContentRef, error)
	// DropBlob removes a blob ImportBlob stored, after a failed Save.
	DropBlob(ref ContentRef)
	// BlobPath resolves an asg: ref to a local file path.
	BlobPath(ref ContentRef) (string, error)
	// WriteExport writes an exported file and returns its path.
	WriteExport(id, name string, data []byte) (string, error)
	// Cleanup removes orphaned files: partial writes, unreferenced content
	// and blobs, and directories without metadata older than grace.
	Cleanup(grace time.Duration) (removed int, err error)
}

// ---------- in memory ----------

type memBackend struct {
	mu   sync.Mutex
	recs map[string]Artifact
	exp  string
}

func newMemBackend() *memBackend { return &memBackend{recs: map[string]Artifact{}} }

func (m *memBackend) Load() ([]Artifact, error) { return nil, nil }
func (m *memBackend) Save(a Artifact) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a.Content = clone(a.Content)
	m.recs[a.ID] = a
	return nil
}
func (m *memBackend) Content(id string) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.recs[id]
	if !ok {
		return nil, os.ErrNotExist
	}
	return clone(a.Content), nil
}
func (m *memBackend) Remove(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.recs, id)
	return nil
}
func (m *memBackend) ImportBlob(_ string, ref ContentRef, _ int64) (ContentRef, error) {
	return ref, nil
}
func (m *memBackend) DropBlob(ContentRef) {}
func (m *memBackend) BlobPath(ref ContentRef) (string, error) {
	return "", fmt.Errorf("in-memory store holds no blob for %s", ref.URI)
}
func (m *memBackend) WriteExport(id, name string, data []byte) (string, error) {
	if m.exp == "" {
		d, err := os.MkdirTemp("", "asg-artifact-exports-")
		if err != nil {
			return "", err
		}
		m.exp = d
	}
	return writeExportFile(filepath.Join(m.exp, id), name, data)
}
func (m *memBackend) Cleanup(time.Duration) (int, error) { return 0, nil }

// ---------- on disk ----------
//
// Layout (see docs/artifacts.md):
//
//	<root>/<id>/meta.json            envelope without content, + content_file
//	<root>/<id>/content.<rev>.json   inline content of revision <rev>
//	<root>/<id>/blobs/<rev>-<name>   imported binary content
//	<root>/exports/<id>/<file>       files written by artifact.export
//
// A write stores the new content file first and then replaces meta.json with
// a rename, which is the commit point. Files no meta.json references are
// orphans and are removed by Cleanup.

type fileBackend struct {
	root string
	mu   sync.Mutex
}

type metaFile struct {
	Artifact
	ContentFile string `json:"content_file,omitempty"`
}

const exportsDir = "exports"

func newFileBackend(root string) *fileBackend { return &fileBackend{root: root} }

func (f *fileBackend) dir(id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", fmt.Errorf("bad artifact id %q", id)
	}
	return filepath.Join(f.root, id), nil
}

func (f *fileBackend) readMeta(id string) (*metaFile, error) {
	d, err := f.dir(id)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(d, "meta.json"))
	if err != nil {
		return nil, err
	}
	if _, err := Decode(b); err != nil {
		return nil, err
	}
	var m metaFile
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m.ID != id {
		return nil, fmt.Errorf("meta.json in %s names artifact %q", id, m.ID)
	}
	return &m, nil
}

func (f *fileBackend) Load() ([]Artifact, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ents, err := os.ReadDir(f.root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Artifact
	for _, e := range ents {
		if !e.IsDir() || !idPattern.MatchString(e.Name()) {
			continue
		}
		m, err := f.readMeta(e.Name())
		if err != nil {
			continue // unreadable or partial: left for Cleanup
		}
		a := m.Artifact
		a.Content = nil
		out = append(out, a)
	}
	return out, nil
}

func (f *fileBackend) Save(a Artifact) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, err := f.dir(a.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	old, _ := f.readMeta(a.ID)
	m := metaFile{Artifact: a}
	m.Content = nil
	if len(a.Content) > 0 {
		m.ContentFile = "content." + strconv.Itoa(a.Revision) + ".json"
		if old != nil && old.ContentFile == m.ContentFile {
			// Same revision rewritten (e.g. a soft delete): new name so
			// the committed version is never overwritten in place.
			m.ContentFile = "content." + strconv.Itoa(a.Revision) + "." + strconv.FormatInt(time.Now().UnixNano(), 36) + ".json"
		}
		if err := writeAtomic(filepath.Join(d, m.ContentFile), a.Content); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err == nil {
		err = writeAtomic(filepath.Join(d, "meta.json"), b)
	}
	if err != nil {
		if m.ContentFile != "" {
			_ = os.Remove(filepath.Join(d, m.ContentFile))
		}
		if old == nil {
			_ = os.RemoveAll(d)
		}
		return err
	}
	f.sweep(d, &m) // drop the previous content file and unused blobs
	return nil
}

func (f *fileBackend) Content(id string) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.readMeta(id)
	if err != nil {
		return nil, err
	}
	if m.ContentFile == "" {
		return nil, nil
	}
	return os.ReadFile(filepath.Join(f.root, id, m.ContentFile))
}

func (f *fileBackend) Remove(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, err := f.dir(id)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(d); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(f.root, exportsDir, id))
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func safeName(s string) string {
	s = strings.Trim(unsafeName.ReplaceAllString(s, "-"), "-.")
	if len(s) > 80 {
		s = s[:80]
	}
	if s == "" {
		s = "file"
	}
	return s
}

func (f *fileBackend) ImportBlob(id string, ref ContentRef, maxBytes int64) (ContentRef, error) {
	u, err := url.Parse(ref.URI)
	if err != nil || u.Scheme != "file" {
		return ref, nil // asg: refs are already stored; https: stays remote
	}
	src := fileURIPath(u)
	st, err := os.Stat(src)
	if err != nil {
		return ref, errf(CodeInvalidReference, "content_ref.uri", "cannot read %s: %v", src, err)
	}
	if st.IsDir() {
		return ref, errf(CodeInvalidReference, "content_ref.uri", "%s is a directory", src)
	}
	if st.Size() > maxBytes {
		return ref, errf(CodePayloadTooLarge, "content_ref.uri", "%s is %d bytes; the limit is %d", src, st.Size(), maxBytes)
	}
	d, err := f.dir(id)
	if err != nil {
		return ref, err
	}
	name := strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + safeName(filepath.Base(src))
	dst := filepath.Join(d, "blobs", name)
	ok := false
	defer func() {
		if !ok {
			dropUncommitted(d)
		}
	}()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return ref, err
	}
	in, err := os.Open(src)
	if err != nil {
		return ref, err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return ref, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return ref, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if ref.SHA256 != "" && ref.SHA256 != sum {
		_ = os.Remove(dst)
		return ref, errf(CodeInvalidReference, "content_ref.sha256", "sha256 of %s is %s, not %s", src, sum, ref.SHA256)
	}
	ok = true
	return ContentRef{URI: "asg://artifacts/" + id + "/blobs/" + name, MediaType: ref.MediaType, SizeBytes: n, SHA256: sum}, nil
}

func (f *fileBackend) DropBlob(ref ContentRef) {
	if p, err := f.BlobPath(ref); err == nil {
		_ = os.Remove(p)
		dropUncommitted(filepath.Dir(filepath.Dir(p)))
	}
}

// dropUncommitted removes an artifact directory that has no committed
// meta.json, i.e. one a failed create left behind.
func dropUncommitted(d string) {
	if _, err := os.Stat(filepath.Join(d, "meta.json")); errors.Is(err, os.ErrNotExist) {
		_ = os.RemoveAll(d)
	}
}

// BlobPath maps asg://artifacts/<id>/blobs/<name> to its file.
func (f *fileBackend) BlobPath(ref ContentRef) (string, error) {
	id, name, ok := parseBlobURI(ref.URI)
	if !ok {
		return "", fmt.Errorf("%s is not a stored blob", ref.URI)
	}
	d, err := f.dir(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "blobs", name), nil
}

func parseBlobURI(uri string) (id, name string, ok bool) {
	rest, ok := strings.CutPrefix(uri, "asg://artifacts/")
	if !ok {
		return "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 || parts[1] != "blobs" || parts[2] == "" || safeName(parts[2]) != parts[2] {
		return "", "", false
	}
	return parts[0], parts[2], true
}

func (f *fileBackend) WriteExport(id, name string, data []byte) (string, error) {
	if _, err := f.dir(id); err != nil {
		return "", err
	}
	return writeExportFile(filepath.Join(f.root, exportsDir, id), name, data)
}

func (f *fileBackend) Cleanup(grace time.Duration) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ents, err := os.ReadDir(f.root)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, e := range ents {
		if !e.IsDir() || !idPattern.MatchString(e.Name()) {
			continue
		}
		d := filepath.Join(f.root, e.Name())
		m, err := f.readMeta(e.Name())
		if err != nil {
			// No committed metadata: a create that never finished.
			if info, ierr := e.Info(); ierr == nil && time.Since(info.ModTime()) >= grace {
				if os.RemoveAll(d) == nil {
					removed++
				}
			}
			continue
		}
		removed += f.sweep(d, m)
	}
	// Exports of artifacts that no longer exist.
	exps, _ := os.ReadDir(filepath.Join(f.root, exportsDir))
	for _, e := range exps {
		if _, err := os.Stat(filepath.Join(f.root, e.Name(), "meta.json")); errors.Is(err, os.ErrNotExist) {
			if os.RemoveAll(filepath.Join(f.root, exportsDir, e.Name())) == nil {
				removed++
			}
		}
	}
	return removed, nil
}

// sweep removes files in an artifact directory that m does not reference.
func (f *fileBackend) sweep(d string, m *metaFile) int {
	keepBlob := ""
	if m.ContentRef != nil {
		if id, name, ok := parseBlobURI(m.ContentRef.URI); ok && id == m.ID {
			keepBlob = name
		}
	}
	removed := 0
	ents, _ := os.ReadDir(d)
	for _, e := range ents {
		n := e.Name()
		switch {
		case n == "meta.json" || n == m.ContentFile:
		case n == "blobs" && e.IsDir():
			blobs, _ := os.ReadDir(filepath.Join(d, n))
			for _, b := range blobs {
				if b.Name() != keepBlob && os.Remove(filepath.Join(d, n, b.Name())) == nil {
					removed++
				}
			}
		default:
			if os.RemoveAll(filepath.Join(d, n)) == nil {
				removed++
			}
		}
	}
	return removed
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func writeExportFile(dir, name string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, safeName(name))
	if err := writeAtomic(p, data); err != nil {
		return "", err
	}
	return p, nil
}

// fileURIPath turns a file: URI into a local path, including Windows forms
// such as file:///C:/x and file:C:/x.
func fileURIPath(u *url.URL) string {
	p := u.Path
	if p == "" {
		p = u.Opaque
	}
	if u.Host != "" && u.Host != "localhost" {
		p = "//" + u.Host + p // UNC share
	}
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}
