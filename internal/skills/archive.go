package skills

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Limits on skill archives (.skill and .zip). A skill is instructions plus
// a few scripts and references; anything far bigger is a mistake or a zip
// bomb.
const (
	maxArchiveBytes = 50 << 20  // the archive file itself
	maxExtractBytes = 100 << 20 // all files, uncompressed
	maxFileBytes    = 25 << 20  // one file, uncompressed
	maxArchiveFiles = 2000
)

var zipMagic = []byte("PK\x03\x04")

// isArchiveName reports whether a file name looks like a skill archive.
func isArchiveName(name string) bool {
	ext := strings.ToLower(path.Ext(strings.SplitN(name, "?", 2)[0]))
	return ext == ".skill" || ext == ".zip"
}

// isZip sniffs the zip signature.
func isZip(data []byte) bool { return bytes.HasPrefix(data, zipMagic) }

// fileIsZip reports whether the file at p starts with the zip signature.
func fileIsZip(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 4)
	n, _ := io.ReadFull(f, head)
	return isZip(head[:n])
}

// extractArchive unpacks a .skill / .zip archive into a new temporary
// folder and returns it; the caller removes it. It rejects archives that
// would write outside the folder (absolute paths, "..", drive letters),
// contain links, devices or encrypted entries, repeat a name, or exceed the
// size limits. Files are written without execute bits: nothing in an
// imported skill runs unless the user approves it later.
func extractArchive(archive string) (string, error) {
	info, err := os.Stat(archive)
	if err != nil {
		return "", err
	}
	if info.Size() > maxArchiveBytes {
		return "", fmt.Errorf("skill archive is %d MB; the limit is %d MB", info.Size()>>20, maxArchiveBytes>>20)
	}
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return "", fmt.Errorf("not a valid skill archive (expected a zip file): %w", err)
	}
	defer zr.Close()

	if len(zr.File) > maxArchiveFiles {
		return "", fmt.Errorf("skill archive has %d entries; the limit is %d", len(zr.File), maxArchiveFiles)
	}
	type entry struct {
		f    *zip.File
		name string // cleaned, slash separated
	}
	var entries []entry
	seen := map[string]bool{}
	var declared uint64
	for _, f := range zr.File {
		name, skip, err := archivePath(f.Name)
		if err != nil {
			return "", err
		}
		if skip {
			continue
		}
		mode := f.Mode()
		switch {
		case mode&fs.ModeSymlink != 0:
			return "", fmt.Errorf("skill archive entry %q is a symbolic link; links are not allowed", f.Name)
		case !mode.IsDir() && !mode.IsRegular():
			return "", fmt.Errorf("skill archive entry %q is not a regular file", f.Name)
		case f.Flags&0x1 != 0:
			return "", fmt.Errorf("skill archive entry %q is encrypted", f.Name)
		}
		key := strings.ToLower(name)
		if seen[key] && !mode.IsDir() {
			return "", fmt.Errorf("skill archive repeats the entry %q", f.Name)
		}
		seen[key] = true
		if !mode.IsDir() {
			if f.UncompressedSize64 > maxFileBytes {
				return "", fmt.Errorf("skill archive entry %q is larger than %d MB", f.Name, maxFileBytes>>20)
			}
			declared += f.UncompressedSize64
			if declared > maxExtractBytes {
				return "", fmt.Errorf("skill archive unpacks to more than %d MB", maxExtractBytes>>20)
			}
		}
		entries = append(entries, entry{f, name})
	}
	if len(entries) == 0 {
		return "", errors.New("skill archive is empty")
	}

	tmp, err := os.MkdirTemp("", "asg-skill-*")
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(tmp)
	if err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	defer root.Close()
	var written int64
	for _, e := range entries {
		rel := filepath.FromSlash(e.name)
		if e.f.Mode().IsDir() {
			if err := root.MkdirAll(rel, 0o755); err != nil {
				os.RemoveAll(tmp)
				return "", err
			}
			continue
		}
		if dir := filepath.Dir(rel); dir != "." {
			if err := root.MkdirAll(dir, 0o755); err != nil {
				os.RemoveAll(tmp)
				return "", err
			}
		}
		n, err := extractFile(root, rel, e.f, maxExtractBytes-written)
		written += n
		if err != nil {
			os.RemoveAll(tmp)
			return "", err
		}
	}
	return tmp, nil
}

// extractFile copies one entry, counting real bytes rather than trusting
// the sizes the archive declares.
func extractFile(root *os.Root, rel string, f *zip.File, budget int64) (int64, error) {
	rc, err := f.Open()
	if err != nil {
		return 0, fmt.Errorf("skill archive entry %q: %w", f.Name, err)
	}
	defer rc.Close()
	out, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	limit := min(int64(maxFileBytes), budget)
	n, err := io.Copy(out, io.LimitReader(rc, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, fmt.Errorf("skill archive entry %q: %w", f.Name, err)
	}
	if n > limit {
		return n, fmt.Errorf("skill archive entry %q unpacks past the size limit", f.Name)
	}
	return n, nil
}

// archivePath validates and cleans an entry name. skip is true for
// metadata macOS adds to zips.
func archivePath(name string) (clean string, skip bool, err error) {
	bad := func(why string) (string, bool, error) {
		return "", false, fmt.Errorf("skill archive entry %q %s; refusing the archive", name, why)
	}
	if name == "" || strings.ContainsRune(name, 0) {
		return bad("has an invalid name")
	}
	n := strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(n, "/") || strings.Contains(n, ":") {
		return bad("is an absolute path")
	}
	for _, part := range strings.Split(n, "/") {
		if part == ".." {
			return bad("points outside the skill folder")
		}
	}
	clean = path.Clean(n)
	if clean == "." {
		return "", true, nil
	}
	if !filepath.IsLocal(filepath.FromSlash(clean)) {
		return bad("is not a plain relative path")
	}
	first := strings.SplitN(clean, "/", 2)[0]
	if first == "__MACOSX" || path.Base(clean) == ".DS_Store" {
		return "", true, nil
	}
	return clean, false, nil
}
