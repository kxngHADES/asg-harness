package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kxngHADES/asg-harness/internal/artifacts"
)

// TestFrontend runs the UI's unit tests (frontend/test/*.test.js) with
// Node's built-in test runner. It is skipped when node is not installed.
func TestFrontend(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; frontend unit tests skipped")
	}
	files, _ := filepath.Glob(filepath.Join("frontend", "test", "*.test.js"))
	if len(files) == 0 {
		t.Fatal("no frontend tests found")
	}
	cmd := exec.Command(node, append([]string{"--test"}, files...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("frontend tests failed: %v\n%s", err, out)
	}
}

// TestRendererCSPMatches keeps the CSP in safe.js in step with Go's.
func TestRendererCSPMatches(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("frontend", "dist", "artifacts", "safe.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"`+artifacts.RendererCSP+`"`) {
		t.Error("safe.js RENDERER_CSP differs from artifacts.RendererCSP")
	}
}
