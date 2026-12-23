// Package demo builds a completely local release repository and two small
// synthetic products. It exists so the desktop prototype can exercise real
// full/delta/verify/rollback code without contacting a server or touching any
// real XFS installation.
package demo

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	"xflyupdater/internal/updater"
)

const markerName = ".xflyupdater-demo-data"

//go:embed assets/xflyupdater-demo-runner.exe
var demoRunner []byte

func binaryData(seed int64, size int) []byte {
	r := rand.New(rand.NewSource(seed))
	b := make([]byte, size)
	_, _ = r.Read(b)
	return b
}

func bytesOf(s string) []byte { return []byte(s) }

type versionSpec struct {
	Version string
	Notes   string
	Files   map[string][]byte
}

type productSpec struct {
	ID, Name, Summary, Kind string
	LaunchExecutable        string
	Versions                []versionSpec
	InstalledVersion        string
}

func xvoiceVersions() []versionSpec {
	seedFiles := func(version string) map[string][]byte {
		return map[string][]byte{
			"app/xvoice.client.txt":        bytesOf("XVoice 语音（演示载荷）\n客户端 " + version + "\n模拟文件，不是可执行程序。\n"),
			"app/xvoice.updater.txt":       bytesOf("XVoice 更新器（演示载荷）\n独立组件版本轨道：3.3.0\n"),
			"config/audio.txt":             bytesOf("sampleRate=48000\nnoiseSuppression=true\n"),
			"resources/english-voices.bin": binaryData(301, 2*1024*1024),
			"resources/ambience.bin":       binaryData(302, 1536*1024),
			"docs/third-party.txt":         bytesOf("演示载荷不包含任何第三方语音模型。\n"),
			"runtime/xflyupdater-demo-runner.exe":  demoRunner,
		}
	}
	v315 := seedFiles("3.8.15")
	v315["modules/phrasebook.txt"] = bytesOf("陆空通话短语集 3.8.15\n")
	v315["resources/channel-banks.bin"] = binaryData(310, 180*1024)

	v316 := seedFiles("3.8.16")
	v316["modules/phrasebook.txt"] = bytesOf("陆空通话短语集 3.8.16\n新增：等待点指令\n")
	v316["resources/channel-banks.bin"] = binaryData(311, 180*1024)
	v316["docs/deprecated-codec.txt"] = bytesOf("旧版编解码提示，将在 3.8.17 中移除。\n")

	v317 := seedFiles("3.8.17")
	v317["app/xvoice.client.txt"] = bytesOf("XVoice 语音（演示载荷）\n客户端 3.8.17\n模拟文件，不是可执行程序。\n")
	v317["modules/phrasebook.txt"] = bytesOf("陆空通话短语集 3.8.17\n新增：等待点指令\n优化：中文呼号识别\n")
	v317["modules/cabin-intercom.txt"] = bytesOf("客舱内话（演示）\n状态：可用\n")
	v317["resources/channel-banks.bin"] = binaryData(312, 180*1024)

	return []versionSpec{
		{Version: "3.8.15", Notes: "XVoice 演示旧版", Files: v315},
		{Version: "3.8.16", Notes: "补充等待点指令短语。", Files: v316},
		{Version: "3.8.17", Notes: "优化中文呼号识别，新增客舱内话。", Files: v317},
	}
}

func specs() []productSpec {
	return []productSpec{
		{ID: "xvoice", Name: "XVoice", Summary: "驾驶舱语音通讯", Kind: "voice", LaunchExecutable: "runtime/xflyupdater-demo-runner.exe", Versions: xvoiceVersions(), InstalledVersion: "3.8.16"},
	}
}

