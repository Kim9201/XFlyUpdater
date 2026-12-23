package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"xflyupdater/internal/repository"
)

const interactiveHelp = `主菜单输入数字即可使用，也可直接输入以下高级命令：
  help                                      显示帮助
  version                                   显示 CLI 版本
  init --repo <目录>                        初始化发布仓库
  publish --repo <目录> --product <ID> --version <版本> --dir <软件本体目录> [选项]
                                              发布软件本体文件，自动生成全量/增量（不是发布安装器 exe）
  list --repo <目录> [--json]               查看已发布版本
  verify --repo <目录> [--quick]            校验仓库（默认深校验）
  serve --repo <目录> [--addr 127.0.0.1:8787]
                                              启动只读更新服务；Ctrl+C 停止服务并返回本提示符
  cd <目录>                                 切换当前目录
  pwd                                       显示当前目录
  exit / quit                               退出 CLI

提示：路径有空格时用双引号包起来；一次性命令均在一行内输入。
  例如：publish --repo D:\releases --product xvoice --version 3.8.18 --dir "D:\my build"
`

type interactiveSession struct {
	scanner *bufio.Scanner
	out     io.Writer
	errOut  io.Writer
	repo    string
}

func defaultInteractiveRepo() string {
	if custom := strings.TrimSpace(os.Getenv("XFS_RELEASE_REPO")); custom != "" {
		return custom
	}
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(`D:\`); err == nil {
			return `D:\XFlyUpdater-Releases`
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "XFlyUpdater-Releases")
	}
	return "XFlyUpdater-Releases"
}

func runInteractive(in io.Reader, out, errOut io.Writer) int {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	s := &interactiveSession{scanner: scanner, out: out, errOut: errOut, repo: defaultInteractiveRepo()}
	fmt.Fprintln(out, "XFlyUpdater CLI "+cliVersion)
	fmt.Fprintln(out, "第一次使用不用记命令，直接输入菜单前面的数字即可。")
	for {
		s.printMenu()
		line, ok := s.readLine()
		if !ok {
			if err := scanner.Err(); err != nil {
				fmt.Fprintln(errOut, "读取输入失败:", err)
				return 1
			}
			fmt.Fprintln(out)
			return 0
		}
		if line == "" {
			continue
		}
		if len(line) == 1 && line[0] >= '1' && line[0] <= '6' {
			keepGoing := s.runMenuChoice(line)
			if !keepGoing {
				return 0
			}
			continue
		}
		fields, err := splitCLIArgs(line)
		if err != nil {
			fmt.Fprintln(errOut, "输入有误:", err)
			continue
		}
		if len(fields) == 0 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "exit", "quit", "q":
			fmt.Fprintln(out, "已退出。")
			return 0
		case "help", "?":
			fmt.Fprint(out, interactiveHelp)
			continue
		case "menu":
			continue
		case "clear", "cls":
			// Works in conhost/Windows Terminal and common Unix terminals.
			fmt.Fprint(out, "\x1b[H\x1b[2J\x1b[3J")
			continue
		case "cd":
			if len(fields) != 2 {
				fmt.Fprintln(errOut, "用法: cd <目录>")
				continue
			}
			if err := os.Chdir(fields[1]); err != nil {
				fmt.Fprintln(errOut, "切换目录失败:", err)
				continue
			}
			if dir, err := os.Getwd(); err == nil {
				fmt.Fprintln(out, dir)
			}
			continue
		case "pwd":
			if dir, err := os.Getwd(); err == nil {
				fmt.Fprintln(out, dir)
			}
			continue
		}
		code := run(fields, out, errOut)
		if code != 0 {
			fmt.Fprintf(out, "命令未完成（退出码 %d）。可以输入 menu 回主菜单，输入 help 查看高级命令。\n", code)
		}
	}
}

func (s *interactiveSession) printMenu() {
	fmt.Fprintln(s.out, "\n------------------------------------------------------------")
	fmt.Fprintf(s.out, " 发布仓库：%s\n", s.repo)
	fmt.Fprintln(s.out, " 1. 初始化发布仓库（第一次使用先选这个）")
	fmt.Fprintln(s.out, " 2. 发布一个版本（打包软件本体文件，自动生成全量包和增量包）")
	fmt.Fprintln(s.out, " 3. 查看已经发布的版本")
	fmt.Fprintln(s.out, " 4. 校验发布仓库里的文件")
	fmt.Fprintln(s.out, " 5. 启动更新下载服务")
	fmt.Fprintln(s.out, " 6. 退出")
	fmt.Fprint(s.out, "XFlyUpdater> ")
}

func (s *interactiveSession) readLine() (string, bool) {
	if !s.scanner.Scan() {
		return "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(s.scanner.Text(), "\ufeff")), true
}

// ask prints a prompt and reads one answer. Enter accepts the default value.
// Surrounding single or double quotes are removed, so Explorer's "Copy as path"
// can be pasted directly.
func (s *interactiveSession) ask(label, defaultValue string) (string, bool) {
	fmt.Fprint(s.out, label)
	if defaultValue != "" {
		fmt.Fprintf(s.out, " [默认: %s]", defaultValue)
	}
	fmt.Fprint(s.out, "：")
	value, ok := s.readLine()
	if !ok {
		return "", false
	}
	if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
		value = strings.TrimSpace(value[1 : len(value)-1])
	}
	if value == "" {
		value = defaultValue
	}
	return value, true
}

func (s *interactiveSession) pause() bool {
	fmt.Fprint(s.out, "\n按回车键返回主菜单…")
	_, ok := s.readLine()
	return ok
}

func (s *interactiveSession) runMenuChoice(choice string) bool {
	switch choice {
	case "1":
		return s.guideInit()
	case "2":
		return s.guidePublish()
	case "3":
		return s.guideList()
	case "4":
		return s.guideVerify()
	case "5":
		return s.guideServe()
	case "6":
		fmt.Fprintln(s.out, "已退出。")
		return false
	}
	return true
}

func (s *interactiveSession) guideInit() bool {
	fmt.Fprintln(s.out, "\n[1. 初始化发布仓库]")
	path, ok := s.ask("仓库保存位置", s.repo)
	if !ok {
		return false
	}
	repo, err := repository.Init(path)
	if err != nil {
		// Already initialized is a friendly, recoverable state for a beginner.
		if existing, openErr := repository.Open(path); openErr == nil {
			s.repo = existing.Dir
			fmt.Fprintf(s.out, "这个位置已经有发布仓库了：%s\n可以直接进入第 2 步发布版本。\n", repoDir(existing))
		} else {
			fmt.Fprintln(s.errOut, "初始化失败：", err)
		}
	} else {
		s.repo = repo.Dir
		fmt.Fprintf(s.out, "发布仓库创建成功：%s\n仓库里会自动生成 catalog.json 和 artifacts 文件夹，不需要手工修改。\n", repo.Dir)
	}
	return s.pause()
}

func repoDir(repo *repository.Repository) string { return repo.Dir }

func (s *interactiveSession) requireRepo() (*repository.Repository, bool) {
	repo, err := repository.Open(s.repo)
	if err != nil {
		fmt.Fprintf(s.out, "还找不到可用的发布仓库：%s\n请先回到主菜单选择 1 初始化。\n", s.repo)
		return nil, false
	}
	return repo, true
}

func (s *interactiveSession) guidePublish() bool {
	fmt.Fprintln(s.out, "\n[2. 发布新版本]")
	repo, ok := s.requireRepo()
	if !ok {
		return s.pause()
	}
	fmt.Fprintln(s.out, "要发布的软件：XVoice（当前唯一托管的 XFS 自有软件）")
	opts := repository.PublishOptions{
		ProductID: "xvoice", Name: "XVoice", Kind: "voice",
		LaunchExecutable: "XVoice.exe", Summary: "驾驶舱语音通讯",
		Channel: "stable", OS: "windows", Arch: "amd64", MaxDeltas: 5,
	}
	version, ok := s.ask("版本号（只能是数字和点，例如 1.0.0 或 0.15.170）", "")
	if !ok {
		return false
	}
	if version == "" {
		fmt.Fprintln(s.out, "版本号不能为空，已取消发布。")
		return s.pause()
	}
	opts.Version = version
	dir, ok := s.ask(`软件本体目录（已安装或绿色解压后的文件目录，不是安装器 exe；可直接粘贴完整路径）`, "")
	if !ok {
		return false
	}
	opts.SourceDir = dir
	notes, ok := s.ask("这个版本改了什么（可以留空，直接按回车）", "")
	if !ok {
		return false
	}
	opts.Notes = notes
	fmt.Fprintln(s.out, "正在打包并校验，请稍等…")
	result, err := repo.Publish(opts)
	if err != nil {
		fmt.Fprintln(s.errOut, "发布失败：", err)
		return s.pause()
	}
	fmt.Fprintf(s.out, "\n发布成功：%s %s\n", opts.Name, opts.Version)
	fmt.Fprintf(s.out, "  全量文件包：%s\n", humanBytes(result.FullBytes))
	fmt.Fprintf(s.out, "  增量包：%d 个", result.DeltaCount)
	if result.SkippedDeltas > 0 {
		fmt.Fprintf(s.out, "（%d 个因不比全量小已跳过）", result.SkippedDeltas)
	}
	fmt.Fprintln(s.out)
	fmt.Fprintf(s.out, "  版本 ID：%s\n", result.Release.ID)
	fmt.Fprintf(s.out, "  发布仓库：%s\n", result.CatalogPath)
	return s.pause()
}

func (s *interactiveSession) guideList() bool {
	fmt.Fprintln(s.out, "\n[3. 查看已经发布的版本]")
	if _, ok := s.requireRepo(); !ok {
		return s.pause()
	}
	if code := run([]string{"list", "--repo", s.repo}, s.out, s.errOut); code != 0 {
		fmt.Fprintln(s.errOut, "读取已发布版本失败。")
	}
	return s.pause()
}

func (s *interactiveSession) guideVerify() bool {
	fmt.Fprintln(s.out, "\n[4. 校验发布仓库]")
	if _, ok := s.requireRepo(); !ok {
		return s.pause()
	}
	fmt.Fprintln(s.out, "正在校验文件大小、SHA-256，并实际解包、应用增量，请稍等…")
	report, err := repository.Verify(s.repo, true)
	if err != nil {
		fmt.Fprintln(s.errOut, "校验失败：", err)
	} else {
		fmt.Fprintf(s.out, "校验通过。产品 %d 个，版本 %d 个，全量包 %d 个，增量包 %d 个，共 %s。\n", report.Products, report.Releases, report.FullArchives, report.DeltaArchives, humanBytes(report.ArtifactBytes))
	}
	return s.pause()
}

func (s *interactiveSession) guideServe() bool {
	fmt.Fprintln(s.out, "\n[5. 启动更新下载服务]")
	if _, ok := s.requireRepo(); !ok {
		return s.pause()
	}
	fmt.Fprintln(s.out, "服务地址：http://127.0.0.1:8787")
	fmt.Fprintln(s.out, "服务运行期间请保持这个窗口打开。")
	fmt.Fprintln(s.out, "在这个窗口按 Ctrl+C 可以停止服务，并返回菜单。")
	fmt.Fprintln(s.out)
	code := runServe([]string{"--repo", s.repo, "--addr", "127.0.0.1:8787"}, s.out, s.errOut)
	if code != 0 {
		fmt.Fprintln(s.errOut, "服务没有正常启动。")
	}
	return s.pause()
}

// splitCLIArgs is a small shell-style tokenizer for advanced raw commands.
// It supports single/double quotes and preserves Windows path backslashes.
func splitCLIArgs(line string) ([]string, error) {
	var args []string
	var current strings.Builder
	var quote rune
	inToken := false
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
				continue
			}
			if ch == '\\' && quote == '"' && i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\') {
				i++
				current.WriteRune(runes[i])
				continue
			}
			current.WriteRune(ch)
			continue
		}
		switch ch {
		case '\'', '"':
			quote = ch
			inToken = true
		case ' ', '\t':
			if inToken {
				args = append(args, current.String())
				current.Reset()
				inToken = false
			}
		default:
			current.WriteRune(ch)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, errors.New("引号没有闭合")
	}
	if inToken {
		args = append(args, current.String())
	}
	return args, nil
}
