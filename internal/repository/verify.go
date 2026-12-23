package repository

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"xflyupdater/internal/updater"
)

type VerifyReport struct {
	Products          int   `json:"products"`
	Releases          int   `json:"releases"`
	Artifacts         int   `json:"artifacts"`
	FullArchives      int   `json:"fullArchives"`
	DeltaArchives     int   `json:"deltaArchives"`
	ArtifactBytes     int64 `json:"artifactBytes"`
	FullArchiveBytes  int64 `json:"fullArchiveBytes"`
	DeltaArchiveBytes int64 `json:"deltaArchiveBytes"`
	DeepChecked       bool  `json:"deepChecked"`
}

func findRelease(product updater.Product, id string) *updater.Release {
	for i := range product.Releases {
		if product.Releases[i].ID == id {
			return &product.Releases[i]
		}
	}
	return nil
}

// Verify checks structural integrity and SHA-256/size of every artifact. In
// deep mode it also extracts every full archive, applies every delta against
// its declared base archive and checks each reconstructed target tree digest.
func Verify(dir string, deep bool) (*VerifyReport, error) {
	repo, err := Open(dir)
	if err != nil {
		return nil, err
	}
	report := &VerifyReport{DeepChecked: deep}
	products := make(map[string]bool)
	releaseIDs := make(map[string]string)
	artifactIDs := make(map[string]bool)
	type deltaCheck struct {
		product  updater.Product
		target   updater.Release
		artifact updater.Artifact
		path     string
	}
	var deltas []deltaCheck
	var tempRoot string
	if deep {
		tempRoot, err = os.MkdirTemp("", "xfs-verify-*")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tempRoot)
	}
	for _, product := range repo.Catalog.Products {
		if !productIDPattern.MatchString(product.ID) || products[product.ID] {
			return nil, fmt.Errorf("invalid or duplicate product id %q", product.ID)
		}
		products[product.ID] = true
		report.Products++
		if len(product.Releases) == 0 {
			return nil, fmt.Errorf("product %s has no releases", product.ID)
		}
		extracted := make(map[string]string)
		for _, release := range product.Releases {
			key := product.ID + "/" + release.ID
			if release.ID == "" || releaseIDs[release.ID] != "" {
				return nil, fmt.Errorf("invalid or duplicate release id %q", release.ID)
			}
			releaseIDs[release.ID] = key
			if !versionPattern.MatchString(release.Version) {
				return nil, fmt.Errorf("%s has invalid version %q", key, release.Version)
			}
			if release.Channel != product.Channel || release.Platform != product.Platform {
				return nil, fmt.Errorf("%s does not match product channel/platform", key)
			}
			if updater.TreeDigest(release.Files) != release.TreeDigest {
				return nil, fmt.Errorf("%s file manifest does not match treeDigest", key)
			}
			report.Releases++
			fullCount := 0
			for _, artifact := range release.Artifacts {
				if artifact.ID == "" || artifactIDs[artifact.ID] {
					return nil, fmt.Errorf("%s has invalid or duplicate artifact id %q", key, artifact.ID)
				}
				artifactIDs[artifact.ID] = true
				if artifact.Size <= 0 || !validSHA(artifact.SHA256) {
					return nil, fmt.Errorf("%s/%s has invalid size or SHA-256", key, artifact.ID)
				}
				path, err := artifactPath(repo.Dir, artifact)
				if err != nil {
					return nil, fmt.Errorf("%s/%s: %w", key, artifact.ID, err)
				}
				hash, size, err := updater.HashFile(path)
				if err != nil {
					return nil, fmt.Errorf("%s/%s: %w", key, artifact.ID, err)
				}
				if size != artifact.Size || hash != artifact.SHA256 {
					return nil, fmt.Errorf("%s/%s failed SHA-256/size verification", key, artifact.ID)
				}
				report.Artifacts++
				report.ArtifactBytes += size
				switch artifact.Kind {
				case updater.KindFull:
					if artifact.Format != updater.FormatFullZip {
						return nil, fmt.Errorf("%s/%s has unsupported full format %q", key, artifact.ID, artifact.Format)
					}
					fullCount++
					report.FullArchives++
					report.FullArchiveBytes += size
					if deep {
						dest := filepath.Join(tempRoot, "trees", product.ID, release.ID)
						if err := updater.ExtractFull(path, dest); err != nil {
							return nil, fmt.Errorf("%s/%s extract failed: %w", key, artifact.ID, err)
						}
						digest, _, err := updater.SnapshotDigest(dest)
						if err != nil {
							return nil, err
						}
						if digest != release.TreeDigest {
							return nil, fmt.Errorf("%s full archive tree digest mismatch", key)
						}
						extracted[release.ID] = dest
					}
				case updater.KindDelta:
					if artifact.Format != updater.FormatDelta || artifact.FromReleaseID == "" || artifact.FromTreeDigest == "" {
						return nil, fmt.Errorf("%s/%s has incomplete delta metadata", key, artifact.ID)
					}
					report.DeltaArchives++
					report.DeltaArchiveBytes += size
					deltas = append(deltas, deltaCheck{product: product, target: release, artifact: artifact, path: path})
				default:
					return nil, fmt.Errorf("%s/%s has unknown kind %q", key, artifact.ID, artifact.Kind)
				}
			}
			if fullCount != 1 {
				return nil, fmt.Errorf("%s must have exactly one full archive, got %d", key, fullCount)
			}
			if deep {
				if _, ok := extracted[release.ID]; !ok {
					return nil, fmt.Errorf("%s was not extracted for deep verification", key)
				}
			}
		}
		if deep {
			// Re-examine deltas after all full targets for this product exist.
			for i := range deltas {
				dc := &deltas[i]
				if dc.product.ID != product.ID {
					continue
				}
				from := findRelease(product, dc.artifact.FromReleaseID)
				if from == nil {
					return nil, fmt.Errorf("%s/%s references unknown source %s", product.ID, dc.artifact.ID, dc.artifact.FromReleaseID)
				}
				if dc.artifact.FromTreeDigest != from.TreeDigest {
					return nil, fmt.Errorf("%s/%s source tree digest does not match source release", product.ID, dc.artifact.ID)
				}
				meta, err := updater.ReadDeltaMeta(dc.path)
				if err != nil {
					return nil, fmt.Errorf("%s/%s unreadable delta metadata: %w", product.ID, dc.artifact.ID, err)
				}
				if meta.FromReleaseID != from.ID || meta.ToReleaseID != dc.target.ID || meta.FromTreeDigest != from.TreeDigest || meta.ToTreeDigest != dc.target.TreeDigest {
					return nil, fmt.Errorf("%s/%s metadata does not match catalog", product.ID, dc.artifact.ID)
				}
				dest := filepath.Join(tempRoot, "delta-results", product.ID, dc.artifact.ID)
				if err := updater.ApplyDelta(extracted[from.ID], dc.path, dest, meta); err != nil {
					return nil, fmt.Errorf("%s/%s failed deep apply: %w", product.ID, dc.artifact.ID, err)
				}
				digest, _, err := updater.SnapshotDigest(dest)
				if err != nil {
					return nil, err
				}
				if digest != dc.target.TreeDigest {
					return nil, fmt.Errorf("%s/%s produced wrong target digest", product.ID, dc.artifact.ID)
				}
				_ = os.RemoveAll(dest)
			}
		}
	}
	return report, nil
}

type ArtifactSelection struct {
	Full   updater.Artifact   `json:"full"`
	Deltas []updater.Artifact `json:"deltas"`
}

// ArtifactsForTarget returns the downloadable full and generated deltas for a
// release. It is used by the HTTP API and by the CLI list command.
func ArtifactsForTarget(repo *Repository, productID, releaseID string) (ArtifactSelection, error) {
	product := findProduct(&repo.Catalog, productID)
	if product == nil {
		return ArtifactSelection{}, fmt.Errorf("unknown product %q", productID)
	}
	release := findRelease(*product, releaseID)
	if release == nil {
		return ArtifactSelection{}, fmt.Errorf("unknown release %q", releaseID)
	}
	full, ok := findFull(*release)
	if !ok {
		return ArtifactSelection{}, errors.New("release has no full archive")
	}
	selection := ArtifactSelection{Full: full}
	for _, artifact := range release.Artifacts {
		if artifact.Kind == updater.KindDelta {
			selection.Deltas = append(selection.Deltas, artifact)
		}
	}
	sort.Slice(selection.Deltas, func(i, j int) bool { return selection.Deltas[i].ID < selection.Deltas[j].ID })
	return selection, nil
}
