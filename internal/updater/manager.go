package updater

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	JobQueued      = "queued"
	JobDownloading = "downloading"
	JobVerifying   = "verifying"
	JobStaging     = "staging"
	JobHealth      = "health_check"
	JobSuccess     = "success"
	JobFailed      = "failed"
	JobRolledBack  = "rolled_back"
)

type Options struct {
	Demo       bool
	ChunkDelay time.Duration
	// PaceDuration slows the local demo source so the UI can visibly show
	// download progress. It is never needed against a real HTTP server.
	PaceDuration time.Duration
	ChunkSize    int64
	MaxDeltaHops int
	// HealthCheck can be supplied by a product driver. Nil means the built-in
	// directory driver verifies the complete staged tree digest.
	HealthCheck func(stagedDir string, target Release) error
}

// Manager is the single local update engine. Product modules never write
// into release directories themselves; they ask this engine and receive jobs.
type Manager struct {
	root    string
	demo    bool
	opts    Options
	mu      sync.RWMutex
	catalog Catalog
	state   State
	plans   map[string]*Plan
	jobs    map[string]*JobView
	active  string
	running map[string]int
	// healthCheck is replaceable in package tests to exercise rollback.
	healthCheck func(stagedDir string, target Release) error
}

func randomID(prefix string) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "-" + hex.EncodeToString(b)
}

func Open(root string, opts Options) (*Manager, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = 128 << 10
	}
	if opts.MaxDeltaHops <= 0 {
		opts.MaxDeltaHops = 4
	}
	rawCatalog, err := os.ReadFile(filepath.Join(abs, "repository", "catalog.json"))
	if err != nil {
		return nil, fmt.Errorf("read local release catalog: %w", err)
	}
	var catalog Catalog
	if err := json.Unmarshal(rawCatalog, &catalog); err != nil {
		return nil, fmt.Errorf("parse catalog: %w", err)
	}
	if catalog.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported catalog schema %d", catalog.SchemaVersion)
	}
	rawState, err := os.ReadFile(filepath.Join(abs, "state.json"))
	if err != nil {
		return nil, fmt.Errorf("read installed state: %w", err)
	}
	var state State
	if err := json.Unmarshal(rawState, &state); err != nil {
		return nil, fmt.Errorf("parse state: %w", err)
	}
	if state.Installed == nil {
		state.Installed = make(map[string]InstalledRecord)
	}
	m := &Manager{
		root: abs, demo: opts.Demo, opts: opts, catalog: catalog, state: state,
		plans: make(map[string]*Plan), jobs: make(map[string]*JobView), running: make(map[string]int), healthCheck: opts.HealthCheck,
	}
	for i := range m.catalog.Products {
		if err := m.validateProduct(&m.catalog.Products[i]); err != nil {
			return nil, err
		}
	}
	if err := m.refreshPlansLocked(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) validateProduct(p *Product) error {
	if p.ID == "" || strings.ContainsAny(p.ID, `/\.`) {
		return fmt.Errorf("invalid product id %q", p.ID)
	}
	if p.LaunchExecutable != "" {
		if err := SafeRelativePath(p.LaunchExecutable); err != nil {
			return fmt.Errorf("%s launch executable: %w", p.ID, err)
		}
	}
	for i := range p.Releases {
		r := &p.Releases[i]
		if r.ID == "" || strings.ContainsAny(r.ID, `/\.`) {
			return fmt.Errorf("invalid release id %q", r.ID)
		}
		if TreeDigest(r.Files) != r.TreeDigest {
			return fmt.Errorf("%s/%s tree digest does not match file list", p.ID, r.Version)
		}
		for _, a := range r.Artifacts {
			if a.Size <= 0 || len(a.SHA256) != 64 {
				return fmt.Errorf("%s/%s artifact %s lacks size/SHA-256", p.ID, r.Version, a.ID)
			}
			if a.Kind == KindDelta && (a.FromReleaseID == "" || a.FromTreeDigest == "") {
				return fmt.Errorf("%s/%s delta %s lacks a source baseline", p.ID, r.Version, a.ID)
			}
		}
	}
	return nil
}

func clonePlan(p *Plan) *Plan {
	if p == nil {
		return nil
	}
	c := *p
	c.Steps = append([]PlanStep(nil), p.Steps...)
	return &c
}

