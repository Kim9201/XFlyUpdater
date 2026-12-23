package repository_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xflyupdater/internal/repository"
	"xflyupdater/internal/updater"
)

func writeTree(t *testing.T, dir string, files map[string][]byte) {
	t.Helper()
	for name, data := range files {
		dst := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func publishFixture(t *testing.T) (string, *repository.Repository) {
	t.Helper()
	root := t.TempDir()
	repoDir := filepath.Join(root, "repo")
	repo, err := repository.Init(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	stable := make([]byte, 192*1024)
	_, _ = rand.New(rand.NewSource(7)).Read(stable)
	v1 := filepath.Join(root, "v1")
	v2 := filepath.Join(root, "v2")
	v3 := filepath.Join(root, "v3")
	writeTree(t, v1, map[string][]byte{
		"app/client.txt":    []byte("xfs-client 1.0.0\n"),
		"resources/big.bin": stable,
		"docs/old.txt":      []byte("removed later\n"),
	})
	writeTree(t, v2, map[string][]byte{
		"app/client.txt":    []byte("xfs-client 1.1.0\nnew flight plan\n"),
		"resources/big.bin": stable,
		"docs/new.txt":      []byte("new guide\n"),
	})
	writeTree(t, v3, map[string][]byte{
		"app/client.txt":    []byte("xfs-client 1.2.0\nnew flight plan\nweather radar\n"),
		"resources/big.bin": stable,
		"docs/new.txt":      []byte("new guide\nupdated\n"),
	})
	base := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)
	for i, item := range []struct{ version, dir string }{{"1.0.0", v1}, {"1.1.0", v2}, {"1.2.0", v3}} {
		result, err := repo.Publish(repository.PublishOptions{
			ProductID: "xfs-client", Name: "xfs-client", Summary: "pilot client", Kind: "client", LaunchExecutable: "app/client.txt",
			Version: item.version, SourceDir: item.dir, Channel: "stable", OS: "windows", Arch: "amd64", MaxDeltas: 5, Now: base.Add(time.Duration(i) * time.Hour),
		})
		if err != nil {
			t.Fatalf("publish %s: %v", item.version, err)
		}
		if result.FullBytes == 0 {
			t.Fatalf("publish %s produced no full archive", item.version)
		}
	}
	return repoDir, repo
}

func TestPublishDeltaVerifyAndImmutability(t *testing.T) {
	repoDir, repo := publishFixture(t)
	if len(repo.Catalog.Products) != 1 {
		t.Fatalf("products=%d", len(repo.Catalog.Products))
	}
	product := repo.Catalog.Products[0]
	if len(product.Releases) != 3 {
		t.Fatalf("releases=%d", len(product.Releases))
	}
	if product.LaunchExecutable != "app/client.txt" {
		t.Fatalf("launch executable not preserved: %q", product.LaunchExecutable)
	}
	// v1→v2 and v2→v3 each get a direct delta; v3 also gets a delta from v1.
	seen := map[string]bool{}
	for index, release := range product.Releases {
		fullCount, deltaCount := 0, 0
		for _, a := range release.Artifacts {
			if a.Kind == updater.KindFull {
				fullCount++
			} else if a.Kind == updater.KindDelta {
				deltaCount++
				seen[a.FromReleaseID+"->"+release.ID] = true
				if a.Size <= 0 || a.Size >= 64*1024 {
					t.Fatalf("small text delta should be much smaller than the random full payload: %+v", a)
				}
			}
		}
		if fullCount != 1 || (index > 0 && deltaCount == 0) {
			t.Fatalf("%s full=%d delta=%d", release.ID, fullCount, deltaCount)
		}
	}
	for _, key := range []string{"xfs-client-r1-0-0->xfs-client-r1-1-0", "xfs-client-r1-1-0->xfs-client-r1-2-0", "xfs-client-r1-0-0->xfs-client-r1-2-0"} {
		if !seen[key] {
			t.Fatalf("missing generated delta %s (have %v)", key, seen)
		}
	}
	// Catalog file on disk is readable by a fresh process and preserves order.
	reopened, err := repository.Open(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.Catalog.Products[0].Releases) != 3 {
		t.Fatal("catalog did not persist releases")
	}
	// Same version cannot be published twice and the old catalog stays intact.
	before, _ := os.ReadFile(filepath.Join(repoDir, "catalog.json"))
	if _, err := repo.Publish(repository.PublishOptions{ProductID: "xfs-client", Version: "1.1.0", SourceDir: t.TempDir()}); err == nil {
		t.Fatal("republishing an existing version must fail")
	}
	after, _ := os.ReadFile(filepath.Join(repoDir, "catalog.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("rejected republish modified the catalog")
	}
	report, err := repository.Verify(repoDir, true)
	if err != nil {
		t.Fatalf("deep verify: %v", err)
	}
	if report.Products != 1 || report.Releases != 3 || report.FullArchives != 3 || report.DeltaArchives != 3 || !report.DeepChecked {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.DeltaArchiveBytes >= report.FullArchiveBytes {
		t.Fatalf("generated deltas should be smaller overall: %+v", report)
	}
}

func TestVerifyDetectsTamperedArtifact(t *testing.T) {
	repoDir, repo := publishFixture(t)
	full, err := repository.ArtifactsForTarget(repo, "xfs-client", "xfs-client-r1-2-0")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repoDir, filepath.FromSlash(full.Full.URL))
	data, _ := os.ReadFile(path)
	data[len(data)/2] ^= 0xff
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Verify(repoDir, false); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("tampered artifact must fail verification, got %v", err)
	}
}

func getBody(t *testing.T, method, url string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func decodeCheck(t *testing.T, body []byte) repository.CheckResponse {
	t.Helper()
	var out repository.CheckResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode check: %v\n%s", err, body)
	}
	return out
}

func TestHTTPCheckArtifactsAndRange(t *testing.T) {
	repoDir, _ := publishFixture(t)
	server := httptest.NewServer(repository.NewHTTPHandler(repoDir, 4, nil))
	defer server.Close()

	resp, body := getBody(t, "GET", server.URL+"/healthz", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"status": "ok"`) {
		t.Fatalf("health: %d %s", resp.StatusCode, body)
	}
	// Older installed release: the API recommends a cheaper delta path.
	resp, body = getBody(t, "GET", server.URL+"/api/v1/check?product=xfs-client&version=1.0.0", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("check status=%d %s", resp.StatusCode, body)
	}
	check := decodeCheck(t, body)
	if !check.UpdateAvailable || check.Mode != updater.KindDelta || check.LatestVersion != "1.2.0" || check.Reason != "delta" || len(check.Steps) == 0 {
		t.Fatalf("unexpected check: %+v", check)
	}
	if check.DownloadBytes <= 0 || check.DownloadBytes >= check.FullBytes || check.SavedBytes != check.FullBytes-check.DownloadBytes || check.SavedPercent <= 0 {
		t.Fatalf("bad recommendation amounts: %+v", check)
	}
	if check.Full.URL != "/api/v1/artifacts/"+check.Full.ID {
		t.Fatalf("full URL should point at API: %q", check.Full.URL)
	}
	// Download every recommended step and verify its advertised identity.
	for _, step := range check.Steps {
		r, data := getBody(t, "GET", server.URL+step.URL, nil)
		sum := sha256.Sum256(data)
		if r.StatusCode != 200 || int64(len(data)) != step.Size || hex.EncodeToString(sum[:]) != step.SHA256 {
			t.Fatalf("step %s: status=%d bytes=%d want=%d hash=%x want=%s", step.ArtifactID, r.StatusCode, len(data), step.Size, sum, step.SHA256)
		}
		if r.Header.Get("X-Artifact-SHA256") != step.SHA256 || r.Header.Get("ETag") != `"`+step.SHA256+`"` {
			t.Fatalf("missing integrity headers for %s", step.ArtifactID)
		}
	}
	// Full download itself must have the advertised digest and size.
	r, data := getBody(t, "GET", server.URL+check.Full.URL, nil)
	sum := sha256.Sum256(data)
	if r.StatusCode != 200 || int64(len(data)) != check.Full.Size || hex.EncodeToString(sum[:]) != check.Full.SHA256 {
		t.Fatalf("full download mismatch: %d %d", r.StatusCode, len(data))
	}
	// Range requests support resumable downloads.
	r, part := getBody(t, "GET", server.URL+check.Full.URL, map[string]string{"Range": "bytes=100-355"})
	if r.StatusCode != http.StatusPartialContent || len(part) != 256 || !bytes.Equal(part, data[100:356]) {
		t.Fatalf("range: status=%d len=%d", r.StatusCode, len(part))
	}
	if r.Header.Get("Content-Range") == "" {
		t.Fatal("206 response lacks Content-Range")
	}
	r, _ = getBody(t, "GET", server.URL+check.Full.URL, map[string]string{"If-None-Match": `"` + check.Full.SHA256 + `"`})
	if r.StatusCode != http.StatusNotModified {
		t.Fatalf("ETag revalidation status=%d", r.StatusCode)
	}
	r, _ = getBody(t, "HEAD", server.URL+check.Full.URL, nil)
	if r.StatusCode != 200 || len(r.Header.Get("Content-Length")) == 0 {
		t.Fatalf("HEAD status=%d headers=%v", r.StatusCode, r.Header)
	}
	// Latest version: no update. Same version with a wrong local tree digest:
	// full repair. Newer local build: no downgrade.
	check = decodeCheck(t, mustBody(t, server.URL+"/api/v1/check?product=xfs-client&version=1.2.0"))
	if check.UpdateAvailable || check.Reason != "up_to_date" {
		t.Fatalf("latest should be current: %+v", check)
	}
	check = decodeCheck(t, mustBody(t, server.URL+"/api/v1/check?product=xfs-client&version=1.2.0&treeDigest=deadbeef"))
	if !check.UpdateAvailable || check.Mode != updater.KindFull || check.Reason != "repair" {
		t.Fatalf("corrupt latest should recommend full repair: %+v", check)
	}
	check = decodeCheck(t, mustBody(t, server.URL+"/api/v1/check?product=xfs-client&version=9.0.0"))
	if check.UpdateAvailable || check.Reason != "newer_than_catalog" {
		t.Fatalf("newer local version must not downgrade: %+v", check)
	}
	check = decodeCheck(t, mustBody(t, server.URL+"/api/v1/check?product=xfs-client&version=0.9"))
	if !check.UpdateAvailable || check.Mode != updater.KindFull || check.Reason != "unknown_base" {
		t.Fatalf("unknown base should fall back to full: %+v", check)
	}
	check = decodeCheck(t, mustBody(t, server.URL+"/api/v1/check?product=xfs-client"))
	if !check.UpdateAvailable || check.Mode != updater.KindFull || check.Reason != "not_installed" {
		t.Fatalf("missing version should mean fresh install: %+v", check)
	}
	check = decodeCheck(t, mustBody(t, server.URL+"/api/v1/check?product=xfs-client&version=1.0.0&treeDigest=deadbeef"))
	if !check.UpdateAvailable || check.Mode != updater.KindFull || check.Reason != "tree_digest_mismatch" {
		t.Fatalf("wrong installed tree must skip delta: %+v", check)
	}
	for _, tc := range []struct {
		url  string
		code int
	}{
		{"/api/v1/check?product=nope&version=1.0.0", 404},
		{"/api/v1/check?product=xfs-client&version=abc", 400},
		{"/api/v1/check?product=xfs-client&version=1.0.0&platform=linux/amd64", 404},
		{"/api/v1/artifacts/nope", 404},
		{"/api/v1/nope", 404},
	} {
		r, _ := getBody(t, "GET", server.URL+tc.url, nil)
		if r.StatusCode != tc.code {
			t.Errorf("%s status=%d want %d", tc.url, r.StatusCode, tc.code)
		}
	}
	r, _ = getBody(t, "POST", server.URL+"/api/v1/check?product=xfs-client", nil)
	if r.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST status=%d", r.StatusCode)
	}
	// Products summary is derived from the same catalog.
	r, listing := getBody(t, "GET", server.URL+"/api/v1/products", nil)
	if r.StatusCode != 200 || !strings.Contains(string(listing), `"latestVersion": "1.2.0"`) {
		t.Fatalf("products: %d %s", r.StatusCode, listing)
	}
	_, catalogBody := getBody(t, "GET", server.URL+"/api/v1/catalog", nil)
	var served updater.Catalog
	if err := json.Unmarshal(catalogBody, &served); err != nil || len(served.Products) != 1 {
		t.Fatalf("catalog endpoint invalid: %v", err)
	}
}

func mustBody(t *testing.T, url string) []byte {
	t.Helper()
	resp, body := getBody(t, "GET", url, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", url, resp.StatusCode, body)
	}
	return body
}
