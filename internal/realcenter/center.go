// Package realcenter manages installations of real desktop products at
// user-chosen locations. It never reuses the synthetic demo data directory.
package realcenter

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"xflyupdater/internal/updater"
)

const Mode = "real"

// XVoice's direct download link is published in the official XVoice website's
// download data (xvoice.xflysim.com). Keep the expected size and SHA-256 pinned:
// the official update manifest does not publish trustworthy integrity fields.
const (
	XVoiceVersion      = "3.8.17"
	XVoiceDownloadSize = int64(63650850)
	XVoiceDownloadSHA  = "b01477b9013e112e832f969523cdde8a8db4e61703bdd66c2d9a2b71742ebdcb"
	XVoiceDownloadURL  = "https://cloud.xflysim.com/f/d/4MmU8/XVoice%203.8.17%E7%BB%BF%E8%89%B2%E7%89%88%20%28%E8%A7%A3%E5%8E%8B%E5%8D%B3%E7%94%A8%29.zip"
)

type InstallSource struct {
	Version  string
	URL      string
	Size     int64
	SHA256   string
	InnerDir string
}

func defaultXVoiceSource() InstallSource {
	return InstallSource{Version: XVoiceVersion, URL: XVoiceDownloadURL, Size: XVoiceDownloadSize, SHA256: XVoiceDownloadSHA, InnerDir: "3.8.17"}
}

type Definition struct {
	ID, Name, Summary, Kind string
}

var Definitions = []Definition{
	{ID: "xvoice", Name: "XVoice", Summary: "驾驶舱语音通讯", Kind: "voice"},
}

type Location struct {
	InstallDir     string `json:"installDir"`
	Executable     string `json:"executable"`
	Version        string `json:"version"`
	LocatedAt      string `json:"locatedAt"`
	OwnedByUpdater bool   `json:"ownedByUpdater,omitempty"`
}

type Config struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Completed     bool                `json:"completed"`
	Products      map[string]Location `json:"products"`
}

type Center struct {
	mu          sync.Mutex
	base        string
	cfgPath     string
	cfg         Config
	running     map[string]int
	job         *updater.JobView
	source      InstallSource
	client      *http.Client
	environment []updater.EnvironmentCheck
}

func DefaultBase() string {
	if custom := os.Getenv("XFLYUPDATER_CONFIG_HOME"); custom != "" {
		return custom
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "XFlyUpdater")
	}
	return filepath.Join(os.TempDir(), "XFlyUpdater")
}