func cloneJob(j *JobView) *JobView {
	if j == nil {
		return nil
	}
	c := *j
	return &c
}

func (p Product) findRelease(id string) *Release {
	for i := range p.Releases {
		if p.Releases[i].ID == id {
			return &p.Releases[i]
		}
	}
	return nil
}

func latestRelease(p Product) *Release {
	var latest *Release
	for i := range p.Releases {
		r := &p.Releases[i]
		if r.Channel != p.Channel || r.Platform != p.Platform {
			continue
		}
		if latest == nil {
			latest = r
			continue
		}
		cmp, err := CompareVersions(r.Version, latest.Version)
		if err == nil && cmp > 0 {
			latest = r
		}
	}
	return latest
}

func fullArtifact(r Release) (Artifact, bool) {
	for _, a := range r.Artifacts {
		if a.Kind == KindFull && a.Format == FormatFullZip {
			return a, true
		}
	}
	return Artifact{}, false
}

func artifactByID(r Release, id string) (Artifact, bool) {
	for _, a := range r.Artifacts {
		if a.ID == id {
			return a, true
		}
	}
	return Artifact{}, false
}

func (m *Manager) absInstalled(rec InstalledRecord) string {
	return filepath.Join(m.root, filepath.FromSlash(rec.Path))
}

// findDeltaPath searches up to MaxDeltaHops edges and returns the cheapest
// chain that is strictly smaller than downloading the full archive.
func (m *Manager) findDeltaPath(p Product, from Release, target Release, fullBytes int64) ([]PlanStep, int64) {
	type state struct {
		releaseID string
		cost      int64
		steps     []PlanStep
	}
	frontier := []state{{releaseID: from.ID}}
	best := map[string]int64{from.ID: 0}
	var bestSteps []PlanStep
	var bestCost int64 = -1
	for hop := 0; hop < m.opts.MaxDeltaHops; hop++ {
		var next []state
		for _, cur := range frontier {
			for i := range p.Releases {
				to := &p.Releases[i]
				if to.Channel != p.Channel || to.Platform != p.Platform {
					continue
				}
				for _, a := range to.Artifacts {
					if a.Kind != KindDelta || a.Format != FormatDelta || a.FromReleaseID != cur.releaseID {
						continue
					}
					source := p.findRelease(a.FromReleaseID)
					if source == nil || source.TreeDigest != a.FromTreeDigest {
						continue
					}
					newCost := cur.cost + a.Size
					if newCost <= 0 || newCost >= fullBytes {
						continue
					}
					steps := append(append([]PlanStep(nil), cur.steps...), PlanStep{
						ArtifactID: a.ID, Kind: KindDelta, FromReleaseID: a.FromReleaseID,
						ToReleaseID: to.ID, Size: a.Size, SHA256: a.SHA256,
					})
					if to.ID == target.ID {
						if bestCost < 0 || newCost < bestCost {
							bestCost = newCost
							bestSteps = steps
						}
						continue
					}
					if old, seen := best[to.ID]; seen && old <= newCost {
						continue
					}
					best[to.ID] = newCost
					next = append(next, state{releaseID: to.ID, cost: newCost, steps: steps})
				}
			}
		}
		frontier = next
	}
	if bestCost < 0 {
		return nil, 0
	}
	return bestSteps, bestCost
}

