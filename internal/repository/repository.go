// Package repository implements the server-side release workflow: immutable
// full archives, generated file-level deltas, a signed-ready catalog, deep
// verification and the read-only HTTP API consumed by future clients.
package repository

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"xflyupdater/internal/updater"
)

const defaultMaxDeltas = 5

var productIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
var versionPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)+$`)

type Repository struct {
	Dir     string
	Catalog updater.Catalog
}

type PublishOptions struct {
	ProductID, Name, Summary, Kind string
	Version, Channel               string
	OS, Arch                       string
	SourceDir, Notes               string
	LaunchExecutable               string
	// MaxDeltas limits how many previous releases receive a direct delta edge.
	// Zero uses the default (5); a negative value generates deltas from all
	// previous releases.
	MaxDeltas int
	Now       time.Time
}

type PublishResult struct {
	Release       updater.Release
	DeltaCount    int
	SkippedDeltas int
	FullBytes     int64
	DeltaBytes    int64
	CatalogPath   string
}

func catalogPath(dir string) string { return filepath.Join(dir, "catalog.json") }

// Init creates an empty release repository. It refuses to overwrite an
// existing catalog or turn a non-empty unrelated directory into a repository.
func Init(dir string) (*Repository, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("repository directory is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(catalogPath(abs)); err == nil {
		return nil, fmt.Errorf("repository already initialized: %s", abs)
	}
	if entries, err := os.ReadDir(abs); err == nil && len(entries) > 0 {
		return nil, fmt.Errorf("refusing to initialize non-empty directory %s", abs)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(abs, "artifacts"), 0o755); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	repo := &Repository{Dir: abs, Catalog: updater.Catalog{SchemaVersion: 1, GeneratedAt: now, Products: []updater.Product{}}}
	if err := repo.saveCatalog(); err != nil {
		return nil, err
	}
	return repo, nil
}

func Open(dir string) (*Repository, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(catalogPath(abs))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("not an initialized repository: %s", abs)
		}
		return nil, err
	}
	var catalog updater.Catalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, fmt.Errorf("parse catalog: %w", err)
	}
	if catalog.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported catalog schema %d", catalog.SchemaVersion)
	}
	if catalog.Products == nil {
		catalog.Products = []updater.Product{}
	}
	return &Repository{Dir: abs, Catalog: catalog}, nil
}

func (r *Repository) saveCatalog() error {
	raw, err := json.MarshalIndent(r.Catalog, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(r.Dir, ".catalog-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, catalogPath(r.Dir))
}

func validSHA(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := regexp.MatchString(`^[0-9a-f]{64}$`, s)
	return err == nil
}

func artifactName(releaseID, kind string) string {
	if kind == updater.KindFull {
		return releaseID + "-full.zip"
	}
	return releaseID + "-" + kind + ".zip"
}

func findFull(release updater.Release) (updater.Artifact, bool) {
	for _, artifact := range release.Artifacts {
		if artifact.Kind == updater.KindFull && artifact.Format == updater.FormatFullZip {
			return artifact, true
		}
	}
	return updater.Artifact{}, false
}

func findProduct(catalog *updater.Catalog, id string) *updater.Product {
	for i := range catalog.Products {
		if catalog.Products[i].ID == id {
			return &catalog.Products[i]
		}
	}
	return nil
}

// Publish validates a source directory, freezes it into a deterministic full
// ZIP, generates deltas from recent releases, verifies every new artifact by
// reconstructing its target tree, then commits artifacts and catalog atomically.
// A failed publish never adds a reference to the catalog.
func (r *Repository) Publish(opts PublishOptions) (*PublishResult, error) {
	opts.ProductID = strings.TrimSpace(opts.ProductID)
	opts.Version = strings.TrimSpace(strings.TrimPrefix(opts.Version, "v"))
	if !productIDPattern.MatchString(opts.ProductID) {
		return nil, errors.New("product must match ^[a-z][a-z0-9-]*$")
	}
	if !versionPattern.MatchString(opts.Version) {
		return nil, errors.New("version must be dotted numeric, for example 1.4.2 or 0.15.170")
	}
	if _, err := updater.CompareVersions(opts.Version, "0"); err != nil {
		return nil, fmt.Errorf("invalid version: %w", err)
	}
	if strings.TrimSpace(opts.SourceDir) == "" {
		return nil, errors.New("--dir source directory is required")
	}
	source, err := filepath.Abs(opts.SourceDir)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(source); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("source is not a directory: %s", source)
	}
	if opts.Channel == "" {
		opts.Channel = updater.ChannelStable
	}
	if opts.OS == "" {
		opts.OS = "windows"
	}
	if opts.Arch == "" {
		opts.Arch = "amd64"
	}
	if opts.LaunchExecutable != "" {
		if err := updater.SafeRelativePath(opts.LaunchExecutable); err != nil {
			return nil, fmt.Errorf("launch executable: %w", err)
		}
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now().UTC()
	}
	opts.Now = opts.Now.UTC()
	releaseID := opts.ProductID + "-r" + strings.ReplaceAll(opts.Version, ".", "-")
	platform := updater.Platform{OS: opts.OS, Arch: opts.Arch}

	// Work on a copy of the catalog so a failure leaves r.Catalog untouched.
	next := r.Catalog
	next.Products = append([]updater.Product(nil), r.Catalog.Products...)
	productIndex := -1
	for i := range next.Products {
		if next.Products[i].ID == opts.ProductID {
			productIndex = i
			break
		}
	}
	var product updater.Product
	if productIndex >= 0 {
		product = next.Products[productIndex]
		product.Releases = append([]updater.Release(nil), product.Releases...)
		if product.Channel != opts.Channel || product.Platform != platform {
			return nil, fmt.Errorf("product %s already targets %s/%s on channel %s; use a distinct product id for another target", product.ID, product.Platform.OS, product.Platform.Arch, product.Channel)
		}
		for _, old := range product.Releases {
			if old.Version == opts.Version || old.ID == releaseID {
				return nil, fmt.Errorf("immutable release already exists: %s %s (%s)", product.ID, opts.Version, old.ID)
			}
		}
		if opts.Name != "" {
			product.Name = opts.Name
		}
		if opts.Summary != "" {
			product.Summary = opts.Summary
		}
		if opts.Kind != "" {
			product.Kind = opts.Kind
		}
		if opts.LaunchExecutable != "" {
			product.LaunchExecutable = opts.LaunchExecutable
		}
	} else {
		name := opts.Name
		if name == "" {
			name = opts.ProductID
		}
		kind := opts.Kind
		if kind == "" {
			kind = "app"
		}
		product = updater.Product{ID: opts.ProductID, Name: name, Summary: opts.Summary, Kind: kind, Channel: opts.Channel, Platform: platform, LaunchExecutable: opts.LaunchExecutable, Releases: []updater.Release{}}
	}

	stage, err := os.MkdirTemp(r.Dir, ".publish-*")
	if err != nil {
		return nil, fmt.Errorf("create staging directory in repository: %w", err)
	}
	defer os.RemoveAll(stage)
	stagedArtifacts := filepath.Join(stage, "artifacts")
	if err := os.MkdirAll(stagedArtifacts, 0o755); err != nil {
		return nil, err
	}
	fullName := artifactName(releaseID, updater.KindFull)
	stagedFull := filepath.Join(stagedArtifacts, fullName)
	if _, digest, err := updater.PackFull(source, stagedFull); err != nil {
		return nil, fmt.Errorf("pack full archive: %w", err)
	} else {
		// Extract from the just-written ZIP, not from the live source. This
		// freezes the published bytes and proves the full archive round-trips.
		frozen := filepath.Join(stage, "frozen")
		if err := updater.ExtractFull(stagedFull, frozen); err != nil {
			return nil, fmt.Errorf("verify full extract: %w", err)
		}
		actual, entries, err := updater.SnapshotDigest(frozen)
		if err != nil {
			return nil, err
		}
		if len(entries) == 0 {
			return nil, errors.New("source directory contains no regular files")
		}
		if actual != digest {
			return nil, fmt.Errorf("source changed while packing: digest %s != %s", actual, digest)
		}
		release := updater.Release{ID: releaseID, Version: opts.Version, Channel: opts.Channel, Platform: platform, PublishedAt: opts.Now, Notes: opts.Notes, TreeDigest: actual, Files: entries}
		fullHash, fullSize, err := updater.HashFile(stagedFull)
		if err != nil {
			return nil, err
		}
		fullArtifact := updater.Artifact{ID: "full-" + releaseID, Kind: updater.KindFull, Format: updater.FormatFullZip, URL: "artifacts/" + fullName, Size: fullSize, SHA256: fullHash}
		release.Artifacts = append(release.Artifacts, fullArtifact)
		result := &PublishResult{Release: release, FullBytes: fullSize, CatalogPath: catalogPath(r.Dir)}

		// Generate from the newest previous releases by default.
		previous := append([]updater.Release(nil), product.Releases...)
		sort.SliceStable(previous, func(i, j int) bool {
			cmp, err := updater.CompareVersions(previous[i].Version, previous[j].Version)
			if err != nil {
				return previous[i].PublishedAt.After(previous[j].PublishedAt)
			}
			return cmp > 0
		})
		limit := opts.MaxDeltas
		if limit == 0 {
			limit = defaultMaxDeltas
		}
		if limit > 0 && len(previous) > limit {
			previous = previous[:limit]
		}
		moved := []string{stagedFull}
		for _, old := range previous {
			oldFull, ok := findFull(old)
			if !ok {
				return nil, fmt.Errorf("previous release %s has no full archive", old.ID)
			}
			oldFullPath, err := artifactPath(r.Dir, oldFull)
			if err != nil {
				return nil, fmt.Errorf("previous release %s: %w", old.ID, err)
			}
			baseDir := filepath.Join(stage, "base-"+old.ID)
			if err := updater.ExtractFull(oldFullPath, baseDir); err != nil {
				return nil, fmt.Errorf("extract base %s: %w", old.ID, err)
			}
			if digest, _, err := updater.SnapshotDigest(baseDir); err != nil || digest != old.TreeDigest {
				return nil, fmt.Errorf("stored full archive for %s does not match its catalog tree digest", old.ID)
			}
			deltaName := fmt.Sprintf("%s-from-%s-delta.zip", releaseID, old.ID)
			stagedDelta := filepath.Join(stagedArtifacts, deltaName)
			meta, err := updater.BuildDelta(baseDir, frozen, old.ID, releaseID, stagedDelta)
			if err != nil {
				return nil, fmt.Errorf("build delta %s -> %s: %w", old.ID, releaseID, err)
			}
			if meta.FromTreeDigest != old.TreeDigest || meta.ToTreeDigest != release.TreeDigest || meta.FromReleaseID != old.ID || meta.ToReleaseID != releaseID {
				return nil, fmt.Errorf("generated delta %s -> %s has incorrect identity", old.ID, releaseID)
			}
			// Prove the delta produces the exact frozen target before it can
			// ever enter the catalog. This is the same routine the client uses.
			deltaCheckDir := filepath.Join(stage, "delta-check-"+old.ID)
			if err := updater.ApplyDelta(baseDir, stagedDelta, deltaCheckDir, meta); err != nil {
				return nil, fmt.Errorf("verify generated delta %s -> %s: %w", old.ID, releaseID, err)
			}
			deltaHash, deltaSize, err := updater.HashFile(stagedDelta)
			if err != nil {
				return nil, err
			}
			if deltaSize >= fullSize {
				// The engine only accepts a path cheaper than full; don't
				// publish an artifact that can never be selected.
				_ = os.Remove(stagedDelta)
				result.SkippedDeltas++
				continue
			}
			release.Artifacts = append(release.Artifacts, updater.Artifact{ID: "delta-" + old.ID + "-to-" + releaseID, Kind: updater.KindDelta, Format: updater.FormatDelta, URL: "artifacts/" + deltaName, Size: deltaSize, SHA256: deltaHash, FromReleaseID: old.ID, FromTreeDigest: old.TreeDigest})
			moved = append(moved, stagedDelta)
			result.DeltaCount++
			result.DeltaBytes += deltaSize
		}
		product.Releases = append(product.Releases, release)
		if productIndex >= 0 {
			next.Products[productIndex] = product
		} else {
			next.Products = append(next.Products, product)
		}
		next.GeneratedAt = opts.Now
		for _, staged := range moved {
			dst := filepath.Join(r.Dir, "artifacts", filepath.Base(staged))
			if _, err := os.Stat(dst); err == nil {
				return nil, fmt.Errorf("artifact already exists: %s", filepath.Base(staged))
			}
			if err := os.Rename(staged, dst); err != nil {
				return nil, fmt.Errorf("commit artifact %s: %w", filepath.Base(staged), err)
			}
		}
		previousCatalog := r.Catalog
		r.Catalog = next
		if err := r.saveCatalog(); err != nil {
			r.Catalog = previousCatalog
			return nil, fmt.Errorf("commit catalog: %w", err)
		}
		result.Release = release
		return result, nil
	}
}

func artifactPath(repoDir string, artifact updater.Artifact) (string, error) {
	if err := updater.SafeRelativePath(artifact.URL); err != nil {
		return "", fmt.Errorf("invalid artifact URL: %w", err)
	}
	if !strings.HasPrefix(artifact.URL, "artifacts/") {
		return "", fmt.Errorf("artifact URL must live under artifacts/: %s", artifact.URL)
	}
	return filepath.Join(repoDir, filepath.FromSlash(artifact.URL)), nil
}

func artifactLookup(catalog updater.Catalog) map[string]updater.Artifact {
	out := make(map[string]updater.Artifact)
	for _, p := range catalog.Products {
		for _, release := range p.Releases {
			for _, artifact := range release.Artifacts {
				out[artifact.ID] = artifact
			}
		}
	}
	return out
}
