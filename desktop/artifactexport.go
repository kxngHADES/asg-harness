package main

import (
	"encoding/base64"
	"errors"
	"path/filepath"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/kxngHADES/asg-harness/internal/artifacts"
)

// ExportedFile is the result of exporting an artifact from the UI. The file
// is always written to the artifact export directory (the same place
// artifact.export writes); Saved says whether the user also chose a copy
// location, which is then Path.
type ExportedFile struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
	SizeBytes int64  `json:"size_bytes"`
	Saved     bool   `json:"saved"`
	Cancelled bool   `json:"cancelled"`
}

// ArtifactExport exports an artifact of the session's conversation in a
// server-side format (native, json, csv, yaml, patch, …), then asks where
// to save a copy.
func (a *App) ArtifactExport(sessionID, id, format string) (ExportedFile, error) {
	sc, ok := a.artifactScope(sessionID)
	if !ok || a.core.Artifacts == nil {
		return ExportedFile{}, errors.New("this conversation's artifacts are not available")
	}
	_, f, err := a.core.Artifacts.Export(sc, id, format)
	if err != nil {
		return ExportedFile{}, err
	}
	return a.saveExportCopy(f)
}

// ArtifactSaveData saves a file a renderer made in the UI (an SVG or PNG of
// a diagram or chart, a CSV of a table view). data is base64.
func (a *App) ArtifactSaveData(sessionID, id, name, data string) (ExportedFile, error) {
	sc, ok := a.artifactScope(sessionID)
	if !ok || a.core.Artifacts == nil {
		return ExportedFile{}, errors.New("this conversation's artifacts are not available")
	}
	if base64.StdEncoding.DecodedLen(len(data)) > artifacts.MaxClientExportBytes+3 {
		return ExportedFile{}, errors.New("the exported file is too large")
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return ExportedFile{}, errors.New("the exported file could not be read")
	}
	f, err := a.core.Artifacts.SaveExport(sc, id, name, b)
	if err != nil {
		return ExportedFile{}, err
	}
	return a.saveExportCopy(f)
}

// saveExportCopy offers a save dialog for an exported file. Without a
// window (tests, the dev server) the file stays in the export directory.
func (a *App) saveExportCopy(f artifacts.ExportFile) (ExportedFile, error) {
	out := ExportedFile{Path: f.Path, Name: filepath.Base(f.Path), MediaType: f.MediaType, SizeBytes: f.SizeBytes}
	var dst string
	var err error
	switch {
	case a.saveHook != nil:
		dst, err = a.saveHook(out.Name)
	case a.ctx != nil:
		dst, err = wruntime.SaveFileDialog(a.ctx, wruntime.SaveDialogOptions{Title: "Export artifact", DefaultFilename: out.Name})
	default:
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if dst == "" {
		out.Cancelled = true
		return out, nil
	}
	if err := copyFile(f.Path, dst); err != nil {
		return out, err
	}
	out.Path, out.Name, out.Saved = dst, filepath.Base(dst), true
	return out, nil
}