func (m *Manager) planForProductLocked(p Product) (*Plan, error) {
	target := latestRelease(p)
	if target == nil {
		return nil, fmt.Errorf("%s has no release for %s/%s", p.ID, p.Channel, p.Platform)
	}
	full, ok := fullArtifact(*target)
	if !ok {
		return nil, fmt.Errorf("%s/%s has no full archive", p.ID, target.Version)
	}
	rec, installed := m.state.Installed[p.ID]
	now := time.Now().UTC()
	plan := &Plan{
		ID: randomID("plan"), ProductID: p.ID, TargetReleaseID: target.ID, TargetVersion: target.Version,
		FullBytes: full.Size, CreatedAt: now, ExpiresAt: now.Add(30 * time.Minute), Notes: target.Notes,
	}
	if installed {
		plan.FromReleaseID, plan.FromVersion = rec.ReleaseID, rec.Version
		cmp, err := CompareVersions(rec.Version, target.Version)
		if err != nil {
			return nil, fmt.Errorf("%s installed version: %w", p.ID, err)
		}
		if cmp > 0 {
			// A locally built or canary build is newer than the release catalog.
			return nil, nil
		}
		actual, _, err := SnapshotDigest(m.absInstalled(rec))
		if err != nil {
			// A missing/corrupt installation can always be repaired from full.
			actual = ""
		}
		if cmp == 0 && actual == target.TreeDigest && rec.TreeDigest == target.TreeDigest {
			return nil, nil
		}
		if cmp == 0 {
			plan.Repair = true
		}
		from := p.findRelease(rec.ReleaseID)
		if !plan.Repair && from != nil && actual == from.TreeDigest && from.TreeDigest == rec.TreeDigest {
			if steps, cost := m.findDeltaPath(p, *from, *target, full.Size); len(steps) > 0 && cost < full.Size {
				plan.Mode = KindDelta
				plan.Steps = steps
				plan.DownloadBytes = cost
				plan.SavedBytes = full.Size - cost
				plan.SavedPercent = int(float64(plan.SavedBytes)*100/float64(full.Size) + 0.5)
				return plan, nil
			}
		}
	}
	plan.Mode = KindFull
	plan.Steps = []PlanStep{{ArtifactID: full.ID, Kind: KindFull, ToReleaseID: target.ID, Size: full.Size, SHA256: full.SHA256}}
	if installed {
		plan.Steps[0].FromReleaseID = rec.ReleaseID
	}
	plan.DownloadBytes = full.Size
	return plan, nil
}

func (m *Manager) refreshPlansLocked() error {
	plans := make(map[string]*Plan)
	for _, p := range m.catalog.Products {
		plan, err := m.planForProductLocked(p)
		if err != nil {
			return err
		}
		if plan != nil {
			plans[p.ID] = plan
		}
	}
	m.plans = plans
	return nil
}

// RefreshChecks recomputes eligibility against the actual files on disk.
func (m *Manager) RefreshChecks() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != "" {
		return errors.New("更新进行中，稍后再检查")
	}
	return m.refreshPlansLocked()
}

func (m *Manager) Snapshot() Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := Snapshot{DataDir: m.root, Demo: m.demo, Busy: m.active != "", UpdatedAt: m.state.UpdatedAt}
	for _, p := range m.catalog.Products {
		v := ProductView{ID: p.ID, Name: p.Name, Summary: p.Summary, Kind: p.Kind, Status: "latest"}
		if rec, ok := m.state.Installed[p.ID]; ok {
			v.InstalledVersion = rec.Version
		} else {
			v.InstalledVersion = "未安装"
		}
		if pid, ok := m.running[p.ID]; ok {
			v.Running = true
			v.PID = pid
		}
		if latest := latestRelease(p); latest != nil {
			v.LatestVersion = latest.Version
		}
		if p := clonePlan(m.plans[p.ID]); p != nil {
			v.Plan = p
			v.Status = "available"
			if p.Repair {
				v.Status = "repair"
			}
		}
		if j := cloneJob(m.jobs[p.ID]); j != nil {
			v.Job = j
			if j.State != JobSuccess && j.State != JobFailed && j.State != JobRolledBack {
				v.Status = "updating"
			}
		}
		s.Products = append(s.Products, v)
	}
	return s
}

func (m *Manager) patchJob(jobID string, fn func(*JobView)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[m.active]
	if !ok || j.ID != jobID {
		return
	}
	fn(j)
}

// StartUpdate begins the long-running download+apply operation for the
// product's latest plan and returns immediately with a job identifier.
func (m *Manager) StartUpdate(productID string) (JobView, error) {
	m.mu.Lock()
	if m.active != "" {
		busy := m.active
		m.mu.Unlock()
		return JobView{}, fmt.Errorf("另一个更新任务正在进行（%s），请等待完成", busy)
	}
	if len(m.running) > 0 {
		m.mu.Unlock()
		return JobView{}, errors.New("有产品正在运行，请先关闭后再更新")
	}
	var product *Product
	for i := range m.catalog.Products {
		if m.catalog.Products[i].ID == productID {
			product = &m.catalog.Products[i]
			break
		}
	}
	if product == nil {
		m.mu.Unlock()
		return JobView{}, fmt.Errorf("未知产品 %q", productID)
	}
	plan, err := m.planForProductLocked(*product)
	if err != nil {
		m.mu.Unlock()
		return JobView{}, err
	}
	if plan == nil {
		m.mu.Unlock()
		return JobView{}, errors.New("当前已是最新版本")
	}
	m.plans[productID] = plan
	job := &JobView{
		ID: randomID("job"), ProductID: productID, State: JobQueued, Stage: "准备更新",
		Mode: plan.Mode, TargetVersion: plan.TargetVersion, BytesTotal: plan.DownloadBytes,
		StartedAt: time.Now().UTC(),
	}
	if plan.Mode == KindDelta {
		job.Message = "正在下载增量包"
	}
	m.jobs[productID] = job
	m.active = productID
	view := *cloneJob(job)
	planCopy := *clonePlan(plan)
	m.mu.Unlock()
	go m.runJob(productID, view.ID, planCopy)
	return view, nil
}