func New(base string) (*Center, error) {
	if base == "" {
		base = DefaultBase()
	}
	c := &Center{base: base, cfgPath: filepath.Join(base, "config.json"), running: make(map[string]int), source: defaultXVoiceSource(), client: &http.Client{Timeout: 15 * time.Minute}}
	c.cfg = Config{SchemaVersion: 1, Products: make(map[string]Location)}
	raw, err := os.ReadFile(c.cfgPath)
	if err == nil {
		if err := json.Unmarshal(raw, &c.cfg); err != nil {
			return nil, fmt.Errorf("读取首次设置失败: %w", err)
		}
		if c.cfg.Products == nil {
			c.cfg.Products = make(map[string]Location)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取安装位置配置失败: %w", err)
	}
	c.detectMissingLocked()
	c.refreshEnvironmentLocked()
	return c, nil
}

func isRegular(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

var versionPath = regexp.MustCompile(`^[vV]?([0-9]+\.[0-9]+\.[0-9]+)$`)

// Resolve validates a user-selected directory. A directory is accepted only
// when it contains the expected product executable.
func Resolve(productID, selected string) (Location, error) {
	selected = strings.TrimSpace(selected)
	if selected == "" {
		return Location{}, errors.New("请选择一个有效的安装目录")
	}
	abs, err := filepath.Abs(selected)
	if err != nil {
		return Location{}, errors.New("请选择一个有效的安装目录")
	}
	switch productID {
	case "xvoice":
		dir := abs
		exe := filepath.Join(dir, "XVoice.exe")
		if !isRegular(exe) {
			// The official green package contains one versioned child folder.
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if e.IsDir() && versionPath.MatchString(e.Name()) {
					candidate := filepath.Join(dir, e.Name())
					if isRegular(filepath.Join(candidate, "XVoice.exe")) {
						dir = candidate
						exe = filepath.Join(dir, "XVoice.exe")
						break
					}
				}
			}
		}
		if !isRegular(exe) {
			return Location{}, errors.New("这个目录里没有 XVoice.exe，不是有效的 XVoice 安装目录")
		}
		version := "未知版本"
		if m := versionPath.FindStringSubmatch(filepath.Base(dir)); len(m) == 2 {
			version = m[1]
		} else if m := regexp.MustCompile(`(?i)XVoice[-_ ]v?([0-9]+\.[0-9]+\.[0-9]+)`).FindStringSubmatch(dir); len(m) == 2 {
			version = m[1]
		}
		if version == "未知版本" {
			if v := executableVersion(exe); v != "" {
				version = v
			}
		}
		return Location{InstallDir: dir, Executable: exe, Version: version, LocatedAt: time.Now().UTC().Format(time.RFC3339)}, nil
	default:
		return Location{}, fmt.Errorf("未知产品 %q", productID)
	}
}

func (c *Center) detectMissingLocked() {
	if os.Getenv("XFLYUPDATER_DISABLE_AUTODETECT") == "1" {
		return
	}
	// XVoice is a portable archive with no uninstall key. It is added only
	// from a validated, recognisable top-level folder; any other location is
	// added only through an explicit user selection.
	if _, ok := c.cfg.Products["xvoice"]; !ok {
		for _, root := range []string{`D:\`, `E:\`} {
			entries, _ := os.ReadDir(root)
			for _, entry := range entries {
				if !entry.IsDir() || !strings.HasPrefix(strings.ToLower(entry.Name()), "xvoice") {
					continue
				}
				if loc, err := Resolve("xvoice", filepath.Join(root, entry.Name())); err == nil {
					c.cfg.Products["xvoice"] = loc
					return
				}
			}
		}
	}
}

// Refresh revalidates saved locations and discovers apps installed later.
func (c *Center) Refresh() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, loc := range c.cfg.Products {
		next, err := Resolve(id, loc.InstallDir)
		if err != nil || !samePath(next.Executable, loc.Executable) {
			delete(c.cfg.Products, id)
			continue
		}
		next.LocatedAt = loc.LocatedAt
		next.OwnedByUpdater = loc.OwnedByUpdater
		c.cfg.Products[id] = next
	}
	c.detectMissingLocked()
	c.refreshEnvironmentLocked()
}

func samePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	return err1 == nil && err2 == nil && strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}

// SetLocation validates and stages a choice. Once setup is complete the
// change is persisted immediately.
func (c *Center) SetLocation(productID, selected string) error {
	loc, err := Resolve(productID, selected)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if jobActive(c.job) {
		return errors.New("安装任务正在进行，请稍候")
	}
	// Choosing a folder manually makes it a user-managed installation. Keep
	// updater ownership only when the user re-selects the same owned folder.
	old, existed := c.cfg.Products[productID]
	loc.OwnedByUpdater = existed && old.OwnedByUpdater && samePath(old.InstallDir, loc.InstallDir)
	c.cfg.Products[productID] = loc
	c.job = nil
	if c.cfg.Completed {
		return c.saveLocked()
	}
	return nil
}

func (c *Center) saveLocked() error {
	if err := os.MkdirAll(c.base, 0o755); err != nil {
		return err
	}
	c.cfg.SchemaVersion = 1
	raw, err := json.MarshalIndent(c.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.cfgPath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.cfgPath)
}

// CompleteSetup saves confirmed locations and also allows skipping both.
func (c *Center) CompleteSetup() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg.Completed = true
	return c.saveLocked()
}

func (c *Center) Snapshot() updater.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.needsEnvironmentCheckLocked() {
		c.refreshEnvironmentLocked()
	}
	s := updater.Snapshot{Mode: Mode, DataDir: c.base, SetupRequired: !c.cfg.Completed}
	s.Environment = append([]updater.EnvironmentCheck(nil), c.environment...)
	for _, d := range Definitions {
		v := updater.ProductView{ID: d.ID, Name: d.Name, Summary: d.Summary, Kind: d.Kind, Status: "missing", InstalledVersion: "未找到"}
		if loc, ok := c.cfg.Products[d.ID]; ok {
			v.Path = loc.InstallDir
			v.InstalledVersion = loc.Version
			v.Status = "installed"
			v.OwnedByUpdater = loc.OwnedByUpdater
		}
		if pid, ok := c.running[d.ID]; ok {
			v.Running = true
			v.PID = pid
		}
		if c.job != nil && c.job.ProductID == d.ID {
			j := *c.job
			v.Job = &j
			if jobActive(&j) && (j.Mode == "reinstall" || j.Mode == "update") {
				v.Status = "installing"
			} else if v.Status != "installed" {
				switch j.State {
				case updater.JobSuccess:
				case updater.JobFailed:
					v.Status = "install_failed"
				default:
					v.Status = "installing"
				}
			}
		}
		s.Products = append(s.Products, v)
	}
	return s
}

func (c *Center) Launch(productID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	loc, ok := c.cfg.Products[productID]
	if !ok {
		return errors.New("请先为这个软件选择正确的安装位置")
	}
	if _, running := c.running[productID]; running {
		return errors.New("这个软件已经在运行")
	}
	// Revalidate at launch time; a saved path alone is not trusted.
	checked, err := Resolve(productID, loc.InstallDir)
	if err != nil || !samePath(checked.Executable, loc.Executable) {
		return errors.New("安装目录里的启动程序已不存在，请重新选择位置")
	}
	c.refreshEnvironmentLocked()
	for _, check := range c.environment {
		if !check.Installed {
			return fmt.Errorf("启动前检查未通过：缺少 %s（需要 %s），请先安装并重新扫描", check.Name, check.Required)
		}
	}
	pid, wait, err := startApplication(checked.Executable, checked.InstallDir)
	if err != nil {
		return fmt.Errorf("启动失败: %w", err)
	}
	c.running[productID] = pid
	go func() {
		wait()
		c.mu.Lock()
		if c.running[productID] == pid {
			delete(c.running, productID)
		}
		c.mu.Unlock()
	}()
	return nil
}
