package repository

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"xflyupdater/internal/updater"
)

type CheckStep struct {
	ArtifactID    string `json:"artifactId"`
	Kind          string `json:"kind"`
	FromReleaseID string `json:"fromReleaseId,omitempty"`
	ToReleaseID   string `json:"toReleaseId"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	URL           string `json:"url"`
}

// CheckResponse is the server's recommendation. It never downloads or applies
// anything; a future client remains responsible for verifying hashes, staging
// and health checks.
type CheckResponse struct {
	Product          string           `json:"product"`
	Channel          string           `json:"channel"`
	Platform         updater.Platform `json:"platform"`
	CurrentVersion   string           `json:"currentVersion,omitempty"`
	CurrentReleaseID string           `json:"currentReleaseId,omitempty"`
	LatestVersion    string           `json:"latestVersion"`
	LatestReleaseID  string           `json:"latestReleaseId"`
	UpdateAvailable  bool             `json:"updateAvailable"`
	Reason           string           `json:"reason"`
	Mode             string           `json:"mode,omitempty"`
	DownloadBytes    int64            `json:"downloadBytes,omitempty"`
	FullBytes        int64            `json:"fullBytes,omitempty"`
	SavedBytes       int64            `json:"savedBytes,omitempty"`
	SavedPercent     int              `json:"savedPercent,omitempty"`
	Steps            []CheckStep      `json:"steps,omitempty"`
	Full             updater.Artifact `json:"full"`
}

type ProductSummary struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Summary       string           `json:"summary,omitempty"`
	Kind          string           `json:"kind"`
	Channel       string           `json:"channel"`
	Platform      updater.Platform `json:"platform"`
	LatestVersion string           `json:"latestVersion,omitempty"`
	Versions      []string         `json:"versions"`
}

type apiHandler struct {
	dir          string
	maxDeltaHops int
	logger       *log.Logger
}

// NewHTTPHandler serves one on-disk repository. Catalog reads happen per
// request, so publishing a new version with the CLI is visible immediately
// without restarting the server. Artifacts are immutable and content-addressed
// in the catalog; Range requests support resumable downloads.
func NewHTTPHandler(dir string, maxDeltaHops int, logger *log.Logger) http.Handler {
	if maxDeltaHops <= 0 {
		maxDeltaHops = 4
	}
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	h := &apiHandler{dir: dir, maxDeltaHops: maxDeltaHops, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", h.health)
	mux.HandleFunc("/api/v1", h.index)
	mux.HandleFunc("/api/v1/check", h.check)
	mux.HandleFunc("/api/v1/products", h.products)
	mux.HandleFunc("/api/v1/catalog", h.catalog)
	mux.HandleFunc("/api/v1/artifacts/", h.artifact)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeAPIError(w, http.StatusNotFound, "not_found", "unknown endpoint")
	})
	return h.withLogging(mux)
}

func (h *apiHandler) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		h.logger.Printf("%s %s %s", r.Method, r.URL.RequestURI(), time.Since(start).Round(time.Millisecond))
	})
}

func (h *apiHandler) repo(w http.ResponseWriter) (*Repository, bool) {
	repo, err := Open(h.dir)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "repository_unavailable", err.Error())
		return nil, false
	}
	return repo, true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func requireGET(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET or HEAD")
		return false
	}
	return true
}

func (h *apiHandler) health(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	repo, ok := h.repo(w)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "products": len(repo.Catalog.Products), "generatedAt": repo.Catalog.GeneratedAt})
}

func (h *apiHandler) index(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"service": "xfs-release-service", "apiVersion": 1,
		"endpoints": []string{"/healthz", "/api/v1/products", "/api/v1/catalog", "/api/v1/check?product=xvoice&version=3.8.16", "/api/v1/artifacts/{artifactId}"},
	})
}

func latestFor(product updater.Product) *updater.Release {
	var latest *updater.Release
	for i := range product.Releases {
		release := &product.Releases[i]
		if release.Channel != product.Channel || release.Platform != product.Platform {
			continue
		}
		if latest == nil {
			latest = release
			continue
		}
		if cmp, err := updater.CompareVersions(release.Version, latest.Version); err == nil && cmp > 0 {
			latest = release
		}
	}
	return latest
}

func (h *apiHandler) products(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	repo, ok := h.repo(w)
	if !ok {
		return
	}
	out := make([]ProductSummary, 0, len(repo.Catalog.Products))
	for _, product := range repo.Catalog.Products {
		summary := ProductSummary{ID: product.ID, Name: product.Name, Summary: product.Summary, Kind: product.Kind, Channel: product.Channel, Platform: product.Platform, Versions: []string{}}
		if latest := latestFor(product); latest != nil {
			summary.LatestVersion = latest.Version
		}
		for _, release := range product.Releases {
			summary.Versions = append(summary.Versions, release.Version)
		}
		out = append(out, summary)
	}
	writeJSON(w, http.StatusOK, map[string]any{"products": out})
}

func (h *apiHandler) catalog(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	repo, ok := h.repo(w)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, repo.Catalog)
}

func artifactURL(id string) string { return "/api/v1/artifacts/" + id }

func toStep(artifact updater.Artifact, toReleaseID string) CheckStep {
	return CheckStep{ArtifactID: artifact.ID, Kind: artifact.Kind, FromReleaseID: artifact.FromReleaseID, ToReleaseID: toReleaseID, Size: artifact.Size, SHA256: artifact.SHA256, URL: artifactURL(artifact.ID)}
}

func targetForArtifact(product updater.Product, artifactID string) string {
	for _, release := range product.Releases {
		for _, artifact := range release.Artifacts {
			if artifact.ID == artifactID {
				return release.ID
			}
		}
	}
	return ""
}

// cheapestDelta mirrors the client's bounded-hop shortest path rule. Only
// paths strictly cheaper than downloading full are recommended.
func (h *apiHandler) cheapestDelta(product updater.Product, from, target updater.Release, fullBytes int64) []updater.Artifact {
	type node struct {
		releaseID string
		cost      int64
		path      []updater.Artifact
	}
	frontier := []node{{releaseID: from.ID}}
	best := map[string]int64{from.ID: 0}
	var answer []updater.Artifact
	var answerCost int64 = -1
	for hop := 0; hop < h.maxDeltaHops; hop++ {
		var next []node
		for _, cur := range frontier {
			for _, candidate := range product.Releases {
				to := candidate
				if to.Channel != product.Channel || to.Platform != product.Platform {
					continue
				}
				for _, artifact := range to.Artifacts {
					if artifact.Kind != updater.KindDelta || artifact.Format != updater.FormatDelta || artifact.FromReleaseID != cur.releaseID {
						continue
					}
					source := findRelease(product, artifact.FromReleaseID)
					if source == nil || source.TreeDigest != artifact.FromTreeDigest {
						continue
					}
					cost := cur.cost + artifact.Size
					if cost <= 0 || cost >= fullBytes {
						continue
					}
					path := append(append([]updater.Artifact(nil), cur.path...), artifact)
					if to.ID == target.ID {
						if answerCost < 0 || cost < answerCost {
							answerCost = cost
							answer = path
						}
						continue
					}
					if old, seen := best[to.ID]; seen && old <= cost {
						continue
					}
					best[to.ID] = cost
					next = append(next, node{releaseID: to.ID, cost: cost, path: path})
				}
			}
		}
		frontier = next
	}
	return answer
}

func (h *apiHandler) check(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	repo, ok := h.repo(w)
	if !ok {
		return
	}
	query := r.URL.Query()
	productID := strings.TrimSpace(query.Get("product"))
	if productID == "" {
		writeAPIError(w, http.StatusBadRequest, "missing_product", "query parameter product is required")
		return
	}
	product := findProduct(&repo.Catalog, productID)
	if product == nil {
		writeAPIError(w, http.StatusNotFound, "unknown_product", "no such product")
		return
	}
	channel := query.Get("channel")
	if channel == "" {
		channel = product.Channel
	}
	platform := query.Get("platform")
	if platform == "" {
		platform = product.Platform.OS + "/" + product.Platform.Arch
	}
	if channel != product.Channel || platform != product.Platform.OS+"/"+product.Platform.Arch {
		writeAPIError(w, http.StatusNotFound, "unknown_target", "no release for requested channel/platform")
		return
	}
	latest := latestFor(*product)
	if latest == nil {
		writeAPIError(w, http.StatusNotFound, "no_release", "product has no release")
		return
	}
	full, found := findFull(*latest)
	if !found {
		writeAPIError(w, http.StatusInternalServerError, "incomplete_catalog", "latest release has no full archive")
		return
	}
	fullView := full
	fullView.URL = artifactURL(full.ID)
	response := CheckResponse{Product: product.ID, Channel: channel, Platform: product.Platform, LatestVersion: latest.Version, LatestReleaseID: latest.ID, FullBytes: full.Size, Full: fullView}
	version := strings.TrimSpace(strings.TrimPrefix(query.Get("version"), "v"))
	digest := strings.TrimSpace(query.Get("treeDigest"))
	setFull := func(reason string, available bool) {
		response.UpdateAvailable = available
		response.Reason = reason
		if available {
			response.Mode = updater.KindFull
			response.DownloadBytes = full.Size
			step := toStep(full, latest.ID)
			response.Steps = []CheckStep{step}
		}
	}
	if version == "" {
		setFull("not_installed", true)
		writeJSON(w, http.StatusOK, response)
		return
	}
	cmp, err := updater.CompareVersions(version, latest.Version)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_version", "version must be dotted numeric")
		return
	}
	response.CurrentVersion = version
	if cmp > 0 {
		response.UpdateAvailable = false
		response.Reason = "newer_than_catalog"
		writeJSON(w, http.StatusOK, response)
		return
	}
	if cmp == 0 {
		if digest == "" || digest == latest.TreeDigest {
			response.CurrentReleaseID = latest.ID
			response.UpdateAvailable = false
			response.Reason = "up_to_date"
		} else {
			response.CurrentReleaseID = latest.ID
			setFull("repair", true)
			response.Steps[0].FromReleaseID = latest.ID
		}
		writeJSON(w, http.StatusOK, response)
		return
	}
	var from *updater.Release
	for i := range product.Releases {
		release := &product.Releases[i]
		if release.Version == version && release.Channel == channel && release.Platform == product.Platform {
			from = release
			break
		}
	}
	if from == nil {
		setFull("unknown_base", true)
		writeJSON(w, http.StatusOK, response)
		return
	}
	response.CurrentReleaseID = from.ID
	if digest != "" && digest != from.TreeDigest {
		setFull("tree_digest_mismatch", true)
		response.Steps[0].FromReleaseID = from.ID
		writeJSON(w, http.StatusOK, response)
		return
	}
	if path := h.cheapestDelta(*product, *from, *latest, full.Size); len(path) > 0 {
		response.UpdateAvailable = true
		response.Reason = "delta"
		response.Mode = updater.KindDelta
		for _, artifact := range path {
			step := toStep(artifact, targetForArtifact(*product, artifact.ID))
			response.Steps = append(response.Steps, step)
			response.DownloadBytes += artifact.Size
		}
		response.SavedBytes = full.Size - response.DownloadBytes
		response.SavedPercent = int(float64(response.SavedBytes)*100/float64(full.Size) + 0.5)
		writeJSON(w, http.StatusOK, response)
		return
	}
	setFull("full_only", true)
	response.Steps[0].FromReleaseID = from.ID
	writeJSON(w, http.StatusOK, response)
}

func (h *apiHandler) artifact(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/artifacts/")
	if id == "" || strings.Contains(id, "/") {
		writeAPIError(w, http.StatusNotFound, "artifact_not_found", "invalid artifact id")
		return
	}
	repo, ok := h.repo(w)
	if !ok {
		return
	}
	artifact, exists := artifactLookup(repo.Catalog)[id]
	if !exists {
		writeAPIError(w, http.StatusNotFound, "artifact_not_found", "no such artifact")
		return
	}
	path, err := artifactPath(repo.Dir, artifact)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "invalid_artifact_path", err.Error())
		return
	}
	file, err := os.Open(path)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "artifact_missing", "artifact file is missing on disk")
		return
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != artifact.Size {
		writeAPIError(w, http.StatusInternalServerError, "artifact_corrupt", "artifact size does not match catalog")
		return
	}
	etag := `"` + artifact.SHA256 + `"`
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, id))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Artifact-SHA256", artifact.SHA256)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	http.ServeContent(w, r, filepath.Base(path), stat.ModTime(), file)
}