func (m *Manager) EnsureIdle() error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.active != "" {
		return errors.New("更新进行中，暂时不能重置演示")
	}
	if len(m.running) > 0 {
		return errors.New("有演示产品正在运行，请先关闭后再重置")
	}
	return nil
}

// LaunchProduct starts the executable belonging to the currently active
// installed version. It never launches from a staging area or an unverified
// path. A product cannot be launched twice, updated while running, or reset
// from under a live process.
func (m *Manager) LaunchProduct(productID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != "" {
		return errors.New("更新进行中，请稍后再启动")
	}
	var product *Product
	for i := range m.catalog.Products {
		if m.catalog.Products[i].ID == productID {
			product = &m.catalog.Products[i]
			break
		}
	}
	if product == nil {
		return fmt.Errorf("未知产品 %q", productID)
	}
	if _, running := m.running[productID]; running {
		return fmt.Errorf("%s 已经在运行", product.Name)
	}
	record, installed := m.state.Installed[productID]
	if !installed {
		return fmt.Errorf("%s 尚未安装", product.Name)
	}
	if product.LaunchExecutable == "" {
		return fmt.Errorf("%s 尚未配置启动程序", product.Name)
	}
	if err := SafeRelativePath(product.LaunchExecutable); err != nil {
		return err
	}
	executable := filepath.Join(m.absInstalled(record), filepath.FromSlash(product.LaunchExecutable))
	st, err := os.Stat(executable)
	if err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%s 的启动程序不存在，请检查安装", product.Name)
	}
	cmd := exec.Command(executable, "--name", product.Name, "--version", record.Version)
	cmd.Dir = filepath.Dir(executable)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 %s 失败: %w", product.Name, err)
	}
	pid := cmd.Process.Pid
	m.running[productID] = pid
	go func() {
		_ = cmd.Wait()
		m.mu.Lock()
		if m.running[productID] == pid {
			delete(m.running, productID)
		}
		m.mu.Unlock()
	}()
	return nil
}

func (m *Manager) saveStateLocked() error {
	m.state.SchemaVersion = 1
	m.state.UpdatedAt = time.Now().UTC()
	return writeJSONAtomic(filepath.Join(m.root, "state.json"), m.state)
}

func defaultHealthCheck(stagedDir string, target Release) error {
	digest, _, err := SnapshotDigest(stagedDir)
	if err != nil {
		return err
	}
	if digest != target.TreeDigest {
		return errors.New("新版本自检失败：文件完整性不符")
	}
	return nil
}

