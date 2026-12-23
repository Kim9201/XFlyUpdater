package realcenter

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"xflyupdater/internal/updater"
)

func DefaultXVoiceTarget() string {
	if _, err := os.Stat(`D:\`); err == nil {
		return `D:\XFS\Apps\XVoice\3.8.17`
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "XFS", "Apps", "XVoice", XVoiceVersion)
	}
	return filepath.Join(os.TempDir(), "XFS", "Apps", "XVoice", XVoiceVersion)
}

func jobActive(job *updater.JobView) bool {
	if job == nil {
		return false
	}
	switch job.State {
	case updater.JobSuccess, updater.JobFailed, updater.JobRolledBack:
		return false
	default:
		return true
	}
}

func (c *Center) patchJob(fn func(*updater.JobView)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.job != nil {
		fn(c.job)
	}
}

func (c *Center) failJob(message string) {
	c.patchJob(func(j *updater.JobView) {
		j.State = updater.JobFailed
		j.Stage = "安装失败"
		j.Message = message
		j.FinishedAt = time.Now().UTC()
	})
}

// StartInstall validates an empty target directory and starts the pinned
// official download, verification and extraction in the background.
func (c *Center) StartInstall(productID, targetDir string) error {
	if productID != "xvoice" {
		return errors.New("当前只支持安装 XVoice")
	}
	target, err := filepath.Abs(strings.TrimSpace(targetDir))
	if err != nil || strings.TrimSpace(targetDir) == "" || filepath.Dir(target) == target {
		return errors.New("请选择一个有效的安装文件夹")
	}
	if st, err := os.Stat(target); err == nil {
		if !st.IsDir() {
			return errors.New("安装位置不是文件夹")
		}
		entries, err := os.ReadDir(target)
		if err != nil {
			return fmt.Errorf("无法读取目标文件夹: %w", err)
		}
		if len(entries) > 0 {
			return errors.New("目标文件夹不是空的。请新建一个空文件夹，已有安装请用“选择已有安装”")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("无法检查安装位置: %w", err)
	}
	parent := filepath.Dir(target)
	if st, err := os.Stat(parent); err != nil || !st.IsDir() {
		return errors.New("安装位置的上级目录不存在，请先创建目录")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.cfg.Products[productID]; exists {
		return errors.New("已经保存了 XVoice 的安装位置，请直接启动或更改位置")
	}
	if jobActive(c.job) {
		return errors.New("已有安装任务正在进行，请稍候")
	}
	now := time.Now().UTC()
	source := c.source
	c.job = &updater.JobView{
		ID: fmt.Sprintf("install-%s-%d", productID, now.UnixNano()), ProductID: productID,
		State: updater.JobQueued, Stage: "准备下载", Message: "正在准备官方安装包",
		Mode: "download-install", TargetVersion: source.Version, Progress: 0,
		BytesTotal: source.Size, StartedAt: now,
	}
	go c.runInstall(target)
	return nil
}

func (c *Center) runInstall(target string) {
	source := c.source
	archive, err := c.fetchOfficialArchive()
	if err != nil {
		c.failJob("下载失败：" + err.Error())
		return
	}
	c.patchJob(func(j *updater.JobView) {
		j.State = updater.JobStaging
		j.Stage = "正在解压并检查文件"
		j.Message = "正在解压并检查软件文件"
		j.Progress = 1
		j.BytesDone = source.Size
		j.BytesTotal = source.Size
	})
	parent := filepath.Dir(target)
	stage, err := os.MkdirTemp(parent, "."+filepath.Base(target)+".installing-*")
	if err != nil {
		c.failJob("创建临时安装目录失败：" + err.Error())
		return
	}
	defer os.RemoveAll(stage)
	extracted := filepath.Join(stage, "extracted")
	if err := updater.ExtractFull(archive, extracted); err != nil {
		c.failJob("解压失败：" + err.Error())
		return
	}
	inner := filepath.Join(extracted, filepath.FromSlash(source.InnerDir))
	location, err := Resolve("xvoice", inner)
	if err != nil {
		c.failJob("安装包内容校验失败：" + err.Error())
		return
	}
	if location.Version != source.Version {
		c.failJob(fmt.Sprintf("安装包版本不符：期望 %s，实际 %s", source.Version, location.Version))
		return
	}
	c.patchJob(func(j *updater.JobView) {
		j.State = updater.JobHealth
		j.Stage = "正在自检并登记"
		j.Message = "正在自检 XVoice"
	})
	if _, err := os.Stat(target); err == nil {
		if err := os.Remove(target); err != nil {
			c.failJob("无法写入目标文件夹：" + err.Error())
			return
		}
	}
	if err := os.Rename(inner, target); err != nil {
		c.failJob("写入安装目录失败：" + err.Error())
		return
	}
	final, err := Resolve("xvoice", target)
	if err != nil || final.Version != source.Version {
		_ = os.RemoveAll(target)
		if err == nil {
			err = fmt.Errorf("版本为 %s，期望 %s", final.Version, source.Version)
		}
		c.failJob("安装后自检失败：" + err.Error())
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg.Products["xvoice"] = final
	wasCompleted := c.cfg.Completed
	c.cfg.Completed = true
	if err := c.saveLocked(); err != nil {
		delete(c.cfg.Products, "xvoice")
		c.cfg.Completed = wasCompleted
		c.job.State = updater.JobFailed
		c.job.Stage = "安装失败"
		c.job.Message = "保存安装记录失败：" + err.Error()
		c.job.FinishedAt = time.Now().UTC()
		return
	}
	c.job.State = updater.JobSuccess
	c.job.Stage = "安装完成"
	c.job.Message = "XVoice " + source.Version + " 安装完成"
	c.job.Progress = 1
	c.job.FinishedAt = time.Now().UTC()
}

func (c *Center) fetchOfficialArchive() (string, error) {
	source := c.source
	cacheDir := filepath.Join(c.base, "downloads")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	complete := filepath.Join(cacheDir, "XVoice-"+source.Version+"-official.zip")
	part := complete + ".part"
	valid := func(path string) bool {
		if st, err := os.Stat(path); err != nil || st.Size() != source.Size {
			return false
		}
		hash, _, err := updater.HashFile(path)
		return err == nil && hash == source.SHA256
	}
	if valid(complete) {
		c.patchJob(func(j *updater.JobView) {
			j.State = updater.JobVerifying
			j.Stage = "正在校验已下载的官方安装包"
			j.Message = "已命中校验通过的安装包缓存"
			j.Progress = 1
			j.BytesDone = source.Size
			j.BytesTotal = source.Size
		})
		return complete, nil
	}
	var existing int64
	if st, err := os.Stat(part); err == nil {
		if st.Size() > source.Size {
			_ = os.Remove(part)
		} else {
			existing = st.Size()
		}
	}
	if existing < source.Size {
		req, err := http.NewRequest(http.MethodGet, source.URL, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", "XFlyUpdater/1.0")
		if existing > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existing))
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		flags := os.O_CREATE | os.O_WRONLY
		switch resp.StatusCode {
		case http.StatusOK:
			existing = 0
			flags |= os.O_TRUNC
		case http.StatusPartialContent:
			if existing == 0 {
				return "", errors.New("下载源返回了不完整的响应")
			}
			flags |= os.O_APPEND
		default:
			return "", fmt.Errorf("下载源返回 HTTP %d", resp.StatusCode)
		}
		out, err := os.OpenFile(part, flags, 0o644)
		if err != nil {
			return "", err
		}
		c.patchJob(func(j *updater.JobView) {
			j.State = updater.JobDownloading
			j.Stage = "正在下载 XVoice " + source.Version
			j.Message = "正在从 XFlySim 官方下载 XVoice"
			j.BytesDone = existing
			j.BytesTotal = source.Size
			j.Progress = float64(existing) / float64(source.Size)
		})
		buf := make([]byte, 32*1024)
		written := existing
		lastReport := time.Now()
		var copyErr error
		for {
			n, readErr := resp.Body.Read(buf)
			if n > 0 {
				if _, err := out.Write(buf[:n]); err != nil {
					copyErr = err
					break
				}
				written += int64(n)
				if time.Since(lastReport) >= 80*time.Millisecond || written >= source.Size {
					lastReport = time.Now()
					c.patchJob(func(j *updater.JobView) {
						j.BytesDone = written
						j.BytesTotal = source.Size
						j.Progress = float64(written) / float64(source.Size)
					})
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				copyErr = readErr
				break
			}
		}
		closeErr := out.Close()
		if copyErr != nil {
			return "", copyErr
		}
		if closeErr != nil {
			return "", closeErr
		}
		if written != source.Size {
			return "", fmt.Errorf("下载不完整：已下载 %d 字节，应为 %d 字节（可重试续传）", written, source.Size)
		}
	}
	c.patchJob(func(j *updater.JobView) {
		j.State = updater.JobVerifying
		j.Stage = "正在校验下载文件"
		j.Message = "正在校验 SHA-256"
		j.BytesDone = source.Size
		j.BytesTotal = source.Size
		j.Progress = 1
	})
	hash, size, err := updater.HashFile(part)
	if err != nil {
		return "", err
	}
	if size != source.Size || hash != source.SHA256 {
		_ = os.Remove(part)
		return "", errors.New("SHA-256 校验失败，已删除下载文件")
	}
	_ = os.Remove(complete)
	if err := os.Rename(part, complete); err != nil {
		return "", err
	}
	return complete, nil
}
