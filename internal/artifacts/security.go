package artifacts

import (
	"net/url"
	"regexp"
	"strings"
)

// Security model for rendering artifacts (docs/artifact-renderers.md,
// "Security model"). Artifact content is written by a model, so every
// renderer treats it as untrusted:
//
//   - Content is re-validated against its type and format before it is
//     rendered (Prepare); content that fails is shown as escaped source.
//   - SVG is sanitised here and then shown through <img>, where scripts never
//     run. HTML documents are shown in a sandboxed iframe (no scripts, no
//     same-origin access) whose document carries RendererCSP.
//   - Stored files are served with BlobCSP and nosniff, so a file opened
//     directly can't run scripts in the app's origin either.
//   - Links open in the system browser only for SafeLink schemes; remote
//     images, fonts and stylesheets are never loaded from inside artifacts.

// RendererCSP is the Content-Security-Policy of every document a renderer
// builds from artifact content (HTML artifacts and similar frames). It
// allows inline styles and data: images and nothing else: no scripts, no
// network, no forms, no plugins.
const RendererCSP = "default-src 'none'; img-src data: blob:; media-src data: blob:; style-src 'unsafe-inline'; font-src data:; base-uri 'none'; form-action 'none'"

// BlobCSP is sent with stored artifact files served to the desktop UI.
// "sandbox" makes a directly opened file an opaque origin without scripts.
const BlobCSP = "sandbox; default-src 'none'; img-src data:; media-src 'self'; style-src 'unsafe-inline'"

// SafeLink reports whether a link from artifact content may be opened (in
// the system browser, never inside the app).
func SafeLink(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	case "mailto":
		return u.Opaque != ""
	}
	return false
}

// svgElements are the SVG elements a sanitised SVG may keep. Anything else
// (script, foreignObject, iframe, animation that could rewrite links, …) is
// dropped together with its children.
var svgElements = map[string]bool{
	"svg": true, "g": true, "defs": true, "symbol": true, "use": true, "title": true, "desc": true,
	"path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true,
	"text": true, "tspan": true, "textPath": true, "image": true, "marker": true, "pattern": true,
	"clipPath": true, "mask": true, "linearGradient": true, "radialGradient": true, "stop": true, "style": true,
	"filter": true, "feBlend": true, "feColorMatrix": true, "feComponentTransfer": true, "feComposite": true,
	"feConvolveMatrix": true, "feDiffuseLighting": true, "feDisplacementMap": true, "feDistantLight": true,
	"feDropShadow": true, "feFlood": true, "feFuncA": true, "feFuncB": true, "feFuncG": true, "feFuncR": true,
	"feGaussianBlur": true, "feImage": true, "feMerge": true, "feMergeNode": true, "feMorphology": true,
	"feOffset": true, "fePointLight": true, "feSpecularLighting": true, "feSpotLight": true, "feTile": true,
	"feTurbulence": true, "switch": true, "a": true, "view": true, "metadata": true,
}

var (
	svgTag     = regexp.MustCompile(`(?s)<!--.*?-->|<!\[CDATA\[(.*?)\]\]>|<![^>]*>|<\?.*?\?>|<(/?)([A-Za-z][\w:.-]*)((?:"[^"]*"|'[^']*'|[^'">])*?)(/?)>`)
	svgAttr    = regexp.MustCompile(`([^\s=/>"']+)(?:\s*=\s*("[^"]*"|'[^']*'|[^\s>]+))?`)
	cssUnsafe  = regexp.MustCompile(`(?i)@import|expression\s*\(|javascript:|behavior\s*:|-moz-binding|url\s*\(\s*['"]?\s*(?:[a-z][a-z0-9+.-]*:|//)`)
	dataImage  = regexp.MustCompile(`(?i)^data:image/(png|jpeg|jpg|gif|webp);base64,[a-z0-9+/=\s]*$`)
	htmlScript = regexp.MustCompile(`(?is)<script\b.*?</script\s*>|<script\b[^>]*/?>`)
	metaUnsafe = regexp.MustCompile(`(?is)<meta\b[^>]*http-equiv\s*=\s*["']?\s*(refresh|content-security-policy|set-cookie)[^>]*>`)
	baseTag    = regexp.MustCompile(`(?is)<base\b[^>]*>`)
	headOpen   = regexp.MustCompile(`(?is)<head\b[^>]*>`)
	htmlOpen   = regexp.MustCompile(`(?is)<html\b[^>]*>`)
)

