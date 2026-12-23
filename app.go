package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"xflyupdater/internal/demo"
	"xflyupdater/internal/realcenter"
	"xflyupdater/internal/updater"
)

// App is the thin desktop adapter around the update engine. All business
// decisions stay in internal/updater; this type only exposes intent methods
// to the Wails frontend.
type App struct {
	ctx       context.Context
	dataDir   string
	mu        sync.RWMutex
	manager   *updater.Manager
	real      *realcenter.Center
	initError string
}

func dataDirectory() (string, error) {
	if custom := os.Getenv("XFLYUPDATER_HOME"); custom != "" {
		return filepath.Abs(custom)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), "data"), nil
}

func openManager(root string) (*updater.Manager, error) {
	if err := demo.Ensure(root); err != nil {
		return nil, err
	}
	return updater.Open(root, updater.Options{
		Demo:         true,
		ChunkSize:    32 << 10, // small chunks make a 200 KiB delta visibly progress
		PaceDuration: 900 * time.Millisecond,
	})
}

func NewApp(root string) *App {
	a := &App{dataDir: root}
	if realModeEnabled() {
		c, err := realcenter.New("")
		if err != nil {
			a.initError = err.Error()
			return a
		}
		a.real = c
		return a
	}
	m, err := openManager(root)
	if err != nil {
		a.initError = err.Error()
		return a
	}
	a.manager = m
	return a
}

func realModeEnabled() bool {
	if os.Getenv("XFLYUPDATER_REAL_MODE") == "1" {
		return true
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(exe), "xflyupdater.mode"))
	return err == nil
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) domReady(ctx context.Context) {
	// Start hidden so the saved theme is applied before the first paint.
	runtime.WindowShow(ctx)
}

func (a *App) GetSnapshot() (updater.Snapshot, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.real != nil {
		return a.real.Snapshot(), nil
	}
	if a.manager == nil {
		return updater.Snapshot{}, errors.New(a.initError)
	}
	return a.manager.Snapshot(), nil
}

func (a *App) RefreshChecks() (updater.Snapshot, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.real != nil {
		a.real.Refresh()
		return a.real.Snapshot(), nil
	}
	if a.manager == nil {
		return updater.Snapshot{}, errors.New(a.initError)
	}
	if err := a.manager.RefreshChecks(); err != nil {
		return a.manager.Snapshot(), err
	}
	return a.manager.Snapshot(), nil
}

func (a *App) StartUpdate(productID string) (updater.Snapshot, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.real != nil {
		return a.real.Snapshot(), errors.New("真实产品下载源尚未接入，当前安装包只提供安装位置管理与启动")
	}
	if a.manager == nil {
		return updater.Snapshot{}, errors.New(a.initError)
	}
	if _, err := a.manager.StartUpdate(productID); err != nil {
		return a.manager.Snapshot(), err
	}
	return a.manager.Snapshot(), nil
}

// LaunchProduct starts the executable of the currently effective installed
// version. The engine serializes launch against updates and tracks the process
// so the UI can show a running state until the product exits.
func (a *App) LaunchProduct(productID string) (updater.Snapshot, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.real != nil {
		if err := a.real.Launch(productID); err != nil {
			return a.real.Snapshot(), err
		}
		return a.real.Snapshot(), nil
	}
	if a.manager == nil {
		return updater.Snapshot{}, errors.New(a.initError)
	}
	if err := a.manager.LaunchProduct(productID); err != nil {
		return a.manager.Snapshot(), err
	}
	return a.manager.Snapshot(), nil
}

// ChooseProductLocation opens a native folder picker for one product. The
// selected directory is validated by product-specific rules before it can
// become effective. During first-run setup choices are staged until confirmed.
func (a *App) ChooseProductLocation(productID string) (updater.Snapshot, error) {
	a.mu.RLock()
	r := a.real
	ctx := a.ctx
	a.mu.RUnlock()
	if r == nil {
		return updater.Snapshot{}, errors.New("当前不是真实产品模式")
	}
	if ctx == nil {
		return r.Snapshot(), errors.New("窗口尚未就绪")
	}
	name := productID
	for _, d := range realcenter.Definitions {
		if d.ID == productID {
			name = d.Name
		}
	}
	chosen, err := runtime.OpenDirectoryDialog(ctx, runtime.OpenDialogOptions{
		Title:                "选择 " + name + " 的安装目录",
		DefaultDirectory:     "",
		ShowHiddenFiles:      false,
		CanCreateDirectories: false,
	})
	if err != nil {
		return r.Snapshot(), err
	}
	if chosen == "" {
		return r.Snapshot(), nil // cancelled
	}
	if err := r.SetLocation(productID, chosen); err != nil {
		return r.Snapshot(), err
	}
	return r.Snapshot(), nil
}

// CompleteSetup confirms the first-run choices, including the "later" path.
func (a *App) CompleteSetup() (updater.Snapshot, error) {
	a.mu.RLock()
	r := a.real
	a.mu.RUnlock()
	if r == nil {
		return updater.Snapshot{}, errors.New("当前不是真实产品模式")
	}
	if err := r.CompleteSetup(); err != nil {
		return r.Snapshot(), err
	}
	return r.Snapshot(), nil
}

func closestExistingDirectory(path string) string {
	path = filepath.Clean(path)
	for {
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return ""
		}
		path = parent
	}
}

