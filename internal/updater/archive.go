package updater

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const maxMetaBytes = 16 << 20

// PackFull creates a full archive from the files currently in srcDir.
func PackFull(srcDir, outPath string) ([]FileEntry, string, error) {
	entries, err := CaptureTree(srcDir)
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return nil, "", err
	}
	out, err := os.Create(outPath)
	if err != nil {
		return nil, "", err
	}
	zw := zip.NewWriter(out)
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.Path, Method: zip.Deflate}
		header.Modified = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		writer, err := zw.CreateHeader(header)
		if err != nil {
			zw.Close()
			out.Close()
			return nil, "", err
		}
		in, err := os.Open(filepath.Join(srcDir, filepath.FromSlash(e.Path)))
		if err != nil {
			zw.Close()
			out.Close()
			return nil, "", err
		}
		_, err = io.Copy(writer, in)
		in.Close()
		if err != nil {
			zw.Close()
			out.Close()
			return nil, "", err
		}
	}
	if err := zw.Close(); err != nil {
		out.Close()
		return nil, "", err
	}
	if err := out.Close(); err != nil {
		return nil, "", err
	}
	return entries, TreeDigest(entries), nil
}

// BuildDelta compares two materialized trees and writes a delta archive that
// contains only new/changed file content plus delete instructions.
func BuildDelta(baseDir, targetDir, fromReleaseID, toReleaseID, outZip string) (DeltaMeta, error) {
	base, err := CaptureTree(baseDir)
	if err != nil {
		return DeltaMeta{}, err
	}
	target, err := CaptureTree(targetDir)
	if err != nil {
		return DeltaMeta{}, err
	}
	baseMap := make(map[string]FileEntry, len(base))
	targetMap := make(map[string]FileEntry, len(target))
	for _, e := range base {
		baseMap[e.Path] = e
	}
	for _, e := range target {
		targetMap[e.Path] = e
	}
	meta := DeltaMeta{
		SchemaVersion:  1,
		FromReleaseID:  fromReleaseID,
		ToReleaseID:    toReleaseID,
		FromTreeDigest: TreeDigest(base),
		ToTreeDigest:   TreeDigest(target),
		Deletes:        make([]string, 0),
		Writes:         make([]FileEntry, 0),
	}
	for _, e := range base {
		if _, ok := targetMap[e.Path]; !ok {
			meta.Deletes = append(meta.Deletes, e.Path)
		}
	}
	for _, e := range target {
		old, ok := baseMap[e.Path]
		if !ok || old.SHA256 != e.SHA256 || old.Size != e.Size {
			meta.Writes = append(meta.Writes, e)
		}
	}
	if err := os.MkdirAll(filepath.Dir(outZip), 0o755); err != nil {
		return DeltaMeta{}, err
	}
	out, err := os.Create(outZip)
	if err != nil {
		return DeltaMeta{}, err
	}
	zw := zip.NewWriter(out)
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		out.Close()
		return DeltaMeta{}, err
	}
	header := &zip.FileHeader{Name: "delta.json", Method: zip.Deflate}
	header.Modified = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	w, err := zw.CreateHeader(header)
	if err != nil {
		out.Close()
		return DeltaMeta{}, err
	}
	if _, err := w.Write(metaBytes); err != nil {
		out.Close()
		return DeltaMeta{}, err
	}
	for _, e := range meta.Writes {
		header := &zip.FileHeader{Name: "payload/" + e.Path, Method: zip.Deflate}
		header.Modified = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		w, err := zw.CreateHeader(header)
		if err != nil {
			out.Close()
			return DeltaMeta{}, err
		}
		in, err := os.Open(filepath.Join(targetDir, filepath.FromSlash(e.Path)))
		if err != nil {
			out.Close()
			return DeltaMeta{}, err
		}
		_, err = io.Copy(w, in)
		in.Close()
		if err != nil {
			out.Close()
			return DeltaMeta{}, err
		}
	}
	if err := zw.Close(); err != nil {
		out.Close()
		return DeltaMeta{}, err
	}
	if err := out.Close(); err != nil {
		return DeltaMeta{}, err
	}
	return meta, nil
}

// ExtractFull unpacks a full zip into a new directory after checking every
// entry path. The caller verifies the tree digest afterwards.
func ExtractFull(zipPath, destDir string) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	seen := make(map[string]bool)
	for _, f := range zr.File {
		name := strings.TrimSuffix(f.Name, "/")
		if err := SafeRelativePath(name); err != nil {
			return err
		}
		if seen[name] {
			return fmt.Errorf("duplicate archive entry %q", name)
		}
		seen[name] = true
		if f.FileInfo().IsDir() {
			continue
		}
		if err := extractOne(f, filepath.Join(destDir, filepath.FromSlash(name))); err != nil {
			return err
		}
	}
	return nil
}

