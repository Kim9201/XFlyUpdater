package realcenter_test

import (
	"os"
	"path/filepath"
	"testing"

	"xflyupdater/internal/realcenter"
)

func touch(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyXVoiceIsManagedAndValidated(t *testing.T) {
	t.Setenv("XFLYUPDATER_DISABLE_AUTODETECT", "1")
	base := t.TempDir()
	// The official XVoice archive has a versioned directory inside its root.
	parent := filepath.Join(base, "XVoice-3.8.17-windows-x64")
	touch(t, filepath.Join(parent, "3.8.17", "XVoice.exe"), "stub")
	loc, err := realcenter.Resolve("xvoice", parent)
	if err != nil || loc.Version != "3.8.17" || loc.InstallDir != filepath.Join(parent, "3.8.17") || loc.Executable != filepath.Join(parent, "3.8.17", "XVoice.exe") {
		t.Fatalf("resolve xvoice: %+v %v", loc, err)
	}
	// XVoice can also live in any arbitrary directory, independent of its parent.
	other := filepath.Join(base, "D drive", "My voice tools")
	touch(t, filepath.Join(other, "XVoice.exe"), "stub")
	if alt, err := realcenter.Resolve("xvoice", other); err != nil || alt.InstallDir != other {
		t.Fatalf("resolve custom xvoice: %+v %v", alt, err)
	}
	if _, err := realcenter.Resolve("xvoice", t.TempDir()); err == nil {
		t.Fatal("a directory without XVoice.exe must be rejected")
	}
	// swift is deliberately no longer a managed product.
	swift := filepath.Join(base, "swift")
	touch(t, filepath.Join(swift, "bin", "swiftlauncher.exe"), "stub")
	if _, err := realcenter.Resolve("swift", swift); err == nil {
		t.Fatal("swift must not be accepted by the XFS-owned manager")
	}
	c, err := realcenter.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := c.Snapshot()
	if s.Mode != "real" || !s.SetupRequired || len(s.Products) != 1 || s.Products[0].ID != "xvoice" {
		t.Fatalf("real mode should only expose XVoice: %+v", s)
	}
}

func TestFirstRunSkipThenAddLocationAndDetectMovedFiles(t *testing.T) {
	t.Setenv("XFLYUPDATER_DISABLE_AUTODETECT", "1")
	configRoot := t.TempDir()
	xvoiceDir := filepath.Join(t.TempDir(), "D drive", "XVoice custom")
	touch(t, filepath.Join(xvoiceDir, "XVoice.exe"), "stub")
	c, err := realcenter.New(configRoot)
	if err != nil {
		t.Fatal(err)
	}
	s := c.Snapshot()
	if !s.SetupRequired || len(s.Products) != 1 || s.Products[0].Status != "missing" {
		t.Fatalf("new profile must enter first-run setup with XVoice missing: %+v", s)
	}
	// Skip first: completion is persisted even with no located products.
	if err := c.CompleteSetup(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := realcenter.New(configRoot)
	if err != nil {
		t.Fatal(err)
	}
	if s := reloaded.Snapshot(); s.SetupRequired || s.Products[0].Status != "missing" {
		t.Fatalf("skip should be remembered: %+v", s)
	}
	// Add location later; it is saved immediately because setup is complete.
	if err := reloaded.SetLocation("xvoice", xvoiceDir); err != nil {
		t.Fatal(err)
	}
	reloaded2, _ := realcenter.New(configRoot)
	s = reloaded2.Snapshot()
	if s.SetupRequired || s.Products[0].Status != "installed" || s.Products[0].Path != xvoiceDir || s.Products[0].InstalledVersion != "未知版本" {
		t.Fatalf("saved XVoice location missing: %+v", s.Products[0])
	}
	// Deleting the executable invalidates only this location on refresh.
	if err := os.Remove(filepath.Join(xvoiceDir, "XVoice.exe")); err != nil {
		t.Fatal(err)
	}
	reloaded2.Refresh()
	if g := reloaded2.Snapshot().Products[0]; g.Status != "missing" {
		t.Fatalf("missing executable should invalidate location: %+v", g)
	}
}