// DownloadAndInstallProduct asks for an empty destination folder and starts
// the pinned official XVoice download in the background. Progress is exposed
// through Snapshot's per-product JobView.
func (a *App) DownloadAndInstallProduct(productID string) (updater.Snapshot, error) {
	a.mu.RLock()
	r := a.real
	ctx := a.ctx
	a.mu.RUnlock()
	if r == nil {
		return updater.Snapshot{}, errors.New("当前不是真实产品模式")
	}
	if ctx == nil {
		return r.Snapshot(), errors.New("窗口尚未就绪")
	}
	// StartInstall is called only after the user has selected an empty folder.
	base := closestExistingDirectory(realcenter.DefaultXVoiceTarget())
	chosen, err := runtime.OpenDirectoryDialog(ctx, runtime.OpenDialogOptions{
		Title: "选择安装 XVoice 的文件夹（可新建文件夹）", DefaultDirectory: base, CanCreateDirectories: true,
	})
	if err != nil {
		return r.Snapshot(), err
	}
	if chosen == "" {
		return r.Snapshot(), nil
	}
	if err := r.StartInstall(productID, chosen); err != nil {
		return r.Snapshot(), err
	}
	return r.Snapshot(), nil
}

// OpenDotNetDownload opens Microsoft's official .NET 8 download page in the
// default browser. The runtime installer needs its own UAC flow, so XFlyUpdater
// guides the user there and automatically rechecks when it is installed.
func (a *App) OpenDotNetDownload() error {
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	if ctx == nil {
		return errors.New("窗口尚未就绪")
	}
	runtime.BrowserOpenURL(ctx, realcenter.DotNetDownloadURL)
	return nil
}

// ReinstallProduct asks for confirmation, then replaces software that was
// downloaded and installed by this updater. The old version stays on disk
// until the replacement has been verified and extracted.
func (a *App) ReinstallProduct(productID string) (updater.Snapshot, error) {
	a.mu.RLock()
	r := a.real
	ctx := a.ctx
	a.mu.RUnlock()
	if r == nil {
		return updater.Snapshot{}, errors.New("当前不是真实产品模式")
	}
	if ctx == nil {
		return r.Snapshot(), errors.New("窗口尚未就绪")
	}
	before := r.Snapshot()
	var name, path, version string
	for _, product := range before.Products {
		if product.ID == productID {
			name, path, version = product.Name, product.Path, product.InstalledVersion
		}
	}
	if name == "" || !productOwned(before, productID) {
		return before, errors.New("只能修复由 XFlyUpdater 下载安装的软件")
	}
	answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
		Type: runtime.QuestionDialog, Title: "修复 " + name, DefaultButton: "No", CancelButton: "No",
		Message: "修复 " + name + " " + version + "？\n\n当前安装：\n" + path + "\n\nXFlyUpdater 会重新校验官方安装包并替换程序文件。安装完成后原目录里的个人录音和文档不会删除；如果下载、校验或替换失败，会保留原版本。",
	})
	if err != nil {
		return before, err
	}
	if answer != "Yes" {
		return before, nil
	}
	if err := r.ReinstallProduct(productID); err != nil {
		return r.Snapshot(), err
	}
	return r.Snapshot(), nil
}

// UpdateProduct checks the installed owned software against the release
// pinned in this build. It only modifies files when a newer version exists.
func (a *App) UpdateProduct(productID string) (updater.Snapshot, error) {
	a.mu.RLock()
	r := a.real
	a.mu.RUnlock()
	if r == nil {
		return updater.Snapshot{}, errors.New("当前不是真实产品模式")
	}
	if err := r.UpdateProduct(productID); err != nil {
		return r.Snapshot(), err
	}
	return r.Snapshot(), nil
}

// UninstallProduct asks for explicit confirmation before deleting software
// owned by XFlyUpdater. User-selected installations are never eligible.
func (a *App) UninstallProduct(productID string) (updater.Snapshot, error) {
	a.mu.RLock()
	r := a.real
	ctx := a.ctx
	a.mu.RUnlock()
	if r == nil {
		return updater.Snapshot{}, errors.New("当前不是真实产品模式")
	}
	if ctx == nil {
		return r.Snapshot(), errors.New("窗口尚未就绪")
	}
	before := r.Snapshot()
	var name, path, version string
	for _, product := range before.Products {
		if product.ID == productID {
			name, path, version = product.Name, product.Path, product.InstalledVersion
		}
	}
	if name == "" || !productOwned(before, productID) {
		return before, errors.New("只能卸载由 XFlyUpdater 下载安装的软件")
	}
	answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
		Type: runtime.QuestionDialog, Title: "卸载 " + name, DefaultButton: "No", CancelButton: "No",
		Message: "确定卸载由 XFlyUpdater 安装的 " + name + " " + version + "？\n\n将删除程序目录：\n" + path + "\n\n个人录音、文档和 .NET 运行环境不会删除。卸载后可以再次点击“下载安装”，或保留已下载的安装包缓存以便以后重装。",
	})
	if err != nil {
		return before, err
	}
	if answer != "Yes" {
		return before, nil
	}
	if err := r.UninstallProduct(productID); err != nil {
		return r.Snapshot(), err
	}
	return r.Snapshot(), nil
}

func productOwned(snapshot updater.Snapshot, productID string) bool {
	for _, product := range snapshot.Products {
		if product.ID == productID {
			return product.OwnedByUpdater
		}
	}
	return false
}

// The following two bindings let the frameless title bar behave like a normal
// desktop window. The frontend never writes release files directly.
func (a *App) Minimise() {
	if a.ctx != nil {
		runtime.WindowMinimise(a.ctx)
	}
}

func (a *App) Close() {
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}