func extractOne(f *zip.File, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written != int64(f.UncompressedSize64) {
		return fmt.Errorf("unexpected size for %s", f.Name)
	}
	return nil
}

func readZipEntry(f *zip.File, limit int64) ([]byte, error) {
	in, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("archive metadata is too large")
	}
	return data, nil
}

// ReadDeltaMeta reads only the small metadata entry of a delta archive.
func ReadDeltaMeta(deltaZip string) (DeltaMeta, error) {
	data, err := findZipBytes(deltaZip, "delta.json")
	if err != nil {
		return DeltaMeta{}, err
	}
	var meta DeltaMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return DeltaMeta{}, err
	}
	return meta, nil
}

// ApplyDelta verifies that baseDir matches the delta source tree, applies
// adds/replacements/deletions into destDir and verifies the complete result.
func ApplyDelta(baseDir, deltaZip, destDir string, expect DeltaMeta) error {
	actualBase, _, err := SnapshotDigest(baseDir)
	if err != nil {
		return err
	}
	if actualBase != expect.FromTreeDigest {
		return fmt.Errorf("installed files do not match the delta base")
	}
	zr, err := zip.OpenReader(deltaZip)
	if err != nil {
		return err
	}
	defer zr.Close()
	var metaFile *zip.File
	payload := make(map[string]*zip.File)
	for _, f := range zr.File {
		if f.Name == "delta.json" {
			metaFile = f
			continue
		}
		if strings.HasPrefix(f.Name, "payload/") {
			p := strings.TrimPrefix(f.Name, "payload/")
			if err := SafeRelativePath(p); err != nil {
				return err
			}
			if _, dup := payload[p]; dup {
				return fmt.Errorf("duplicate payload entry %q", p)
			}
			payload[p] = f
		} else {
			return fmt.Errorf("unexpected delta archive entry %q", f.Name)
		}
	}
	if metaFile == nil {
		return errors.New("delta archive has no delta.json")
	}
	raw, err := readZipEntry(metaFile, maxMetaBytes)
	if err != nil {
		return err
	}
	var meta DeltaMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return err
	}
	if meta.SchemaVersion != 1 || meta.FromTreeDigest != expect.FromTreeDigest || meta.ToTreeDigest != expect.ToTreeDigest || meta.FromReleaseID != expect.FromReleaseID || meta.ToReleaseID != expect.ToReleaseID {
		return errors.New("delta metadata does not match the plan")
	}
	// The archive hash was verified against the catalog before this function
	// is called, so its operation list can now be trusted after the identity
	// fields above have been matched to the trusted plan.
	baseEntries, err := CaptureTree(baseDir)
	if err != nil {
		return err
	}
	deleteSet := make(map[string]bool)
	for _, p := range meta.Deletes {
		if err := SafeRelativePath(p); err != nil {
			return err
		}
		deleteSet[p] = true
	}
	writeSet := make(map[string]FileEntry)
	for _, e := range meta.Writes {
		if err := SafeRelativePath(e.Path); err != nil {
			return err
		}
		if _, ok := payload[e.Path]; !ok {
			return fmt.Errorf("delta payload missing %q", e.Path)
		}
		if _, dup := writeSet[e.Path]; dup {
			return fmt.Errorf("duplicate write %q", e.Path)
		}
		writeSet[e.Path] = e
	}
	if len(payload) != len(writeSet) {
		return errors.New("delta payload contains files not described by metadata")
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	// Start from unchanged files. Changed and deleted paths are not copied.
	for _, e := range baseEntries {
		if deleteSet[e.Path] {
			continue
		}
		if _, replaced := writeSet[e.Path]; replaced {
			continue
		}
		if err := copyFile(filepath.Join(baseDir, filepath.FromSlash(e.Path)), filepath.Join(destDir, filepath.FromSlash(e.Path))); err != nil {
			return err
		}
	}
	// Write and verify every new file.
	paths := make([]string, 0, len(writeSet))
	for p := range writeSet {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		want := writeSet[p]
		dst := filepath.Join(destDir, filepath.FromSlash(p))
		if err := extractOne(payload[p], dst); err != nil {
			return err
		}
		hash, size, err := HashFile(dst)
		if err != nil {
			return err
		}
		if size != want.Size || hash != want.SHA256 {
			return fmt.Errorf("delta output %s failed verification", p)
		}
	}
	actual, _, err := SnapshotDigest(destDir)
	if err != nil {
		return err
	}
	if actual != meta.ToTreeDigest {
		return fmt.Errorf("delta result does not match target tree digest")
	}
	return nil
}

// findZipBytes is a small helper for tests that need to inspect an archive.
func findZipBytes(zipPath, name string) ([]byte, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == name {
			data, err := readZipEntry(f, maxMetaBytes)
			if err != nil {
				return nil, err
			}
			return bytes.Clone(data), nil
		}
	}
	return nil, os.ErrNotExist
}
