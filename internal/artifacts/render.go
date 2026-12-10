package artifacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// RenderLimits bound what is handed to a renderer, on top of the storage
// Limits that were checked when the artifact was written.
type RenderLimits struct {
	// MaxTextBytes is the most source text sent to the UI (default 2 MiB).
	MaxTextBytes int
	// MaxMediaBytes is the largest media file previewed inline (default
	// 50 MiB); bigger files are offered as a download.
	MaxMediaBytes int64
}

// DefaultRenderLimits returns the limits used when none are given.
func DefaultRenderLimits() RenderLimits {
	return RenderLimits{MaxTextBytes: 2 << 20, MaxMediaBytes: 50 << 20}
}

func (l RenderLimits) withDefaults() RenderLimits {
	d := DefaultRenderLimits()
	if l.MaxTextBytes <= 0 {
		l.MaxTextBytes = d.MaxTextBytes
	}
	if l.MaxMediaBytes <= 0 {
		l.MaxMediaBytes = d.MaxMediaBytes
	}
	return l
}

// View states.
const (
	ViewOK       = "ok"       // validated; render it
	ViewRejected = "rejected" // failed validation; show Text as escaped source
	ViewMissing  = "missing"  // no such artifact in this scope
	ViewDeleted  = "deleted"  // soft-deleted; envelope fields are set
	ViewError    = "error"    // storage failure
)

// View is what a renderer receives: a validated, sanitised artifact, or a
// state saying why there is nothing to render. It never carries content
// that failed validation in a field a renderer would interpret; such
// content is only in Text, for display as escaped source.
type View struct {
	State   string `json:"state"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`

	SchemaVersion string          `json:"schema_version,omitempty"`
	ID            string          `json:"id"`
	Type          string          `json:"type,omitempty"`
	Format        string          `json:"format,omitempty"`
	Title         string          `json:"title,omitempty"`
	Summary       string          `json:"summary,omitempty"`
	Display       string          `json:"display,omitempty"`
	Encoding      string          `json:"encoding,omitempty"`
	Revision      int             `json:"revision,omitempty"`
	Turn          int             `json:"turn,omitempty"`
	UpdatedAt     time.Time       `json:"updated_at,omitzero"`
	Metadata      json.RawMessage `json:"metadata,omitempty"`

	// Text is the content as text: the string itself, indented JSON, or a
	// stored text file. For SVG it is the sanitised markup.
	Text string `json:"text,omitempty"`
	// Data is structured content as JSON (json encoding, and parsed forms
	// such as YAML documents). Nil when it is too large to render.
	Data json.RawMessage `json:"data,omitempty"`
	// JSON is structured content converted to JSON text from another
	// notation (YAML), so renderers can parse it without rounding numbers.
	JSON string `json:"json,omitempty"`
	// Frame is an isolated document for a sandboxed frame (HTML artifacts).
	Frame string `json:"frame,omitempty"`
	// HTML is safe markup a host filled in (rendered Markdown, highlighted
	// source). Prepare never sets it.
	HTML string `json:"html,omitempty"`
	// Media describes a referenced file (content_ref).
	Media *MediaView `json:"media,omitempty"`
	// Truncated says Text was cut at MaxTextBytes.
	Truncated bool `json:"truncated,omitempty"`
	// Sanitized lists what sanitising removed.
	Sanitized []string `json:"sanitized,omitempty"`
	// Exports are the conversions the host can produce (see Convert).
	Exports []ExportTarget `json:"exports,omitempty"`
}

