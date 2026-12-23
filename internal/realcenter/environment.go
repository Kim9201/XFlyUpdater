package realcenter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"xflyupdater/internal/updater"
)

const DotNetDownloadURL = "https://dotnet.microsoft.com/zh-cn/download/dotnet/8.0"

var environmentSearchRoots = runtimeSearchRoots

type dotnetFramework struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type dotnetRuntimeConfig struct {
	RuntimeOptions struct {
		Tfm                string            `json:"tfm"`
		Framework          dotnetFramework   `json:"framework"`
		Frameworks         []dotnetFramework `json:"frameworks"`
		IncludedFrameworks []dotnetFramework `json:"includedFrameworks"`
	} `json:"runtimeOptions"`
}

// requiredRuntime reads the framework requested by the installed XVoice.
// XVoice 3.8.17 is a framework-dependent net8.0 app requesting
// Microsoft.NETCore.App 8.0.0 (x64). If the file is unavailable, use the same
// baseline so the environment check still works before XVoice is installed.
func requiredRuntime(executable string) ([]dotnetFramework, bool) {
	fallback := []dotnetFramework{{Name: "Microsoft.NETCore.App", Version: "8.0.0"}}
	if executable == "" {
		return fallback, false
	}
	configPath := filepath.Join(filepath.Dir(executable), "XVoice.runtimeconfig.json")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return fallback, false
	}
	var cfg dotnetRuntimeConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fallback, false
	}
	if len(cfg.RuntimeOptions.IncludedFrameworks) > 0 {
		return nil, true
	}
	frameworks := cfg.RuntimeOptions.Frameworks
	if cfg.RuntimeOptions.Framework.Name != "" {
		frameworks = append([]dotnetFramework{cfg.RuntimeOptions.Framework}, frameworks...)
	}
	if len(frameworks) == 0 {
		return fallback, false
	}
	return frameworks, true
}

func runtimeSearchRoots() []string {
	var roots []string
	seen := make(map[string]bool)
	add := func(root string) {
		root = strings.TrimSpace(root)
		if root == "" {
			return
		}
		key := strings.ToLower(filepath.Clean(root))
		if !seen[key] {
			seen[key] = true
			roots = append(roots, root)
		}
	}
	// Optional deployment/QA override: use only these dotnet roots instead of
	// the standard machine locations (path list separator between roots).
	if override := strings.TrimSpace(os.Getenv("XFLYUPDATER_DOTNET_ROOTS")); override != "" {
		for _, root := range filepath.SplitList(override) {
			add(root)
		}
		return roots
	}
	add(os.Getenv("DOTNET_ROOT_X64"))
	add(os.Getenv("DOTNET_ROOT"))
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		add(filepath.Join(pf, "dotnet"))
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		add(filepath.Join(local, "Microsoft", "dotnet"))
	}
	return roots
}

func versionMajor(version string) int {
	head := strings.SplitN(strings.TrimPrefix(version, "v"), ".", 2)[0]
	n, _ := strconv.Atoi(head)
	return n
}

func numericVersion(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) < 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		if _, err := strconv.Atoi(part); err != nil {
			return false
		}
	}
	return true
}

// installedRuntimeVersion returns the highest installed patch/minor in the
// same major version. .NET's default minor roll-forward allows e.g. 8.0.14 to
// satisfy an app requesting 8.0.0, but 9.x does not.
func installedRuntimeVersion(framework, required string, roots []string) string {
	best := ""
	reqMajor := versionMajor(required)
	for _, root := range roots {
		entries, err := os.ReadDir(filepath.Join(root, "shared", framework))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			version := entry.Name()
			if !entry.IsDir() || !numericVersion(version) || versionMajor(version) != reqMajor {
				continue
			}
			cmp, err := updater.CompareVersions(version, required)
			if err != nil || cmp < 0 {
				continue
			}
			if best == "" {
				best = version
				continue
			}
			if newer, err := updater.CompareVersions(version, best); err == nil && newer > 0 {
				best = version
			}
		}
	}
	return best
}

func (c *Center) refreshEnvironmentLocked() {
	executable := ""
	if loc, ok := c.cfg.Products["xvoice"]; ok {
		executable = loc.Executable
	}
	frameworks, _ := requiredRuntime(executable)
	checks := make([]updater.EnvironmentCheck, 0, len(frameworks))
	for _, framework := range frameworks {
		installed := installedRuntimeVersion(framework.Name, framework.Version, environmentSearchRoots())
		name := ".NET Runtime " + strconv.Itoa(versionMajor(framework.Version)) + "（x64）"
		required := framework.Name + " " + framework.Version
		detail := "已检测到 " + framework.Name + " " + installed + "（x64）"
		if installed == "" {
			detail = "XVoice 需要 " + required + "（x64）。当前未检测到兼容的 .NET 运行时，请安装 .NET " + strconv.Itoa(versionMajor(framework.Version)) + " 运行时（x64），安装完成后会自动重新检查，也可点击右上角重新扫描。"
		}
		checks = append(checks, updater.EnvironmentCheck{
			ID: "dotnet-runtime-" + strconv.Itoa(versionMajor(framework.Version)) + "-x64", Name: name, Required: required,
			Installed: installed != "", InstalledVersion: installed, Detail: detail, DownloadURL: DotNetDownloadURL,
		})
	}
	c.environment = checks
}

func (c *Center) needsEnvironmentCheckLocked() bool {
	for _, check := range c.environment {
		if !check.Installed {
			return true
		}
	}
	return false
}
