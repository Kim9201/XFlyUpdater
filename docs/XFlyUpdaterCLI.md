# xflyupdater-cli：XFlyUpdater 更新服务端 CLI

`dist/XFlyUpdaterCLI.sh` 是独立于桌面客户端的发布侧 CLI 的 **Bash 入口**。客户端真实模式已接入从 XVoice 官网下载安装缺失产品，但尚未接入本 CLI 的在线检查/更新；服务端可以先发布版本、生成增量、深校验仓库，并以只读 HTTP API 提供查询和下载。

发行目录包含三部分：

- `XFlyUpdaterCLI.sh`：Bash 入口，自动选择当前系统的原生程序，所有参数原样转发。
- `XFlyUpdaterCLI-linux-amd64`：Go 交叉编译的 Linux x86-64 原生程序（WSL/Linux 使用）。
- `XFlyUpdaterCLI.exe`：Windows 原生程序（Git Bash/MSYS2 使用；PowerShell/CMD 也可直接调用）。

同一套命令在 Git Bash 和 Linux Bash 里写法一致；只有路径表示随系统不同。

## 直接双击：黑窗口里的交互式 CLI

[XFlyUpdaterCLI.exe](../dist/XFlyUpdaterCLI.exe) 是独立的 Windows 控制台程序（不是 Wails/WebView 桌面界面，不依赖 PowerShell 脚本）。双击它，或者不带参数执行 `dist\XFlyUpdaterCLI.exe`、`.\XFlyUpdaterCLI.exe`、`./XFlyUpdaterCLI.exe`，会打开黑窗口并显示中文数字菜单。第一次使用不用输入命令，直接按编号选择：

```text
XFlyUpdater CLI 1.0.0
第一次使用不用记命令，直接输入菜单前面的数字即可。
------------------------------------------------------------
 发布仓库：D:\XFlyUpdater-Releases
 1. 初始化发布仓库（第一次使用先选这个）
 2. 发布一个版本（打包软件本体文件，自动生成全量包和增量包）
 3. 查看已经发布的版本
 4. 校验发布仓库里的文件
 5. 启动更新下载服务
 6. 退出
XFlyUpdater> 2
```

输入 `2` 后，向导固定发布当前唯一托管的 XFS 自有软件 XVoice，依次询问版本号、软件本体目录和版本说明；不再出现没有实际产品对应的“其他软件”选项。输入 `4` 会自动校验，完成后按回车回菜单。按 `1` 默认把仓库建在 `D:\XFlyUpdater-Releases`；可直接回车接受默认值。路径可从资源管理器复制并粘贴，带引号也可以。

`serve` 会占用该窗口运行；按 `Ctrl+C` 停止 HTTP 服务后回到菜单。熟悉命令行的人仍可在 `XFlyUpdater>` 后输入 `help` 查看高级参数，或直接运行 `XFlyUpdaterCLI.exe version`、`XFlyUpdaterCLI.exe verify --repo D:\releases` 等一次性命令。高级 `publish --product <ID>` 保留通用参数接口供未来确有需求的自有软件使用，并不代表现在已有其他产品。`XFlyUpdaterCLI-linux-amd64` 是功能相同的 Linux 版本。

已实测：不带参数启动后进程保持运行等待输入；向导模式输入数字可完成 `初始化 → 发布 → 查看 → 深校验 → 退出`；高级 `help/version/init/publish/verify/list/exit` 输入也可用。Windows 下的 `XFlyUpdaterCLI.exe` 是 CONSOLE 子系统可执行文件；Linux 对应文件为交叉编译产物。

## 发布的是软件本体，不是安装器

`publish --dir` 接收的是一个**目录**，里面的普通文件必须和用户安装后生效的文件布局一致。当前只管理 XFS 自有软件，例如 XVoice 绿色版目录里有 `XVoice.exe` 等文件；CLI 打出的全量 ZIP 或增量 ZIP 只是管理器更新用的**文件载荷**，不是给普通用户双击的安装程序。