// MediaView describes a referenced file for a renderer.
type MediaView struct {
	Kind      string `json:"kind"` // image, audio, video, pdf, text or file
	MediaType string `json:"media_type"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	// Stored is true when the bytes are held in artifact storage (the host
	// can serve them); false for external URIs, which are never fetched.
	Stored bool `json:"stored"`
	// Previewable is false when the file is over MaxMediaBytes or of a kind
	// that has no inline preview.
	Previewable bool   `json:"previewable"`
	URI         string `json:"uri"`
}

// MediaKind classifies a media type for renderers.
func MediaKind(mt string) string {
	mt = strings.ToLower(strings.TrimSpace(mt))
	switch {
	case mt == "image/svg+xml":
		return "image"
	case strings.HasPrefix(mt, "image/"):
		return "image"
	case strings.HasPrefix(mt, "audio/"):
		return "audio"
	case strings.HasPrefix(mt, "video/"):
		return "video"
	case mt == "application/pdf":
		return "pdf"
	case strings.HasPrefix(mt, "text/"):
		return "text"
	}
	return "file"
}

// previewMedia are the media types the desktop previews inline. Anything
// else is offered as a download only.
var previewMedia = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/avif": true, "image/bmp": true,
	"image/svg+xml": true, "audio/mpeg": true, "audio/mp3": true, "audio/wav": true, "audio/x-wav": true, "audio/ogg": true,
	"audio/webm": true, "audio/aac": true, "audio/mp4": true, "audio/flac": true, "video/mp4": true, "video/webm": true,
	"video/ogg": true, "application/pdf": true,
}

// textRef reports whether a type/format keeps text when stored by reference,
// so its bytes are read and shown like inline content.
func textRef(a *Artifact) bool {
	return a.Type != "media"
}

// Prepare turns a stored artifact (as returned by Store.Get, with the error
// it returned) into a View. blob is the referenced file's bytes when the
// artifact uses a stored text content_ref, nil otherwise.
func Prepare(a Artifact, getErr error, blob []byte, lim Limits, rl RenderLimits) View {
	rl = rl.withDefaults()
	v := View{ID: a.ID, SchemaVersion: a.SchemaVersion, Type: a.Type, Format: a.Format, Title: a.Title, Summary: a.Summary,
		Display: a.Display, Encoding: a.Encoding, Revision: a.Revision, Turn: a.Turn, UpdatedAt: a.UpdatedAt, Metadata: a.Metadata}
	if getErr != nil {
		var e *Error
		code := CodeStorage
		if errors.As(getErr, &e) {
			code = e.Code
		}
		v.Code, v.Message = code, getErr.Error()
		switch code {
		case CodeNotFound:
			v.State = ViewMissing
			v.Message = "This artifact is not available. It may have been purged, or it belongs to another conversation."
		case CodeDeleted:
			v.State = ViewDeleted
			v.Message = "This artifact was deleted."
		default:
			v.State = ViewError
		}
		return v
	}
	if err := Validate(&a, lim); err != nil {
		v.State, v.Code, v.Message = ViewRejected, CodeInvalidContent, err.Error()
		var e *Error
		if errors.As(err, &e) {
			v.Code = e.Code
		}
		v.Text, v.Truncated = cut(rawText(a), rl.MaxTextBytes)
		return v
	}
	v.Encoding = a.Encoding
	spec := registry[a.Type][a.Format]
	switch {
	case a.ContentRef != nil:
		ref := *a.ContentRef
		_, _, stored := parseBlobURI(ref.URI)
		kind := MediaKind(ref.MediaType)
		v.Media = &MediaView{Kind: kind, MediaType: ref.MediaType, SizeBytes: ref.SizeBytes, Stored: stored, URI: ref.URI}
		v.Media.Previewable = stored && previewMedia[strings.ToLower(ref.MediaType)] && (ref.SizeBytes == 0 || ref.SizeBytes <= rl.MaxMediaBytes)
		if textRef(&a) && blob != nil {
			if !utf8.Valid(blob) {
				v.State, v.Code, v.Message = ViewRejected, CodeInvalidContent, "the stored file is not UTF-8 text"
				return v
			}
			if spec.check != nil {
				if err := spec.check(blob); err != nil {
					v.State, v.Code, v.Message = ViewRejected, CodeInvalidContent, "invalid "+a.Type+"/"+a.Format+" content: "+err.Error()
					v.Text, v.Truncated = cut(string(blob), rl.MaxTextBytes)
					return v
				}
			}
			v.Text, v.Truncated = cut(string(blob), rl.MaxTextBytes)
		}
	case a.Encoding == EncodingJSON:
		if len(a.Content) <= rl.MaxTextBytes {
			v.Data = clone(a.Content)
		}
		// Indent the bytes as they are: decoding into Go values would round
		// numbers with more digits than a float64 holds.
		var b bytes.Buffer
		if json.Indent(&b, a.Content, "", "  ") != nil {
			b.Reset()
			b.Write(a.Content)
		}
		v.Text, v.Truncated = cut(b.String(), rl.MaxTextBytes)
	default:
		var s string
		_ = json.Unmarshal(a.Content, &s)
		v.Text, v.Truncated = cut(s, rl.MaxTextBytes)
	}
	if err := structured(&v); err != nil {
		v.State, v.Code, v.Message = ViewRejected, CodeInvalidContent, err.Error()
		return v
	}
	switch a.Type + "/" + a.Format {
	case "diagram/svg":
		if v.Text != "" && !v.Truncated {
			v.Text, v.Sanitized = SanitizeSVG(v.Text)
		} else if v.Truncated {
			v.State, v.Code, v.Message = ViewRejected, CodePayloadTooLarge, "the SVG is too large to preview"
			return v
		}
	case "document/html":
		if !v.Truncated {
			v.Frame, v.Sanitized = IsolatedHTML(v.Text)
		}
	}
	v.State = ViewOK
	v.Exports = ExportTargets(a.Type, a.Format)
	return v
}

// structured fills v.Data for text formats that carry structure (parsed by
// formats registered in parsers). It is a no-op for other formats.
func structured(v *View) error {
	p := parsers[v.Type+"/"+v.Format]
	if p == nil || v.Text == "" || v.Truncated || v.Data != nil {
		return nil
	}
	d, err := p([]byte(v.Text))
	if err != nil {
		return err
	}
	if jsonText[v.Type+"/"+v.Format] {
		v.JSON = string(d) // parsed by the UI without rounding numbers
		return nil
	}
	v.Data = d
	return nil
}

// parsers turn text content into JSON for renderers, keyed by type/format.
var parsers = map[string]func([]byte) (json.RawMessage, error){}

// jsonText marks parsers whose output goes to View.JSON (text the UI parses
// without rounding numbers) instead of View.Data.
var jsonText = map[string]bool{}

func rawText(a Artifact) string {
	var s string
	if json.Unmarshal(a.Content, &s) == nil {
		return s
	}
	return string(a.Content)
}

// cut shortens s to at most n bytes at a rune boundary.
func cut(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}

// View loads an artifact in scope and prepares it for rendering. Stored text
// files referenced by content_ref are read (up to the render limit); media
// files are not read, only described.
func (s *Store) View(sc Scope, id string, rl RenderLimits) View {
	rl = rl.withDefaults()
	a, err := s.Get(sc, id)
	var blob []byte
	if err == nil && a.ContentRef != nil && textRef(&a) {
		if p, perr := s.backend.BlobPath(*a.ContentRef); perr == nil {
			if st, serr := os.Stat(p); serr == nil && st.Size() <= int64(rl.MaxTextBytes) {
				blob, _ = os.ReadFile(p)
			}
		}
	}
	if err == nil {
		a.Content = clone(a.Content)
	}
	if a.ID == "" {
		a.ID = id
	}
	return Prepare(a, err, blob, s.limits(), rl)
}

// BlobFile returns the stored file behind an artifact's content_ref, for a
// host that serves it to a renderer. It fails for artifacts outside the
// scope, deleted artifacts and references to files not held in storage.
func (s *Store) BlobFile(sc Scope, id string) (path, mediaType string, err error) {
	a, err := s.Get(sc, id)
	if err != nil {
		return "", "", err
	}
	if a.ContentRef == nil {
		return "", "", errf(CodeInvalidReference, "content_ref", "artifact %s has no stored file", id)
	}
	p, err := s.backend.BlobPath(*a.ContentRef)
	if err != nil {
		return "", "", errf(CodeInvalidReference, "content_ref", "%s is not held in artifact storage", a.ContentRef.URI)
	}
	return p, a.ContentRef.MediaType, nil
}
