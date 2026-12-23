# XFlyUpdater

用 Go + Wails 编写的 Windows 软件安装与维护管理器：可检查环境、从官方直链下载安装 XVoice，并对更新器安装的软件执行启动、更新检查、修复和卸载。当前只管理 XFS 自有软件，托管对象为 XVoice；第三方 swift 不在范围内。

## 交付内容

| 路径 | 内容 |
|---|---|
| `release/XFlyUpdater-Setup-1.0.0.exe` | XFlyUpdater安装包。只安装管理器，不含 XVoice |
| `release/XFlyUpdater-1.0.0.zip` | 完整交付包：正式安装包、Windows/Linux CLI、Bash 入口、使用说明和源码 |
| `dist/XFlyUpdaterCLI.exe` | 独立控制台程序。双击打开黑窗口，按数字菜单操作 |
| `dist/XFlyUpdaterCLI.sh` | Bash 启动入口。Git Bash 调用 `XFlyUpdaterCLI.exe`，Linux/WSL 调用 Linux 版 |
| `dist/XFlyUpdaterCLI-linux-amd64` | Linux x86-64 控制台程序 |
| `docs/XFlyUpdaterCLI.md` | 发布仓库和 HTTP API 说明 |

## 桌面端

### 真实模式

安装包运行后，程序以真实模式启动，配置保存在 `%LOCALAPPDATA%\XFlyUpdater\config.json`。

- 第一次启动显示 XVoice 位置设置。找不到可以稍后设置。
- 可以选择任意目录，目录中必须有 `XVoice.exe`。版本优先从目录名读取，读不到时读取 exe 的版本资源。
- 保存的位置每次启动都会重新校验。文件不存在时显示“未找到”。
- 未安装或未定位 XVoice 时提供“下载安装”和“选择已有安装”。下载安装会先要求选择一个空文件夹（可新建）；已有安装则直接选择目录。
- “下载安装”使用 XVoice 官网发布的 3.8.17 绿色版直链，固定校验大小 63,650,850 字节和 SHA-256。界面显示已下载字节、总量和百分比；未完成的 `.part` 支持 Range 续传。下载后校验 SHA-256，解压到目标目录旁的临时目录，确认 `XVoice.exe` 和版本后再切换到目标文件夹并保存位置。缓存位于 `%LOCALAPPDATA%\XFlyUpdater\downloads`。
- 可以启动当前已定位的 XVoice，并跟踪进程是否退出。
- 启动前检查运行环境：读取 `XVoice.runtimeconfig.json`，校验 x64 的 `.NET Runtime 8`（`Microsoft.NETCore.App 8.0.x`）。缺失时界面显示“缺少运行环境”警告、禁用启动并说明所需组件；「获取 .NET 8」打开微软官方下载页。安装运行时会自动重新检查，也可点击右上角重新扫描。XVoice.exe 需要管理员权限时通过标准 Windows UAC 提示启动。
- 只有由 XFlyUpdater 下载安装的 XVoice 会记录安装归属，卡片上显示“由 XFlyUpdater 安装”，主操作只保留「启动」和「更新 ▾」：点击「更新」执行版本检查；点右侧下拉箭头可选择「修复」「更改位置」「卸载」。手动选择的已有安装仍只有「启动」「更改位置」，不会被更新器删除。
- 「更新」先比较安装版本与当前构建固定的官方版本；已是最新时只提示当前版本，不改文件。若登记的是更新器安装的旧版本，则下载校验并更新到固定版本。
- 「修复」会重新校验官方安装包、解压自检后替换程序文件；完成前旧版本保持可用，替换或保存失败会恢复旧版本。安装完成后原程序目录中的旧文件会被新版本替换，个人录音和文档不清除。
- 「卸载」需要确认且要求 XVoice 已退出，只删除更新器拥有并登记的程序目录，同时移除安装记录；下载缓存保留，方便以后再次安装。个人录音等用户文档和 .NET 运行环境保留。
- 真实模式已接入首次“下载并安装”、已有安装的启动/改位置，以及更新器安装的 XVoice 的「启动」「更新」与下拉菜单中的修复/更改位置/卸载。其中「更新」目前只对照本构建固定的官方版本，尚未接入在线版本清单或自动升级；不会在后台擅自修改已安装的 XVoice。

### 卸载

