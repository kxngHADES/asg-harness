package artifacts

// ExportTarget is one file format an artifact can be exported to.
type ExportTarget struct {
	// Format is the name passed to Convert / artifact.export.
	Format string `json:"format"`
	// Label is a short human name, e.g. "CSV".
	Label string `json:"label"`
	// Ext is the file extension, with the dot.
	Ext string `json:"ext"`
	// Lossy is set when the conversion can drop information; Warning says
	// what is lost so a UI can ask first.
	Lossy   bool   `json:"lossy,omitempty"`
	Warning string `json:"warning,omitempty"`
}

// ExportTargets lists the server-side exports for a type/format. Every
// artifact can be exported as its JSON envelope; most also have a native
// file. Renderers may add client-side exports (images of what they drew).
func ExportTargets(typ, format string) []ExportTarget {
	var out []ExportTarget
	if ext, ok := nativeExt[typ+"/"+format]; ok {
		out = append(out, ExportTarget{Format: "native", Label: "Original (" + ext[0] + ")", Ext: ext[0]})
	} else if typ == "media" {
		out = append(out, ExportTarget{Format: "native", Label: "Original file", Ext: ""})
	}
	out = append(out, ExportTarget{Format: "json", Label: "Artifact JSON", Ext: ".artifact.json"})
	return out
}