func (m *Manager) runJob(productID, jobID string, plan Plan) {
	stage := "准备下载"
	m.patchJob(jobID, func(j *JobView) {
		j.State = JobDownloading
		j.Stage = stage
		j.BytesTotal = plan.DownloadBytes
		j.BytesDone = 0
		j.Mode = plan.Mode
	})
	staged, err := m.materialize(jobID, productID, plan)
	if err != nil && plan.Mode == KindDelta {
		// Incrementals are the primary path, but a bad or inapplicable delta is
		// never allowed to block a release. The old version is still untouched.
		fallback, ferr := m.fullPlanLocked(productID, plan)
		if ferr == nil {
			m.patchJob(jobID, func(j *JobView) {
				j.UsedFallback = true
				j.Mode = KindFull
				j.State = JobDownloading
				j.Stage = "增量不可用，改用全量"
				j.Message = "增量包不可用，正在自动改用全量"
				j.BytesDone = 0
				j.BytesTotal = fallback.DownloadBytes
				j.Progress = 0
			})
			_ = os.RemoveAll(filepath.Join(m.root, "staging", jobID))
			plan = *fallback
			staged, err = m.materialize(jobID, productID, plan)
		}
	}
	if err != nil {
		_ = os.RemoveAll(filepath.Join(m.root, "staging", jobID))
		m.finishJob(productID, jobID, JobFailed, "更新失败", err.Error(), 0)
		return
	}
	var target *Release
	for i := range m.catalog.Products {
		if m.catalog.Products[i].ID != productID {
			continue
		}
		target = m.catalog.Products[i].findRelease(plan.TargetReleaseID)
	}
	if target == nil {
		m.finishJob(productID, jobID, JobFailed, "更新失败", "更新目标已不存在", 0)
		return
	}
	m.patchJob(jobID, func(j *JobView) {
		j.State = JobHealth
		j.Stage = "自检新版本"
		j.Progress = 0.94
	})
	check := m.healthCheck
	if check == nil {
		check = defaultHealthCheck
	}
	if err := check(staged, *target); err != nil {
		_ = os.RemoveAll(filepath.Join(m.root, "staging", jobID))
		m.finishJob(productID, jobID, JobRolledBack, "已回退到旧版本", err.Error(), 0)
		return
	}
	// Commit point: move the verified staged tree into an immutable version
	// directory, then atomically replace the state record. The previous
	// version directory is deliberately retained for rollback/audit.
	destRel := filepath.ToSlash(filepath.Join("apps", productID, "releases", target.ID+"-"+strings.TrimPrefix(jobID, "job-")[:6], "files"))
	if err := SafeRelativePath(destRel); err != nil {
		m.finishJob(productID, jobID, JobFailed, "更新失败", err.Error(), 0)
		return
	}
	destAbs := filepath.Join(m.root, filepath.FromSlash(destRel))
	if err := os.MkdirAll(filepath.Dir(destAbs), 0o755); err != nil {
		m.finishJob(productID, jobID, JobFailed, "更新失败", err.Error(), 0)
		return
	}
	if err := os.Rename(staged, destAbs); err != nil {
		m.finishJob(productID, jobID, JobFailed, "更新失败", err.Error(), 0)
		return
	}
	_ = os.RemoveAll(filepath.Join(m.root, "staging", jobID))
	m.mu.Lock()
	oldRec := m.state.Installed[productID]
	m.state.Installed[productID] = InstalledRecord{
		ProductID: productID, ReleaseID: target.ID, Version: target.Version,
		TreeDigest: target.TreeDigest, Channel: target.Channel, Platform: target.Platform,
		Path: destRel, InstalledAt: time.Now().UTC(),
	}
	err = m.saveStateLocked()
	if err != nil {
		if oldRec.ReleaseID == "" {
			delete(m.state.Installed, productID)
		} else {
			m.state.Installed[productID] = oldRec
		}
		_ = os.RemoveAll(filepath.Dir(destAbs))
		m.mu.Unlock()
		m.finishJob(productID, jobID, JobFailed, "更新失败", "保存安装记录失败: "+err.Error(), 0)
		return
	}
	m.mu.Unlock()
	msg := "全量更新完成"
	if plan.Mode == KindDelta {
		msg = "增量更新完成"
	}
	m.finishJob(productID, jobID, JobSuccess, "更新完成", msg, 1)
}

func (m *Manager) fullPlanLocked(productID string, from Plan) (*Plan, error) {
	var p *Product
	for i := range m.catalog.Products {
		if m.catalog.Products[i].ID == productID {
			p = &m.catalog.Products[i]
			break
		}
	}
	if p == nil {
		return nil, errors.New("product disappeared")
	}
	target := p.findRelease(from.TargetReleaseID)
	if target == nil {
		return nil, errors.New("target disappeared")
	}
	full, ok := fullArtifact(*target)
	if !ok {
		return nil, errors.New("target has no full archive")
	}
	plan := from
	plan.Mode = KindFull
	plan.Steps = []PlanStep{{ArtifactID: full.ID, Kind: KindFull, FromReleaseID: from.FromReleaseID, ToReleaseID: target.ID, Size: full.Size, SHA256: full.SHA256}}
	plan.DownloadBytes = full.Size
	plan.SavedBytes = 0
	plan.SavedPercent = 0
	return &plan, nil
}

