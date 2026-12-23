package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// HashBytes returns a lower-case SHA-256 hex digest.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func HashFile(filePath string) (string, int64, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// TreeDigest is a domain-separated digest of path, size and content hash for
// every file. The path is always relative and slash-separated.
func TreeDigest(entries []FileEntry) string {
	sorted := append([]FileEntry(nil), entries...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	h := sha256.New()
	io.WriteString(h, "xfs-tree-v1\n")
	for _, e := range sorted {
		fmt.Fprintf(h, "%s\x00%d\x00%s\n", e.Path, e.Size, e.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SafeRelativePath accepts canonical slash-separated paths that cannot escape
// the root when joined to a directory. It also rejects Windows device syntax.
func SafeRelativePath(p string) error {
	if p == "" || p != path.Clean(p) || strings.Contains(p, "\\") || strings.HasPrefix(p, "/") || path.IsAbs(p) {
		return fmt.Errorf("unsafe relative path %q", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, ":\x00") {
			return fmt.Errorf("unsafe relative path %q", p)
		}
	}
	return nil
}

// CaptureTree reads every regular file below dir and returns a stable manifest.
func CaptureTree(dir string) ([]FileEntry, error) {
	entries := make([]FileEntry, 0)
	err := filepath.WalkDir(dir, func(current string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unsupported non-regular file %s", current)
		}
		rel, err := filepath.Rel(dir, current)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if err := SafeRelativePath(rel); err != nil {
			return err
		}
		hash, size, err := HashFile(current)
		if err != nil {
			return err
		}
		entries = append(entries, FileEntry{Path: rel, Size: size, SHA256: hash})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

func SnapshotDigest(dir string) (string, []FileEntry, error) {
	entries, err := CaptureTree(dir)
	if err != nil {
		return "", nil, err
	}
	return TreeDigest(entries), entries, nil
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func copyTree(src, dst string, entries []FileEntry) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		if err := copyFile(filepath.Join(src, filepath.FromSlash(e.Path)), filepath.Join(dst, filepath.FromSlash(e.Path))); err != nil {
			return err
		}
	}
	return nil
}

// CompareVersions compares dotted numeric versions (for example 0.15.170 and
// 3.8.17) numerically. Missing trailing components are treated as zero.
func CompareVersions(a, b string) (int, error) {
	parse := func(v string) ([]int, error) {
		v = strings.TrimPrefix(v, "v")
		if v == "" {
			return nil, errors.New("empty version")
		}
		var out []int
		for _, part := range strings.Split(v, ".") {
			if part == "" {
				return nil, fmt.Errorf("invalid version %q", v)
			}
			n, err := strconv.Atoi(part)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("invalid version %q", v)
			}
			out = append(out, n)
		}
		return out, nil
	}
	aa, err := parse(a)
	if err != nil {
		return 0, err
	}
	bb, err := parse(b)
	if err != nil {
		return 0, err
	}
	for i := 0; i < len(aa) || i < len(bb); i++ {
		av, bv := 0, 0
		if i < len(aa) {
			av = aa[i]
		}
		if i < len(bb) {
			bv = bb[i]
		}
		if av < bv {
			return -1, nil
		}
		if av > bv {
			return 1, nil
		}
	}
	return 0, nil
}

func writeJSONAtomic(dest string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), "."+filepath.Base(dest)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmpName, dest)
}