- `XFlyUpdater-Setup-1.0.0.exe` 是XFlyUpdater自己的安装包，和发布仓库里的制品不是一回事。
- `xvoice-r…-full.zip` / `-delta.zip` 是 XFS 自有软件的文件包，供后续接入客户端更新使用；桌面客户端目前从 XVoice 官网首次下载安装，尚未消费本仓库进行在线更新。
- **第三方 swift 不在托管范围**：不探测、不引导、不校验、不启动，也不作为发布示例或增量对象。若以后重新纳入第三方软件，需要另加 `vendor-installer` 全量安装器适配，不能套用本文件级增量模型。
- XVoice 本身是绿色版，解压后的软件目录适合作为软件本体输入。
- 发布前不要指向含有用户日志、缓存或安装器 exe 的运行目录；应使用干净的构建输出/已安装程序文件目录。

## 仓库与发布

### Windows：Git Bash

```bash
cd /path/to/XFlyUpdater/dist
repo='/e/releases'

./XFlyUpdaterCLI.sh init --repo "$repo"
./XFlyUpdaterCLI.sh publish --repo "$repo" \
  --product xvoice --name XVoice --summary "驾驶舱语音通讯" --kind voice \
  --launch 'XVoice.exe' --version 3.8.18 \
  --dir '/e/builds/xvoice-3.8.18' \
  --channel stable --os windows --arch amd64 --notes "修复语音显示"
./XFlyUpdaterCLI.sh list --repo "$repo"
./XFlyUpdaterCLI.sh verify --repo "$repo"
./XFlyUpdaterCLI.sh serve --repo "$repo" --addr 127.0.0.1:8787
```

### Linux / WSL

在 Linux 或 WSL 中把 `dist` 目录放到 Linux 文件系统（或保持可执行权限），然后：

```bash
cd ~/XFlyUpdater/dist
chmod +x XFlyUpdaterCLI.sh XFlyUpdaterCLI-linux-amd64   # 若复制过程丢失执行位
repo="$HOME/releases"

./XFlyUpdaterCLI.sh init --repo "$repo"
./XFlyUpdaterCLI.sh publish --repo "$repo" \
  --product xvoice --name XVoice --kind voice --launch 'XVoice.exe' \
  --version 3.8.18 --dir "$HOME/builds/xvoice-3.8.18"
./XFlyUpdaterCLI.sh verify --repo "$repo"
./XFlyUpdaterCLI.sh serve --repo "$repo" --addr 127.0.0.1:8787
```

`XFlyUpdaterCLI.sh` 也可用 `bash XFlyUpdaterCLI.sh …` 启动。Windows 的 Git Bash/MSYS/Cygwin 会选中同目录的 `XFlyUpdaterCLI.exe`；Linux/WSL 会选中 `XFlyUpdaterCLI-linux-amd64`。本机已用 Git Bash 实际跑通帮助、init、publish、verify；本机未安装 WSL 发行版，因此 Linux 二进制只完成了交叉编译与 ELF 构建信息检查，未在 Linux 内核上实跑。

### 旧式 PowerShell（可选）

```powershell
$cli = "C:\path\to\XFlyUpdater\dist\XFlyUpdaterCLI.exe"
& $cli version
& $cli init --repo E:\releases
& $cli verify --repo E:\releases
```

`--dir` 目录里的所有普通文件就是该版本的不可变载荷；不会过滤日志或缓存，发布前应传入干净的构建输出目录。发布流程：

1. 把 `--dir` 打成确定性的全量 ZIP，再解包，整树摘要与压缩前不一致就拒绝发布。
2. 从最多 N 个较新的旧版本生成文件级增量，默认 `--max-deltas 5`；`--max-deltas -1` 表示所有旧版本。
3. 每个增量立即用客户端同一套 `ApplyDelta` 从旧版全量重建并校验目标整树摘要。
4. 增量并不比全量小时跳过，不写进目录（客户端只会选比全量更便宜的路径）。
5. 所有新制品验证通过后才移入 `artifacts/`，最后原子替换 `catalog.json`。不覆盖已有版本，不修改旧版本文件或旧增量。

仓库布局与桌面演示引擎兼容：

```text
E:\releases\
  catalog.json
  artifacts\
    xvoice-r3-8-18-full.zip
    xvoice-r3-8-18-from-xvoice-r3-8-17-delta.zip
```

自有软件入口需按实际安装布局传 `--launch`：例如 XVoice 是 `XVoice.exe`。`--kind` 供客户端选择图标，XVoice 用 `voice`，其他自有软件可按界面类型选择 `client` 或 `app`。

## 校验