// SanitizeSVG returns svg with everything that could run code or load
// remote resources removed, and a note for each kind of thing it removed.
// It keeps only known SVG elements; drops event handlers; keeps href only
// for in-document (#id) links and inline raster images; and drops styles
// that import or fetch anything.
func SanitizeSVG(svg string) (string, []string) {
	var out strings.Builder
	removed := map[string]bool{}
	note := func(s string) { removed[s] = true }
	skip := 0 // depth inside a dropped element
	var skipName string
	pos := 0
	for _, m := range svgTag.FindAllStringSubmatchIndex(svg, -1) {
		if m[0] < pos { // inside a <style> body that was dropped
			continue
		}
		if skip == 0 {
			out.WriteString(svg[pos:m[0]])
		}
		pos = m[1]
		tok := svg[m[0]:m[1]]
		switch {
		case strings.HasPrefix(tok, "<!--"):
			continue
		case strings.HasPrefix(tok, "<![CDATA["):
			if skip == 0 {
				body := svg[m[2]:m[3]]
				if cssUnsafe.MatchString(body) {
					note("unsafe style")
					continue
				}
				out.WriteString(tok)
			}
			continue
		case strings.HasPrefix(tok, "<!"):
			note("doctype or entity declaration")
			continue
		case strings.HasPrefix(tok, "<?"):
			continue
		}
		closing := svg[m[4]:m[5]] == "/"
		name := svg[m[6]:m[7]]
		attrs := svg[m[8]:m[9]]
		selfClose := svg[m[10]:m[11]] == "/" || strings.HasSuffix(strings.TrimSpace(attrs), "/")
		local := name
		if i := strings.LastIndex(local, ":"); i >= 0 {
			local = local[i+1:]
		}
		if skip > 0 {
			if local == skipName {
				switch {
				case closing:
					skip--
				case !selfClose:
					skip++
				}
			}
			continue
		}
		if !svgElements[local] {
			note("<" + local + "> element")
			if !closing && !selfClose {
				skip, skipName = 1, local
			}
			continue
		}
		if closing {
			out.WriteString("</" + name + ">")
			continue
		}
		out.WriteString("<" + name)
		for _, am := range svgAttr.FindAllStringSubmatch(strings.TrimSuffix(strings.TrimSpace(attrs), "/"), -1) {
			key, val := am[1], am[2]
			lk := strings.ToLower(key)
			raw := strings.Trim(val, `"'`)
			switch {
			case strings.HasPrefix(lk, "on"):
				note("event handler attribute")
				continue
			case lk == "href" || strings.HasSuffix(lk, ":href"):
				r := strings.TrimSpace(raw)
				if !(strings.HasPrefix(r, "#") || (local == "image" || local == "feImage") && dataImage.MatchString(r)) {
					note("external or script link")
					continue
				}
			case lk == "style" || lk == "fill" || lk == "stroke" || lk == "filter" || lk == "mask" || lk == "clip-path" || strings.HasPrefix(lk, "marker"):
				if cssUnsafe.MatchString(raw) {
					note("unsafe style")
					continue
				}
			}
			if strings.ContainsAny(raw, "<>") {
				raw = strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(raw)
			}
			if val == "" {
				out.WriteString(" " + key)
				continue
			}
			q := `"`
			if strings.Contains(raw, `"`) {
				q = `'`
			}
			out.WriteString(" " + key + "=" + q + raw + q)
		}
		if selfClose {
			out.WriteString("/>")
		} else {
			out.WriteString(">")
		}
		if local == "style" && !selfClose {
			// The element's text is copied as it comes; check it now.
			end := strings.Index(strings.ToLower(svg[pos:]), "</style")
			if end < 0 {
				end = len(svg) - pos
			}
			if cssUnsafe.MatchString(svg[pos : pos+end]) {
				note("unsafe style")
				pos += end
			}
		}
	}
	if skip == 0 {
		out.WriteString(svg[pos:])
	}
	notes := make([]string, 0, len(removed))
	for k := range removed {
		notes = append(notes, k)
	}
	sortStrings(notes)
	return out.String(), notes
}

// IsolatedHTML returns an HTML artifact as a document for a sandboxed frame:
// scripts, refresh/CSP meta tags and <base> are removed and RendererCSP is
// put first in <head>, so the document can't run code or load anything
// from the network even if the frame's sandbox were loosened.
func IsolatedHTML(doc string) (string, []string) {
	var notes []string
	if htmlScript.MatchString(doc) {
		doc = htmlScript.ReplaceAllString(doc, "")
		notes = append(notes, "<script> element")
	}
	if metaUnsafe.MatchString(doc) {
		doc = metaUnsafe.ReplaceAllString(doc, "")
		notes = append(notes, "meta http-equiv tag")
	}
	doc = baseTag.ReplaceAllString(doc, "")
	meta := `<meta http-equiv="Content-Security-Policy" content="` + RendererCSP + `">`
	switch {
	case headOpen.MatchString(doc):
		loc := headOpen.FindStringIndex(doc)
		doc = doc[:loc[1]] + meta + doc[loc[1]:]
	case htmlOpen.MatchString(doc):
		loc := htmlOpen.FindStringIndex(doc)
		doc = doc[:loc[1]] + "<head>" + meta + "</head>" + doc[loc[1]:]
	default:
		doc = "<!doctype html><html><head>" + meta + "</head><body>" + doc + "</body></html>"
	}
	return doc, notes
}

var remoteImg = regexp.MustCompile(`(?is)<img\b[^>]*\bsrc\s*=\s*"([^"]*)"[^>]*>`)

// BlockRemoteImages replaces <img> tags in rendered HTML whose source is not
// an inline data: image with a link, so viewing an artifact never fetches
// anything (no tracking pixels, no leaking that it was opened).
func BlockRemoteImages(html string) string {
	return remoteImg.ReplaceAllStringFunc(html, func(tag string) string {
		src := remoteImg.FindStringSubmatch(tag)[1]
		if dataImage.MatchString(strings.ReplaceAll(src, "&#43;", "+")) {
			return tag
		}
		label := "image"
		if alt := regexp.MustCompile(`(?i)\balt\s*=\s*"([^"]*)"`).FindStringSubmatch(tag); alt != nil && alt[1] != "" {
			label = alt[1]
		}
		if SafeLink(htmlUnescape(src)) {
			return `<a class="blocked-img" href="` + src + `" title="Remote image not loaded">[` + label + `]</a>`
		}
		return `<span class="blocked-img">[` + label + `]</span>`
	})
}

func htmlUnescape(s string) string {
	return strings.NewReplacer("&amp;", "&", "&quot;", `"`, "&#39;", "'", "&lt;", "<", "&gt;", ">").Replace(s)
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
