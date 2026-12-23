package realcenter

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xflyupdater/internal/updater"
)

func testArchive(t *testing.T) ([]byte, string, int64) {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dir := filepath.Join(src, "3.8.17")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "XVoice.exe"), []byte("fake exe for installer test"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("fake runtime content"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(root, "official.zip")
	if _, _, err := updater.PackFull(src, archive); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	return data, updater.HashBytes(data), int64(len(data))
}

func waitInstall(t *testing.T, c *Center) updater.ProductView {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p := c.Snapshot().Products[0]
		if p.Job != nil && !jobActive(p.Job) {
			return p
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("install did not finish: %+v", c.Snapshot())
	return updater.ProductView{}
}

func TestDownloadInstallUsesOfficialSourceShapeAndPersistsLocation(t *testing.T) {
	t.Setenv("XFLYUPDATER_DISABLE_AUTODETECT", "1")
	archive, hash, size := testArchive(t)
	gate := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		<-gate
		http.ServeContent(w, r, "XVoice.zip", time.Now(), bytes.NewReader(archive))
	}))
	defer server.Close()
	c, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c.source = InstallSource{Version: "3.8.17", URL: server.URL + "/XVoice.zip", Size: size, SHA256: hash, InnerDir: "3.8.17"}
	root := t.TempDir()
	parent := filepath.Join(root, "XVoice")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(parent, "3.8.17")
	if err := c.StartInstall("xvoice", target); err != nil {
		t.Fatal(err)
	}
	// The job is underway before the HTTP response is released.
	pending := c.Snapshot().Products[0]
	if pending.Job == nil || pending.Status != "installing" {
		t.Fatalf("install job not exposed through snapshot: %+v", pending)
	}
	if err := c.StartInstall("xvoice", filepath.Join(parent, "another")); err == nil {
		t.Fatal("second concurrent install must be rejected")
	}
	close(gate)
	p := waitInstall(t, c)
	if p.Job.State != updater.JobSuccess || p.Status != "installed" || p.InstalledVersion != "3.8.17" || p.Path != target || !p.OwnedByUpdater {
		t.Fatalf("install result: %+v", p)
	}
	if _, err := os.Stat(filepath.Join(target, "XVoice.exe")); err != nil {
		t.Fatalf("XVoice.exe was not installed at target root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.base, "downloads", "XVoice-3.8.17-official.zip")); err != nil {
		t.Fatalf("official archive cache missing: %v", err)
	}
	// A fresh process reads the saved location from disk.
	reloaded, err := New(c.base)
	if err != nil {
		t.Fatal(err)
	}
	s := reloaded.Snapshot()
	if s.SetupRequired || s.Products[0].Path != target || s.Products[0].InstalledVersion != "3.8.17" || !s.Products[0].OwnedByUpdater {
		t.Fatalf("installed location not persisted: %+v", s)
	}
	if err := reloaded.StartInstall("xvoice", filepath.Join(root, "second")); err == nil {
		t.Fatal("installing again over an installed product must be rejected")
	}
}

