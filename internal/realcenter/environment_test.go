package realcenter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestXVoiceRuntimeConfigRequiresNet8Core(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "XVoice.exe")
	if err := os.WriteFile(exe, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	config := `{"runtimeOptions":{"tfm":"net8.0","framework":{"name":"Microsoft.NETCore.App","version":"8.0.0"}}}`
	if err := os.WriteFile(filepath.Join(dir, "XVoice.runtimeconfig.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	frameworks, explicit := requiredRuntime(exe)
	if !explicit || len(frameworks) != 1 || frameworks[0].Name != "Microsoft.NETCore.App" || frameworks[0].Version != "8.0.0" {
		t.Fatalf("unexpected requirement: explicit=%v frameworks=%+v", explicit, frameworks)
	}
	// Missing XVoice config still checks the known baseline for XVoice 3.8.17.
	frameworks, explicit = requiredRuntime(filepath.Join(dir, "missing", "XVoice.exe"))
	if explicit || len(frameworks) != 1 || frameworks[0].Version != "8.0.0" {
		t.Fatalf("unexpected fallback: explicit=%v frameworks=%+v", explicit, frameworks)
	}
}

func TestInstalledRuntimeVersionMatchesFrameworkAndMajor(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "shared", "Microsoft.NETCore.App")
	for _, version := range []string{"7.0.20", "8.0.0", "8.0.14", "9.0.2", "8.0.15-preview"} {
		if err := os.MkdirAll(filepath.Join(shared, version), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := installedRuntimeVersion("Microsoft.NETCore.App", "8.0.0", []string{root}); got != "8.0.14" {
		t.Fatalf("expected latest compatible 8.x runtime 8.0.14, got %q", got)
	}
	if got := installedRuntimeVersion("Microsoft.NETCore.App", "8.0.16", []string{root}); got != "" {
		t.Fatalf("8.0.14 must not satisfy 8.0.16, got %q", got)
	}
	if got := installedRuntimeVersion("Microsoft.WindowsDesktop.App", "8.0.0", []string{root}); got != "" {
		t.Fatalf("Core runtime must not be reported as WindowsDesktop runtime, got %q", got)
	}
	if got := installedRuntimeVersion("Microsoft.NETCore.App", "8.0.0", []string{filepath.Join(root, "empty")}); got != "" {
		t.Fatalf("missing runtime must be reported as absent, got %q", got)
	}
}

func TestRefreshEnvironmentReportsMissingAndSatisfiedRuntime(t *testing.T) {
	original := environmentSearchRoots
	defer func() { environmentSearchRoots = original }()
	dir := t.TempDir()
	exe := filepath.Join(dir, "XVoice.exe")
	if err := os.WriteFile(exe, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	config := `{"runtimeOptions":{"framework":{"name":"Microsoft.NETCore.App","version":"8.0.0"}}}`
	if err := os.WriteFile(filepath.Join(dir, "XVoice.runtimeconfig.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Center{cfg: Config{Products: map[string]Location{"xvoice": {InstallDir: dir, Executable: exe, Version: "3.8.17"}}, Completed: true}, running: make(map[string]int)}
	emptyRoot := t.TempDir()
	environmentSearchRoots = func() []string { return []string{emptyRoot} }
	c.refreshEnvironmentLocked()
	if len(c.environment) != 1 || c.environment[0].Installed {
		t.Fatalf("expected a missing runtime check, got %+v", c.environment)
	}
	check := c.environment[0]
	if check.Name != ".NET Runtime 8（x64）" || check.Required != "Microsoft.NETCore.App 8.0.0" || check.DownloadURL != DotNetDownloadURL || !strings.Contains(check.Detail, "未检测到") {
		t.Fatalf("missing runtime check is not descriptive: %+v", check)
	}
	if err := c.Launch("xvoice"); err == nil || !strings.Contains(err.Error(), "缺少") {
		t.Fatalf("launch must be blocked while runtime is missing, got %v", err)
	}
	runtimeRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(runtimeRoot, "shared", "Microsoft.NETCore.App", "8.0.34"), 0o755); err != nil {
		t.Fatal(err)
	}
	environmentSearchRoots = func() []string { return []string{runtimeRoot} }
	c.refreshEnvironmentLocked()
	if len(c.environment) != 1 || !c.environment[0].Installed || c.environment[0].InstalledVersion != "8.0.34" {
		t.Fatalf("expected installed runtime 8.0.34, got %+v", c.environment)
	}
}
