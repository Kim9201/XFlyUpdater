package updater_test

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xflyupdater/internal/demo"
	"xflyupdater/internal/updater"
)

func TestMain(m *testing.M) {
	if os.Getenv("XFS_UPDATER_TEST_HELPER") == "1" {
		time.Sleep(350 * time.Millisecond)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestCompareVersionsNumerically(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"3.8.17", "3.8.16", 1},
		{"0.15.170", "0.15.46", 1},
		{"0.15.34", "0.15.170", -1},
		{"1.4.2", "1.4.2", 0},
		{"1.4", "1.4.0", 0},
	}
	for _, tc := range cases {
		got, err := updater.CompareVersions(tc.a, tc.b)
		if err != nil || got != tc.want {
			t.Fatalf("CompareVersions(%q,%q) = %d, %v; want %d", tc.a, tc.b, got, err, tc.want)
		}
	}
	if _, err := updater.CompareVersions("1.x", "1.0"); err == nil {
		t.Fatal("non-numeric version should be rejected")
	}
}

func openDemo(t *testing.T, opts updater.Options) (*updater.Manager, string) {
	t.Helper()
	root := t.TempDir()
	if err := demo.Reset(root); err != nil {
		t.Fatalf("build demo: %v", err)
	}
	opts.Demo = true
	m, err := updater.Open(root, opts)
	if err != nil {
		t.Fatalf("open manager: %v", err)
	}
	return m, root
}