func (m *Manager) finishJob(productID, jobID, state, stage, message string, progress float64) {
	m.mu.Lock()
	if j, ok := m.jobs[productID]; ok && j.ID == jobID {
		j.State = state
		j.Stage = stage
		j.Message = message
		j.FinishedAt = time.Now().UTC()
		if state == JobSuccess {
			j.Progress = 1
		} else if progress > 0 {
			j.Progress = progress
		}
		if m.active == productID {
			m.active = ""
		}
		_ = m.refreshPlansLocked()
	}
	m.mu.Unlock()
}

func (m *Manager) materialize(jobID, productID string, plan Plan) (string, error) {
	stagingRoot := filepath.Join(m.root, "staging", jobID)
	if err := os.RemoveAll(stagingRoot); err != nil {
		return "", err
	}
	if err := os.MkdirAll(stagingRoot, 0o755); err != nil {
		return "", err
	}
	var product *Product
	for i := range m.catalog.Products {
		if m.catalog.Products[i].ID == productID {
			product = &m.catalog.Products[i]
		}
	}
	if product == nil {
		return "", errors.New("unknown product")
	}
	target := product.findRelease(plan.TargetReleaseID)
	if target == nil {
		return "", errors.New("unknown target release")
	}
	if plan.Mode == KindFull {
		if len(plan.Steps) != 1 || plan.Steps[0].Kind != KindFull {
			return "", errors.New("invalid full plan")
		}
		art, ok := artifactByID(*target, plan.Steps[0].ArtifactID)
		if !ok {
			return "", errors.New("full artifact not found")
		}
		cachePath, err := m.fetchArtifact(jobID, productID, plan, art, 0)
		if err != nil {
			return "", err
		}
		m.patchJob(jobID, func(j *JobView) {
			j.State = JobStaging
			j.Stage = "解包并校验新版本"
			j.Progress = 0.88
		})
		finalDir := filepath.Join(stagingRoot, "full")
		if err := ExtractFull(cachePath, finalDir); err != nil {
			return "", fmt.Errorf("解包全量包失败: %w", err)
		}
		digest, _, err := SnapshotDigest(finalDir)
		if err != nil {
			return "", err
		}
		if digest != target.TreeDigest {
			return "", errors.New("全量包内容与版本清单不一致")
		}
		return finalDir, nil
	}
	if plan.Mode != KindDelta || len(plan.Steps) == 0 {
		return "", errors.New("invalid delta plan")
	}
	m.mu.RLock()
	rec, ok := m.state.Installed[productID]
	m.mu.RUnlock()
	if !ok {
		return "", errors.New("增量更新缺少已安装版本")
	}
	baseDir := m.absInstalled(rec)
	var baseDone int64
	for i, step := range plan.Steps {
		to := product.findRelease(step.ToReleaseID)
		from := product.findRelease(step.FromReleaseID)
		if to == nil || from == nil || step.Kind != KindDelta {
			return "", errors.New("增量路线引用了不存在的版本")
		}
		art, ok := artifactByID(*to, step.ArtifactID)
		if !ok {
			return "", errors.New("增量制品不存在")
		}
		m.patchJob(jobID, func(j *JobView) {
			j.State = JobDownloading
			if len(plan.Steps) > 1 {
				j.Stage = fmt.Sprintf("下载增量包 %d/%d", i+1, len(plan.Steps))
			} else {
				j.Stage = "下载增量包"
			}
			j.BytesTotal = plan.DownloadBytes
		})
		cachePath, err := m.fetchArtifact(jobID, productID, plan, art, baseDone)
		if err != nil {
			return "", err
		}
		baseDone += art.Size
		m.patchJob(jobID, func(j *JobView) {
			j.State = JobStaging
			if len(plan.Steps) > 1 {
				j.Stage = fmt.Sprintf("应用增量包 %d/%d", i+1, len(plan.Steps))
			} else {
				j.Stage = "应用增量包"
			}
			j.Progress = 0.80 + 0.10*float64(i+1)/float64(len(plan.Steps))
		})
		meta, err := ReadDeltaMeta(cachePath)
		if err != nil {
			return "", fmt.Errorf("读取增量包元数据失败: %w", err)
		}
		if meta.SchemaVersion != 1 || meta.FromReleaseID != from.ID || meta.ToReleaseID != to.ID || meta.FromTreeDigest != from.TreeDigest || meta.ToTreeDigest != to.TreeDigest {
			return "", errors.New("增量包的源版本或目标版本不匹配")
		}
		nextDir := filepath.Join(stagingRoot, fmt.Sprintf("step-%d", i+1))
		if err := ApplyDelta(baseDir, cachePath, nextDir, meta); err != nil {
			return "", fmt.Errorf("应用增量包失败: %w", err)
		}
		if i > 0 {
			_ = os.RemoveAll(baseDir)
		}
		baseDir = nextDir
	}
	digest, _, err := SnapshotDigest(baseDir)
	if err != nil {
		return "", err
	}
	if digest != target.TreeDigest {
		return "", errors.New("增量结果与目标版本不一致")
	}
	return baseDir, nil
}