func TestOwnedReinstallRollbackAndUninstall(t *testing.T) {
	t.Setenv("XFLYUPDATER_DISABLE_AUTODETECT", "1")
	archive, hash, size := testArchive(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "XVoice.zip", time.Now(), bytes.NewReader(archive))
	}))
	defer server.Close()
	c, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c.source = InstallSource{Version: "3.8.17", URL: server.URL + "/XVoice.zip", Size: size, SHA256: hash, InnerDir: "3.8.17"}
	root := t.TempDir()
	parent := filepath.Join(root, "XVoice")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(parent, "3.8.17")
	if err := c.StartInstall("xvoice", target); err != nil {
		t.Fatal(err)
	}
	if p := waitInstall(t, c); p.Job.State != updater.JobSuccess || !p.OwnedByUpdater {
		t.Fatalf("setup install: %+v", p)
	}
	readme := filepath.Join(target, "readme.txt")
	marker := filepath.Join(target, "user-modified.txt")
	if err := os.WriteFile(readme, []byte("modified installation"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("remove on reinstall"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.ReinstallProduct("xvoice"); err != nil {
		t.Fatal(err)
	}
	pending := c.Snapshot().Products[0]
	if pending.Status != "installing" || pending.Job == nil || pending.Job.Mode != "reinstall" {
		t.Fatalf("reinstall progress not exposed: %+v", pending)
	}
	p := waitInstall(t, c)
	if p.Job.State != updater.JobSuccess || p.Job.Mode != "reinstall" || p.Status != "installed" || !p.OwnedByUpdater {
		t.Fatalf("reinstall result: %+v", p)
	}
	if data, _ := os.ReadFile(readme); string(data) != "fake runtime content" {
		t.Fatalf("reinstall did not restore official files: %q", data)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("reinstall should replace the old program directory")
	}
	if err := c.UpdateProduct("xvoice"); err == nil || !strings.Contains(err.Error(), "当前已是最新版本 3.8.17") {
		t.Fatalf("current release should be reported as latest, got %v", err)
	}
	// A failed replacement must leave the old installation intact.
	if err := os.WriteFile(marker, []byte("must survive failed reinstall"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.source.SHA256 = strings.Repeat("0", 64)
	if err := c.ReinstallProduct("xvoice"); err != nil {
		t.Fatal(err)
	}
	failed := waitInstall(t, c)
	if failed.Job.State != updater.JobFailed || failed.Status != "installed" || !failed.OwnedByUpdater {
		t.Fatalf("failed reinstall should preserve old install: %+v", failed)
	}
	if data, _ := os.ReadFile(marker); string(data) != "must survive failed reinstall" {
		t.Fatalf("old installation changed after failed reinstall: %q", data)
	}
	// A genuinely older owned installation is updated through the same
	// verified transactional replacement after the version check.
	c.source.SHA256 = hash
	old := c.cfg.Products["xvoice"]
	old.Version = "3.8.16"
	c.cfg.Products["xvoice"] = old
	if err := c.UpdateProduct("xvoice"); err != nil {
		t.Fatal(err)
	}
	updated := waitInstall(t, c)
	if updated.Job.State != updater.JobSuccess || updated.Job.Mode != "update" || updated.Status != "installed" || updated.InstalledVersion != "3.8.17" || updated.Job.Message != "已更新，版本 3.8.17" || !updated.OwnedByUpdater {
		t.Fatalf("update result: %+v", updated)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("update should replace the older program directory")
	}
	if err := c.UninstallProduct("xvoice"); err != nil {
		t.Fatal(err)
	}
	p = c.Snapshot().Products[0]
	if p.Status != "missing" || p.OwnedByUpdater || p.Job != nil {
		t.Fatalf("uninstall result: %+v", p)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("owned program directory still exists after uninstall")
	}
	if _, err := os.Stat(filepath.Join(c.base, "downloads", "XVoice-3.8.17-official.zip")); err != nil {
		t.Fatal("installer cache should remain available for a later reinstall")
	}
	reloaded, err := New(c.base)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := reloaded.cfg.Products["xvoice"]; exists {
		t.Fatal("uninstalled product still present in persisted config")
	}
}

func TestManuallyLocatedInstallationCannotBeUninstalledOrReinstalledByUpdater(t *testing.T) {
	t.Setenv("XFLYUPDATER_DISABLE_AUTODETECT", "1")
	dir := filepath.Join(t.TempDir(), "ExistingVoice")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "XVoice.exe"), []byte("user managed"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetLocation("xvoice", dir); err != nil {
		t.Fatal(err)
	}
	p := c.Snapshot().Products[0]
	if p.Status != "installed" || p.OwnedByUpdater {
		t.Fatalf("manual location must not be owned by updater: %+v", p)
	}
	if err := c.UninstallProduct("xvoice"); err == nil || !strings.Contains(err.Error(), "只能卸载") {
		t.Fatalf("manual installation must reject uninstall, got %v", err)
	}
	if err := c.ReinstallProduct("xvoice"); err == nil || !strings.Contains(err.Error(), "只能修复") {
		t.Fatalf("manual installation must reject reinstall, got %v", err)
	}
	if err := c.UpdateProduct("xvoice"); err == nil || !strings.Contains(err.Error(), "只能更新") {
		t.Fatalf("manual installation must reject update, got %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "XVoice.exe")); err != nil || string(data) != "user managed" {
		t.Fatalf("manual installation was modified: %q %v", data, err)
	}
}

func TestInstallRejectsNonEmptyDirectoryAndBadDigest(t *testing.T) {
	t.Setenv("XFLYUPDATER_DISABLE_AUTODETECT", "1")
	archive, _, size := testArchive(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "XVoice.zip", time.Now(), bytes.NewReader(archive))
	}))
	defer server.Close()
	c, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c.source = InstallSource{Version: "3.8.17", URL: server.URL + "/XVoice.zip", Size: size, SHA256: strings.Repeat("0", 64), InnerDir: "3.8.17"}
	nonEmpty := filepath.Join(t.TempDir(), "used")
	if err := os.MkdirAll(nonEmpty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("do not overwrite"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.StartInstall("xvoice", nonEmpty); err == nil {
		t.Fatal("non-empty target directory must be rejected")
	}
	if data, _ := os.ReadFile(filepath.Join(nonEmpty, "keep.txt")); string(data) != "do not overwrite" {
		t.Fatal("existing user file changed")
	}
	parent := filepath.Join(t.TempDir(), "XVoice")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(parent, "3.8.17")
	if err := c.StartInstall("xvoice", target); err != nil {
		t.Fatal(err)
	}
	p := waitInstall(t, c)
	if p.Job.State != updater.JobFailed || p.Status != "install_failed" || !strings.Contains(p.Job.Message, "SHA-256") {
		t.Fatalf("bad digest should fail before extraction: %+v", p)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("failed install must not create target directory")
	}
	if _, err := os.Stat(filepath.Join(c.base, "downloads", "XVoice-3.8.17-official.zip.part")); !os.IsNotExist(err) {
		t.Fatal("downloaded bytes with bad digest should be removed")
	}
}

// TestOfficialLiveDownload performs a real download from the official XVoice
// link. It is opt-in because it transfers about 64 MB over the network.
func TestOfficialLiveDownload(t *testing.T) {
	if os.Getenv("XFLYUPDATER_LIVE_DOWNLOAD") != "1" {
		t.Skip("set XFLYUPDATER_LIVE_DOWNLOAD=1 to exercise the official XVoice download")
	}
	t.Setenv("XFLYUPDATER_DISABLE_AUTODETECT", "1")
	c, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(t.TempDir(), "XVoice")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(parent, "3.8.17")
	if err := c.StartInstall("xvoice", target); err != nil {
		t.Fatal(err)
	}
	var maxProgress float64
	var sawDownloading, sawVerifying bool
	deadline := time.Now().Add(6 * time.Minute)
	for time.Now().Before(deadline) {
		p := c.Snapshot().Products[0]
		if p.Job != nil {
			if p.Job.State == updater.JobDownloading {
				sawDownloading = true
				if p.Job.Progress > maxProgress {
					maxProgress = p.Job.Progress
				}
			}
			if p.Job.State == updater.JobVerifying {
				sawVerifying = true
			}
			if !jobActive(p.Job) {
				if p.Job.State != updater.JobSuccess || p.Status != "installed" || p.InstalledVersion != "3.8.17" {
					t.Fatalf("official install failed: %+v", p)
				}
				if _, err := os.Stat(filepath.Join(target, "XVoice.exe")); err != nil {
					t.Fatalf("installed executable missing: %v", err)
				}
				t.Logf("official XVoice installed: stages downloading=%v verifying=%v maxReportedProgress=%.3f bytes=%d path=%s", sawDownloading, sawVerifying, maxProgress, p.Job.BytesDone, target)
				return
			}
			if p.Job.Progress > maxProgress {
				maxProgress = p.Job.Progress
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("official install timed out: %+v", c.Snapshot())
}