func writeFiles(dir string, files map[string][]byte) error {
	for path, data := range files {
		if err := updater.SafeRelativePath(path); err != nil {
			return err
		}
		dst := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Ensure creates the demo repository on first launch and keeps its current
// installed state on later launches.
func Ensure(root string) error {
	if _, err := os.Stat(filepath.Join(root, markerName)); err == nil {
		if _, err := os.Stat(filepath.Join(root, "state.json")); err == nil {
			if _, err := os.Stat(filepath.Join(root, "repository", "catalog.json")); err == nil {
				return nil
			}
		}
	}
	return Reset(root)
}

// Reset removes only a directory carrying this package's demo marker (or an
// empty/new directory) and builds a fresh local repository and installed state.
func Reset(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if abs == filepath.Dir(abs) || abs == "." {
		return fmt.Errorf("refusing to reset unsafe directory %q", abs)
	}
	if entries, err := os.ReadDir(abs); err == nil {
		if len(entries) > 0 {
			if _, markerErr := os.Stat(filepath.Join(abs, markerName)); markerErr != nil {
				return fmt.Errorf("refusing to reset non-demo directory %q", abs)
			}
		}
		// Keep the marker and WebView2's own profile directory. The WebView
		// is still running while the user clicks “reset demo”; deleting its
		// user-data folder would break the window and lose the saved theme.
		for _, entry := range entries {
			if entry.Name() == markerName || entry.Name() == "webview" {
				continue
			}
			if err := os.RemoveAll(filepath.Join(abs, entry.Name())); err != nil {
				return err
			}
		}
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(abs, markerName), []byte("local synthetic demo data; safe to reset\n"), 0o644); err != nil {
		return err
	}
	return build(abs)
}

func build(root string) error {
	repo := filepath.Join(root, "repository")
	buildRoot := filepath.Join(root, ".building")
	if err := os.MkdirAll(filepath.Join(repo, "artifacts"), 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(buildRoot)
	now := time.Now().UTC()
	catalog := updater.Catalog{SchemaVersion: 1, GeneratedAt: now}
	state := updater.State{SchemaVersion: 1, Installed: make(map[string]updater.InstalledRecord), UpdatedAt: now}
	for _, spec := range specs() {
		product := updater.Product{
			ID: spec.ID, Name: spec.Name, Summary: spec.Summary, Kind: spec.Kind,
			Channel: updater.ChannelStable, Platform: updater.Platform{OS: "windows", Arch: "amd64"},
			LaunchExecutable: spec.LaunchExecutable,
		}
		type built struct {
			release updater.Release
			dir     string
		}
		var previous []built
		for _, v := range spec.Versions {
			dir := filepath.Join(buildRoot, spec.ID, v.Version)
			if err := writeFiles(dir, v.Files); err != nil {
				return err
			}
			digest, entries, err := updater.SnapshotDigest(dir)
			if err != nil {
				return err
			}
			releaseID := spec.ID + "-r" + strings.ReplaceAll(v.Version, ".", "-")
			rel := updater.Release{
				ID: releaseID, Version: v.Version, Channel: updater.ChannelStable,
				Platform: product.Platform, PublishedAt: now.Add(-time.Duration(len(spec.Versions)-1-indexVersion(spec.Versions, v.Version)) * 24 * time.Hour),
				Notes: v.Notes, TreeDigest: digest,
			}
			rel.Files = entries
			fullName := releaseID + "-full.zip"
			fullPath := filepath.Join(repo, "artifacts", fullName)
			if _, _, err := updater.PackFull(dir, fullPath); err != nil {
				return err
			}
			fullHash, fullSize, err := updater.HashFile(fullPath)
			if err != nil {
				return err
			}
			rel.Artifacts = append(rel.Artifacts, updater.Artifact{
				ID: "full-" + releaseID, Kind: updater.KindFull, Format: updater.FormatFullZip,
				URL: "artifacts/" + fullName, Size: fullSize, SHA256: fullHash,
			})
			for _, old := range previous {
				deltaName := fmt.Sprintf("%s-from-%s-delta.zip", releaseID, old.release.ID)
				deltaPath := filepath.Join(repo, "artifacts", deltaName)
				meta, err := updater.BuildDelta(old.dir, dir, old.release.ID, releaseID, deltaPath)
				if err != nil {
					return err
				}
				deltaHash, deltaSize, err := updater.HashFile(deltaPath)
				if err != nil {
					return err
				}
				rel.Artifacts = append(rel.Artifacts, updater.Artifact{
					ID: "delta-" + old.release.ID + "-to-" + releaseID, Kind: updater.KindDelta, Format: updater.FormatDelta,
					URL: "artifacts/" + deltaName, Size: deltaSize, SHA256: deltaHash,
					FromReleaseID: old.release.ID, FromTreeDigest: meta.FromTreeDigest,
				})
			}
			product.Releases = append(product.Releases, rel)
			previous = append(previous, built{release: rel, dir: dir})
		}
		catalog.Products = append(catalog.Products, product)

		// Seed an actual installed directory for the selected current version.
		var installed *updater.Release
		for i := range product.Releases {
			if product.Releases[i].Version == spec.InstalledVersion {
				installed = &product.Releases[i]
				break
			}
		}
		if installed == nil {
			return fmt.Errorf("demo %s has no installed version %s", spec.ID, spec.InstalledVersion)
		}
		full, ok := findFull(*installed)
		if !ok {
			return fmt.Errorf("demo %s/%s has no full artifact", spec.ID, installed.Version)
		}
		relDir := filepath.ToSlash(filepath.Join("apps", spec.ID, "releases", installed.ID+"-seed", "files"))
		installedDir := filepath.Join(root, filepath.FromSlash(relDir))
		if err := updater.ExtractFull(filepath.Join(repo, filepath.FromSlash(full.URL)), installedDir); err != nil {
			return err
		}
		digest, _, err := updater.SnapshotDigest(installedDir)
		if err != nil || digest != installed.TreeDigest {
			return fmt.Errorf("seed install for %s failed verification: %v", spec.ID, err)
		}
		state.Installed[spec.ID] = updater.InstalledRecord{
			ProductID: spec.ID, ReleaseID: installed.ID, Version: installed.Version,
			TreeDigest: installed.TreeDigest, Channel: product.Channel, Platform: product.Platform,
			Path: relDir, InstalledAt: now.Add(-48 * time.Hour),
		}
	}
	if err := writeJSON(filepath.Join(root, "state.json"), state); err != nil {
		return err
	}
	return writeJSON(filepath.Join(repo, "catalog.json"), catalog)
}

func indexVersion(list []versionSpec, version string) int {
	for i := range list {
		if list[i].Version == version {
			return i
		}
	}
	return 0
}

func findFull(r updater.Release) (updater.Artifact, bool) {
	for _, a := range r.Artifacts {
		if a.Kind == updater.KindFull {
			return a, true
		}
	}
	return updater.Artifact{}, false
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