```bash
./XFlyUpdaterCLI.sh verify --repo "$repo" --quick   # 结构、文件大小与 SHA-256
./XFlyUpdaterCLI.sh verify --repo "$repo"           # 默认深校验
```

深校验额外解包每个全量包比对其整树摘要，并用每个增量的底座全量重建目标，检查 sha、文件清单、删除项和最终整树摘要。发布过程本身也会逐个验证新生成的增量。

## 本地 HTTP 服务

```bash
./XFlyUpdaterCLI.sh serve --repo "$repo" --addr 127.0.0.1:8787
```

默认只监听本机回环地址。每次请求重新读取 catalog，所以服务运行中用另一个终端执行 `publish`，下一次查询即可看到新版本。只读接口：

| 方法与路径 | 作用 |
|---|---|
| `GET /healthz` | 健康状态、产品数、目录生成时间 |
| `GET /api/v1` | 服务名、API 版本、端点清单 |
| `GET /api/v1/products` | 产品摘要、最新版本、版本列表 |
| `GET /api/v1/catalog` | 完整 catalog JSON |
| `GET /api/v1/check?product=xvoice&version=3.8.17` | 推荐全量或增量路径，不下载、不应用 |
| `GET\|HEAD /api/v1/artifacts/{artifactId}` | 下载制品，支持 `Range` 断点续传与 ETag |

`check` 查询参数：

- `product`：必填。
- `version`：客户端当前版本；不传表示全新安装。`v` 前缀会忽略。
- `treeDigest`：可选，客户端对当前安装目录的整树摘要。与目录中的旧版本不一致时，不推荐增量，改全量修复。
- `channel`、`platform`：默认取产品的 `stable`、`windows/amd64`。

响应示例（实际字段由已发布仓库决定）：

```json
{
  "product": "xvoice",
  "currentVersion": "1.0.0",
  "latestVersion": "1.2.0",
  "updateAvailable": true,
  "reason": "delta",
  "mode": "delta",
  "downloadBytes": 888,
  "fullBytes": 36159,
  "savedBytes": 35271,
  "savedPercent": 98,
  "steps": [
    {
      "artifactId": "delta-xvoice-r3-8-17-to-xvoice-r3-8-18",
      "kind": "delta",
      "fromReleaseId": "xvoice-r3-8-17",
      "toReleaseId": "xvoice-r3-8-18",
      "size": 888,
      "sha256": "...",
      "url": "/api/v1/artifacts/delta-xvoice-r3-8-17-to-xvoice-r3-8-18"
    }
  ]
}
```

`reason` 可取 `up_to_date`、`newer_than_catalog`（不降级）、`delta`、`full_only`、`unknown_base`、`tree_digest_mismatch`、`repair`、`not_installed`。多步增量路径每个步骤都给出大小、sha256 和下载 URL；下载端返回 `ETag`、`X-Artifact-SHA256`，支持条件请求和字节范围。范围示例：`Range: bytes=100-355` 返回 `206`。

## 当前边界

- 服务端是只读发布/查询接口，不接收上传、不远程执行安装、不做账号体系。没有权限令牌、TLS、限流、发布签名；默认回环绑定只适合本机联调，公开部署前必须补齐网关鉴权/TLS 和制品签名。
- `check` 是纯版本/摘要建议。真实客户端尚未接入它，不会基于它后台联网检查或更新已安装的 XFS 自有软件。
- 发布时默认追最近 5 个旧版本的直接增量，更老版本可经多步路径或直接全量。大仓库需要更大 `--max-deltas` 时评估生成时间与存储。

## 自动测试与构建

在 Git Bash / Linux Bash：

```bash
# Git Bash 下若 go 不在 PATH，脚本会自动使用 D:\Tools\go 的原生 Go。
bash scripts/build-server.sh

# 测试也直接走 Bash
go test ./internal/repository -count=1 -v
go test ./... -count=1
```

PowerShell 构建脚本仍保留：`scripts/build.ps1`（桌面程序、Windows CLI）和手动的 `go build -trimpath -ldflags "-s -w" -o dist\XFlyUpdaterCLI.exe ./cmd/xflyupdater-cli`。Bash 构建脚本会同时生成 Windows CLI、Linux amd64 CLI，并把 `scripts/XFlyUpdaterCLI.sh` 复制到 `dist/`。