func waitJob(t *testing.T, m *updater.Manager, productID string) updater.JobView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, p := range m.Snapshot().Products {
			if p.ID != productID || p.Job == nil {
				continue
			}
			switch p.Job.State {
			case updater.JobSuccess, updater.JobFailed, updater.JobRolledBack:
				return *p.Job
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s job", productID)
	return updater.JobView{}
}

func productByID(t *testing.T, s updater.Snapshot, id string) updater.ProductView {
	t.Helper()
	for _, p := range s.Products {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("missing product %s", id)
	return updater.ProductView{}
}

func TestDemoPlansPreferDeltaForOwnedProduct(t *testing.T) {
	m, _ := openDemo(t, updater.Options{})
	s := m.Snapshot()
	if len(s.Products) != 1 {
		t.Fatalf("products = %d, want 1 owned product", len(s.Products))
	}
	for _, id := range []string{"xvoice"} {
		p := productByID(t, s, id)
		if p.Status != "available" || p.Plan == nil {
			t.Fatalf("%s should have a plan: %+v", id, p)
		}
		if p.Plan.Mode != updater.KindDelta || len(p.Plan.Steps) != 1 || p.Plan.Steps[0].Kind != updater.KindDelta {
			t.Fatalf("%s should prefer a direct delta: %+v", id, p.Plan)
		}
		if p.Plan.DownloadBytes >= p.Plan.FullBytes || p.Plan.SavedBytes <= 0 || p.Plan.SavedPercent <= 0 {
			t.Fatalf("%s delta should be smaller than full: %+v", id, p.Plan)
		}
		t.Logf("%s %s→%s: delta=%d full=%d saved=%d%%", id, p.InstalledVersion, p.LatestVersion, p.Plan.DownloadBytes, p.Plan.FullBytes, p.Plan.SavedPercent)
	}
}

func TestDeltaUpdateProducesVerifiedTarget(t *testing.T) {
	m, root := openDemo(t, updater.Options{})
	start, err := m.StartUpdate("xvoice")
	if err != nil {
		t.Fatal(err)
	}
	if start.ID == "" {
		t.Fatal("missing job id")
	}
	job := waitJob(t, m, "xvoice")
	if job.State != updater.JobSuccess {
		t.Fatalf("job = %+v", job)
	}
	if job.Mode != updater.KindDelta || job.UsedFallback {
		t.Fatalf("expected primary delta path, got %+v", job)
	}
	s := m.Snapshot()
	p := productByID(t, s, "xvoice")
	if p.InstalledVersion != "3.8.17" || p.Status != "latest" || p.Plan != nil {
		t.Fatalf("after update: %+v", p)
	}
	if s.Busy {
		t.Fatal("manager still busy after terminal job")
	}
	stateBytes, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = stateBytes
	// Starting again must refuse, rather than re-install the same release.
	if _, err := m.StartUpdate("xvoice"); err == nil {
		t.Fatal("already-current product should not start a job")
	}
	// Ensure the previous version directory was preserved as rollback history.
	matches, _ := filepath.Glob(filepath.Join(root, "apps", "xvoice", "releases", "*", "files", "app", "xvoice.client.txt"))
	if len(matches) < 2 {
		t.Fatalf("expected both old and new release directories, got %v", matches)
	}
	foundOld := false
	foundNew := false
	for _, f := range matches {
		data, _ := os.ReadFile(f)
		if strings.Contains(string(data), "客户端 3.8.16") {
			foundOld = true
		}
		if strings.Contains(string(data), "客户端 3.8.17") {
			foundNew = true
		}
	}
	if !foundOld || !foundNew {
		t.Fatalf("old or new payload missing (old=%v new=%v)", foundOld, foundNew)
	}
}

func TestBadDeltaFallsBackToFull(t *testing.T) {
	m, root := openDemo(t, updater.Options{})
	s := m.Snapshot()
	plan := productByID(t, s, "xvoice").Plan
	if plan == nil || plan.Mode != updater.KindDelta {
		t.Fatal("demo should start with a delta plan")
	}
	var deltaURL string
	raw, err := os.ReadFile(filepath.Join(root, "repository", "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Locate the delta artifact selected by the plan without relying on
	// unexported engine state.
	var cat updater.Catalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		t.Fatal(err)
	}
	for _, p := range cat.Products {
		if p.ID != "xvoice" {
			continue
		}
		for _, r := range p.Releases {
			for _, a := range r.Artifacts {
				if a.ID == plan.Steps[0].ArtifactID {
					deltaURL = a.URL
				}
			}
		}
	}
	if deltaURL == "" {
		t.Fatal("delta artifact not found")
	}
	artifactPath := filepath.Join(root, "repository", filepath.FromSlash(deltaURL))
	data, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 0xff
	if err := os.WriteFile(artifactPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartUpdate("xvoice"); err != nil {
		t.Fatal(err)
	}
	job := waitJob(t, m, "xvoice")
	if job.State != updater.JobSuccess || job.Mode != updater.KindFull || !job.UsedFallback {
		t.Fatalf("bad delta should fall back to full successfully: %+v", job)
	}
	p := productByID(t, m.Snapshot(), "xvoice")
	if p.InstalledVersion != "3.8.17" {
		t.Fatalf("installed version = %s", p.InstalledVersion)
	}
}

func TestFailedHealthCheckRollsBack(t *testing.T) {
	opts := updater.Options{HealthCheck: func(stagedDir string, target updater.Release) error {
		if target.Version == "3.8.17" {
			return os.ErrInvalid
		}
		return nil
	}}
	m, _ := openDemo(t, opts)
	if _, err := m.StartUpdate("xvoice"); err != nil {
		t.Fatal(err)
	}
	job := waitJob(t, m, "xvoice")
	if job.State != updater.JobRolledBack {
		t.Fatalf("health failure should roll back: %+v", job)
	}
	p := productByID(t, m.Snapshot(), "xvoice")
	if p.InstalledVersion != "3.8.16" {
		t.Fatalf("rollback should keep old active version, got %s", p.InstalledVersion)
	}
	if p.Plan == nil || p.Plan.Mode != updater.KindDelta {
		t.Fatalf("after rollback the user should be able to retry: %+v", p.Plan)
	}
}

func TestTamperedInstalledTreeForcesFullRepair(t *testing.T) {
	m, root := openDemo(t, updater.Options{})
	path := filepath.Join(root, "apps", "xvoice", "releases", "xvoice-r3-8-16-seed", "files", "config", "audio.txt")
	if err := os.WriteFile(path, []byte("locally edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.RefreshChecks(); err != nil {
		t.Fatal(err)
	}
	plan := productByID(t, m.Snapshot(), "xvoice").Plan
	if plan == nil || plan.Mode != updater.KindFull {
		t.Fatalf("tampered base must not be used for a delta: %+v", plan)
	}
}

func TestZipSlipIsRejected(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.zip")
	f, err := os.Create(bad)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("../escaped.txt")
	_, _ = w.Write([]byte("no"))
	_ = zw.Close()
	_ = f.Close()
	if err := updater.ExtractFull(bad, t.TempDir()); err == nil {
		t.Fatal("zip path traversal must be rejected")
	}
}

func TestDeltaApplyRejectsTamperedBase(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "base")
	target := filepath.Join(root, "target")
	dest := filepath.Join(root, "out")
	write := func(dir, name, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(base, "keep.txt", "same")
	write(base, "change.txt", "old")
	write(base, "remove.txt", "remove me")
	write(target, "keep.txt", "same")
	write(target, "change.txt", "new")
	write(target, "add.txt", "added")
	meta, err := updater.BuildDelta(base, target, "r1", "r2", filepath.Join(root, "delta.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.Writes) != 2 || len(meta.Deletes) != 1 {
		t.Fatalf("unexpected delta operations: %+v", meta)
	}
	if err := os.WriteFile(filepath.Join(base, "change.txt"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := updater.ApplyDelta(base, filepath.Join(root, "delta.zip"), dest, meta); err == nil {
		t.Fatal("a delta must not apply to a modified baseline")
	}
}

func TestDemoResetKeepsWebviewProfileAndRestoresSeed(t *testing.T) {
	root := t.TempDir()
	if err := demo.Reset(root); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(root, "webview", "sentinel.txt")
	if err := os.MkdirAll(filepath.Dir(sentinel), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sentinel, []byte("keep my theme"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := demo.Reset(root); err != nil {
		t.Fatalf("reset demo: %v", err)
	}
	data, err := os.ReadFile(sentinel)
	if err != nil || string(data) != "keep my theme" {
		t.Fatalf("reset removed the running WebView profile: %v", err)
	}
	m, err := updater.Open(root, updater.Options{Demo: true})
	if err != nil {
		t.Fatal(err)
	}
	s := m.Snapshot()
	if productByID(t, s, "xvoice").InstalledVersion != "3.8.16" {
		t.Fatal("reset did not restore initial demo versions")
	}
	plan := productByID(t, s, "xvoice").Plan
	if plan == nil || plan.Mode != updater.KindDelta {
		t.Fatalf("reset should restore the initial delta plan: %+v", plan)
	}
}

func TestLaunchUsesActiveVersionAndSerializesWithUpdate(t *testing.T) {
	root := t.TempDir()
	if err := demo.Reset(root); err != nil {
		t.Fatal(err)
	}
	// Point the synthetic product at this test binary, acting as a tiny helper
	// process via TestMain. This exercises real os/exec process tracking without
	// opening a message box during automated tests.
	catalogPath := filepath.Join(root, "repository", "catalog.json")
	raw, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	var catalog updater.Catalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	for i := range catalog.Products {
		if catalog.Products[i].ID == "xvoice" {
			catalog.Products[i].LaunchExecutable = "runtime/test-runner.exe"
		}
	}
	raw, _ = json.MarshalIndent(catalog, "", "  ")
	if err := os.WriteFile(catalogPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	stateRaw, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state updater.State
	if err := json.Unmarshal(stateRaw, &state); err != nil {
		t.Fatal(err)
	}
	helperDir := filepath.Join(root, filepath.FromSlash(state.Installed["xvoice"].Path), "runtime")
	if err := os.MkdirAll(helperDir, 0o755); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(helperDir, "test-runner.exe"), helper, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XFS_UPDATER_TEST_HELPER", "1")
	m, err := updater.Open(root, updater.Options{Demo: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.LaunchProduct("missing-product"); err == nil {
		t.Fatal("launching an unknown product must fail")
	}
	if err := m.LaunchProduct("xvoice"); err != nil {
		t.Fatalf("launch xvoice: %v", err)
	}
	view := productByID(t, m.Snapshot(), "xvoice")
	if !view.Running || view.PID <= 0 {
		t.Fatalf("launched product should be reported running: %+v", view)
	}
	if err := m.LaunchProduct("xvoice"); err == nil {
		t.Fatal("the same product must not be launched twice while running")
	}
	if _, err := m.StartUpdate("xvoice"); err == nil {
		t.Fatal("updates must wait until running products are closed")
	}
	if err := m.EnsureIdle(); err == nil {
		t.Fatal("reset must be blocked while a product is running")
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if !productByID(t, m.Snapshot(), "xvoice").Running {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if productByID(t, m.Snapshot(), "xvoice").Running {
		t.Fatal("running state was not cleared after the product exited")
	}
	if err := m.EnsureIdle(); err != nil {
		t.Fatalf("manager should be idle after the product exits: %v", err)
	}
}
