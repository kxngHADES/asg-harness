package artifacts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDiagramExamples checks the Mermaid examples the renderer is tested
// with (testdata/diagrams, also read by frontend/test/diagram.test.js):
// one per supported diagram type, each valid and ready to render.
func TestDiagramExamples(t *testing.T) {
	want := []string{"class", "er", "flowchart", "gantt", "journey", "mindmap", "sequence", "state"}
	for _, name := range want {
		b, err := os.ReadFile(filepath.Join("testdata", "diagrams", name+".mmd"))
		if err != nil {
			t.Fatal(err)
		}
		a := sample(t, "diagram", "mermaid", string(b))
		v := Prepare(a, nil, nil, Limits{}, RenderLimits{})
		if v.State != ViewOK || v.Text != string(b) {
			t.Errorf("%s: view %s %s", name, v.State, v.Message)
		}
		if !hasExport(v.Exports, "native") {
			t.Errorf("%s: no native export", name)
		}
	}
	bad := sample(t, "diagram", "mermaid", "not a diagram\n  a --> b")
	if v := Prepare(bad, nil, nil, Limits{}, RenderLimits{}); v.State != ViewRejected || !strings.Contains(v.Text, "a --> b") {
		t.Errorf("invalid mermaid view = %+v", v)
	}
}

func hasExport(list []ExportTarget, format string) bool {
	for _, e := range list {
		if e.Format == format {
			return true
		}
	}
	return false
}