- 从“设置 → 应用”卸载，或运行安装目录中的 `Uninstall.exe`。卸载会删除 XFlyUpdater 的程序文件、桌面和开始菜单快捷方式、卸载登记、安装目录下的 WebView `data`，以及 `%LOCALAPPDATA%\XFlyUpdater` 里的配置、下载包缓存和运行数据。
- 由 XFlyUpdater 下载安装的 XVoice 可以在更新器的下拉菜单中先选择「卸载」，需确认且要求进程已退出；只删除该程序目录并清除登记，个人录音等文档保留。手动选择“已有安装”的 XVoice 不归更新器所有，不提供该操作。
- 直接卸载 XFlyUpdater 默认不删除 XVoice，也不删除 .NET Runtime。XVoice 是独立软件，已有安装更不属于 XFlyUpdater；.NET 是系统共享运行库，可能还有其他软件使用。保留的 XVoice 仍可独立使用。

### 演示模式

源码直接运行时是合成演示模式，数据在 exe 同级的 `data` 目录。演示载荷只有 XVoice，用于验证文件级增量更新、全量兜底、校验失败回滚和启动。

演示的 3.8.16 → 3.8.17：增量约 186 KB，全量约 4.67 MB。这里的版本和文件都是合成数据，不是从真实 XVoice 提取的安装包。

## 控制台 CLI

双击 `dist\XFlyUpdaterCLI.exe`，会停留在黑窗口：

```text
1. 初始化发布仓库
2. 发布一个版本
3. 查看已经发布的版本
4. 校验发布仓库里的文件
5. 启动更新下载服务
6. 退出
```

向导只发布 XVoice。按提示输入版本号、软件本体目录和版本说明即可，不需要记命令。默认仓库位置是 `D:\XFlyUpdater-Releases`。

发布的是软件本体目录：目录里的普通文件与安装后生效的文件布局一致。CLI 生成的全量/增量 ZIP 是给更新客户端使用的文件载荷，不是安装器。第三方 swift 不参与发布。

高级命令行参数和 HTTP 接口见 [docs/XFlyUpdaterCLI.md](docs/XFlyUpdaterCLI.md)。

## 构建与测试

环境：Windows、Go 1.27、Wails v2.17。前端是静态 HTML/CSS/JS，不需要 Node 或 npm。安装包使用 NSIS 3.x（MUI2 标准 Windows 安装向导）编译。

```powershell
# 桌面端、Windows CLI 和 NSIS 安装包
powershell -ExecutionPolicy Bypass -File scripts\build.ps1
```

```bash
# Bash：Git Bash 或 Linux/WSL；同时生成 Linux CLI
bash scripts/build-server.sh
```

```powershell
go test ./... -count=1
```

测试覆盖：

- 版本数值比较、全量打包、增量生成与应用、损坏增量回退全量、健康检查失败回滚、损坏基线拒绝增量；
- ZIP 路径穿越拒绝、启动进程跟踪、Windows UAC 提权启动；
- 真实模式的位置校验、首次跳过、稍后添加、文件缺失检测；
- 官方直链下载的进度、断点、大小与 SHA-256 校验，安装归属、修复替换、失败保留旧版及卸载清理；
- .NET Runtime 读取、版本兼容判断、缺失时阻止启动；
- 服务端发布不可变、深校验、篡改检测、HTTP 查询建议、Range 下载。

## 代码结构

```text
app.go, main.go, window_*.go       Wails 桌面适配、窗口
frontend/dist/                     界面静态文件
internal/updater/                  更新引擎、全量/增量算法
internal/demo/                     合成演示源（仅 XVoice）
internal/realcenter/               真实模式的位置、归属、环境检查、启动、下载安装与修复/卸载
internal/repository/               发布仓库、增量生成、校验、HTTP 服务
cmd/xflyupdater-cli/               交互式 CLI 和服务端命令
installer/                         NSIS 安装脚本 setup.nsi 和安装载荷
release/                           安装包和安装说明
dist/                              编译好的 CLI
docs/                              文档
scripts/                           构建脚本
```

## 已知限制

- 客户端「更新」目前只对照本构建固定的官方 XVoice 版本 `3.8.17`：已是最新时只提示；若登记为更新器安装的旧版本，则下载校验并更新到该固定版本。尚未动态查询官网或 CLI 仓库的新版本，不会后台自动升级。
- 服务端 CLI 可以发布、校验和通过 HTTP 提供全量/增量文件，但桌面客户端尚未接入这套仓库协议；在 CLI 发布新版本不会让已安装的 XFlyUpdater 自动出现更新提示。真实模式也没有使用增量补丁更新已安装的 XVoice。
- 服务端只有只读查询/下载接口，没有账号、鉴权、TLS、限流和发布签名。默认监听 `127.0.0.1:8787`，不要直接暴露到公网。
- 增量算法是文件级增量。单个大文件只改少量字节时仍会传输整个文件。
- Linux CLI 已交叉编译，并检查了构建信息；本机没有 WSL 发行版，未在 Linux 上运行测试。
- Windows 安装包和主程序未做代码签名；正式对外分发前应补充代码签名，避免 SmartScreen 警告。