func (m *Manager) fetchArtifact(jobID, productID string, plan Plan, art Artifact, doneBase int64) (string, error) {
	if art.SHA256 == "" || art.Size <= 0 {
		return "", errors.New("制品缺少指纹或大小")
	}
	if err := SafeRelativePath(art.URL); err != nil {
		return "", fmt.Errorf("制品地址无效: %w", err)
	}
	src := filepath.Join(m.root, "repository", filepath.FromSlash(art.URL))
	cacheDir := filepath.Join(m.root, "cache", "artifacts")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	final := filepath.Join(cacheDir, art.SHA256)
	part := final + ".part"
	if hash, size, err := HashFile(final); err == nil && size == art.Size && hash == art.SHA256 {
		m.patchJob(jobID, func(j *JobView) {
			j.BytesDone = doneBase + art.Size
			j.Message = "已命中本地校验缓存"
			if j.BytesTotal > 0 {
				j.Progress = 0.80 * float64(j.BytesDone) / float64(j.BytesTotal)
			}
		})
		return final, nil
	} else if err == nil {
		_ = os.Remove(final)
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		in, err := os.Open(src)
		if err != nil {
			return "", fmt.Errorf("打不开本地演示源制品: %w", err)
		}
		st, err := in.Stat()
		if err != nil || st.Size() != art.Size {
			in.Close()
			return "", errors.New("制品大小与版本清单不一致")
		}
		offset := int64(0)
		if s, err := os.Stat(part); err == nil {
			offset = s.Size()
		}
		if offset > art.Size {
			offset = 0
		}
		out, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			in.Close()
			return "", err
		}
		if _, err := in.Seek(offset, io.SeekStart); err != nil {
			in.Close()
			out.Close()
			return "", err
		}
		if err := out.Truncate(offset); err != nil {
			in.Close()
			out.Close()
			return "", err
		}
		if _, err := out.Seek(offset, io.SeekStart); err != nil {
			in.Close()
			out.Close()
			return "", err
		}
		copied := offset
		buf := make([]byte, m.opts.ChunkSize)
		for {
			n, readErr := in.Read(buf)
			if n > 0 {
				if _, err := out.Write(buf[:n]); err != nil {
					in.Close()
					out.Close()
					return "", err
				}
				copied += int64(n)
				m.patchJob(jobID, func(j *JobView) {
					j.BytesDone = doneBase + copied
					if j.BytesTotal > 0 {
						j.Progress = 0.80 * float64(j.BytesDone) / float64(j.BytesTotal)
					}
				})
				delay := m.opts.ChunkDelay
				if m.opts.PaceDuration > 0 && plan.DownloadBytes > 0 {
					delay = time.Duration(float64(m.opts.PaceDuration) * float64(n) / float64(plan.DownloadBytes))
				}
				if delay > 0 {
					time.Sleep(delay)
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				in.Close()
				out.Close()
				return "", readErr
			}
		}
		in.Close()
		if err := out.Close(); err != nil {
			return "", err
		}
		hash, size, err := HashFile(part)
		if err != nil {
			return "", err
		}
		if size == art.Size && hash == art.SHA256 {
			if err := os.Rename(part, final); err != nil {
				return "", err
			}
			return final, nil
		}
		_ = os.Remove(part)
		lastErr = fmt.Errorf("制品 SHA-256 校验失败")
	}
	if lastErr == nil {
		lastErr = errors.New("制品校验失败")
	}
	return "", lastErr
}

// VerifyFileDigest is a small exported helper useful for CLI and diagnostics.
func VerifyFileDigest(path, expectedSHA256 string) error {
	hash, _, err := HashFile(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(hash, expectedSHA256) {
		return errors.New("sha256 mismatch")
	}
	return nil
}
