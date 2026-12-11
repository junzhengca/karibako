<div align="center">
  <img src="docs/assets/karibako.png" width="128" height="128" alt="Karibako mascot peeking over four stacked boxes">

  <h1>Karibako</h1>

  <p><strong>为每个编程 Agent 提供一台独立、可随时销毁的虚拟机。</strong></p>

  <p>
    <a href="https://github.com/junzhengca/karibako/releases"><img src="https://img.shields.io/github/v/release/junzhengca/karibako?include_prereleases&style=flat-square&color=24292f&labelColor=57606a" alt="Latest release"></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-24292f?style=flat-square&labelColor=57606a" alt="MIT License"></a>
    <img src="https://img.shields.io/badge/hosts-Windows%2011%20Home%20%7C%20Linux%20KVM%20%7C%20macOS%20HVF-24292f?style=flat-square&labelColor=57606a" alt="Supported hosts">
    <img src="https://img.shields.io/badge/network-zero%20NIC%20(--nic%20none)-24292f?style=flat-square&labelColor=57606a" alt="Zero NIC isolation">
  </p>

  <p>
    <a href="README.md">English</a> | 简体中文
    &nbsp;·&nbsp;
    <a href="#安装或升级">安装</a>
    &nbsp;·&nbsp;
    <a href="#快速上手运行你的第一个沙箱">快速上手</a>
    &nbsp;·&nbsp;
    <a href="#为什么不用-worktree-或-docker">为什么用 VM？</a>
    &nbsp;·&nbsp;
    <a href="#架构概览">架构概览</a>
  </p>
</div>

直接在宿主机上跑多个编程 Agent（或自动化测试循环）很快就会出问题：两个 Agent 抢占 `localhost:3000`、重置彼此的 Postgres 数据库、并行编译吃光内存，或者一条误操作命令直接碰到你的真实代码库和密钥。Karibako 为编程 Agent 提供离线隔离的 Linux 和 Windows 虚拟机。导入指定的 Git 提交，在客户机中运行构建和测试，再导出需要审查的提交和产物。移动端测试可使用每个沙箱独享的 Android 模拟器，或在 Mac 上运行的 iOS 模拟器。宿主机与客户机的要求见[支持的平台](#支持的平台)。

### 同一个仓库，七个并行 Agent，零冲突

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/before-after-dark.gif">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/before-after-light.gif">
    <img alt="使用 Karibako 前后并行运行七个编程 Agent 的对比演示" src="docs/assets/before-after-light.gif" width="100%">
  </picture>
</p>

<p align="center"><sub><em>并行 Agent 工作流示意界面（适用于任意宿主机编程 Agent 或编排脚本）。</em></sub></p>

```sh
# 基于 HEAD 拉起两台离线虚拟机——各自拥有独立内核、磁盘、localhost:3000 和 :5432
karibako create fix-a --repo . --ref HEAD
karibako create fix-b --repo . --ref HEAD

karibako task fix-a test &
karibako task fix-b test &
wait

# 将提交与 /artifacts 导出到本地暂存仓库，合并前直接 git diff 审查
karibako export fix-a --commits --artifacts
```

## 为什么不用 Worktree 或 Docker？

| 痛点 | Git Worktree | Docker / Devcontainer | 云端沙箱 | **Karibako** |
| --- | :---: | :---: | :---: | :---: |
| 并行监听 `localhost:3000` 与 Postgres `:5432` | ✗ 端口冲突 | 需手动改端口映射 | ✓ | **✓ 每台 VM 独立回环** |
| 隔离 `~/.aws`、`.env` 与上级目录 | ✗ 共享宿主机文件 | 共享守护进程 / 挂载 | ✓ | **✓ 完整 VM 内核与磁盘** |
| 硬性 vCPU 与内存上限（防并行编译 OOM 卡死） | ✗ | 需额外配置 | ✓ | **✓ `karibako.toml` 限额** |
| 默认离线（防止密钥或代码外泄） | ✗ | 默认桥接联网 | ✗ | **✓ `-nic none` (virtio-serial)** |
| 支持 **Windows 11 家庭版**（无需 Hyper-V） | ✓ | 依赖 Docker Desktop | ✓ | **✓ 原生 WHPX** |
| 本地零延迟、零云端按量费用 | ✓ | ✓ | ✗ | **✓ 运行在本地笔记本** |
| 内置 `git diff` 导出与防误删保护 | ✓ | ✗ | 视平台而定 | **✓ `karibako export`** |

### 似曾相识？

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/social-frustrations-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/social-frustrations-light.png">
    <img alt="本地编程 Agent 沙箱常见痛点示意图" src="docs/assets/social-frustrations-light.png" width="100%">
  </picture>
</p>

<p align="center"><sub><em>常见本地编程 Agent 故障场景综合示意。</em></sub></p>

## 为什么选择 Karibako？

- **彻底告别端口和文件冲突：** 两个 Agent 可以同时监听 `localhost:3000`、修改文件、跑集成测试——每台虚拟机都有独立的内核、私有写时复制磁盘和本地回环网络。
- **保护宿主机干净与安全：** 你的真实 Git 工作区、API 密钥、环境变量和 Docker Socket 都留在宿主机上。客户机默认没有网卡（`-nic none`），只能看到你明确导入的提交或目录快照。
- **专为 Agent 审查闭环打造：** Docker 和 Podman 也能做环境隔离，但 Karibako 开箱即提供完整的编程 Agent 工作流——导入 Git 提交、执行任务、导出提交到本地暂存仓库，合并前直接用 `git diff` 审查所有改动。
- **带保护的销毁机制：** `karibako destroy` 在删除虚拟机前会自动检查客户机工作区与产物目录是否有未提交或未导出的成果，避免工作被静默丢失。

## Karibako 适合你吗？

**适合使用，如果你：**
- 需要在同一个仓库上**并行运行多个编程 Agent**，或运行自动化的“尝试-测试-对比”循环。
- 希望在 Windows 11 x64、原生 Linux x64（Ubuntu / Fedora）、WSL2 或 macOS（Apple Silicon / Intel）上获得**虚拟机级别的强隔离**，又不想手动折腾 cloud-init、SSH 密钥和虚拟网络。
- 希望拥有**离线、可复现的沙箱**，所有改动和产物先审查再合入主工作区。

**暂时不太适合，如果你：**
- 使用 **Windows on Arm**（尚未完成硬件验证，见[支持的平台](#支持的平台)）。
- 需要在沙箱内**直接访问公网**（例如每次运行都在线执行 `npm install` 或 `pip install`）。客户机默认无网卡；依赖需来自代码仓库、带校验和的本地工具包（pack），或宿主机显式授权的 HTTP 服务。
- 需要现成的 Docker Hub 镜像或 GPU 直通。Karibako 默认使用含 BusyBox、Git 和 OpenSSH 的精简 Alpine Linux 镜像。Linux 和 Windows 客户机都可通过项目工作区或工具包补充所需工具。

## 典型使用场景

- **多 Agent 并行修 Bug 与 A/B 方案对比：** 基于同一个 `HEAD` 拉起两个沙箱（`fix-a`、`fix-b`），交给不同的 Agent 或 Prompt 分别尝试修复。两边同时起服务、跑全量测试互不干扰，最后导出两个分支直接 `git diff` 对比优劣。
- **安全运行不可信代码或高风险重构：** 让 Agent 在一次性虚拟机里跑数据库迁移、Shell 脚本或第三方 PR 测试。宿主机的 `.env` 密钥、SSH 私钥和主工作区完全不会挂载进客户机。
- **自动化评估与迭代闭环：** 用宿主机脚本编排 Karibako——从基线提交启动干净的虚拟机、应用候选补丁、运行回归测试、回收导出的产物与退出码并决策下一步修改。这一闭环同样适合探索“递归自我改进”（让 Agent 安全地修改并测试自己的代码）。
- **多版本工具链并行共存：** 在 `karibako.toml` 中声明资源配额、初始化脚本和命名任务，并通过带 SHA-256 校验的**可复用工具包（pack）**（例如离线 Go 工具链）按项目装配不同编译器版本，不污染宿主机 `PATH`。
- **在宿主机浏览器里预览沙箱内的开发服务：** 在客户机本地回环启动 Web 服务后，用 `karibako forward fix-parser 8000 3000` 按需把单个端口转发到宿主机 `127.0.0.1:8000`，无需给虚拟机开放外部网络。

## 支持的平台

所有受支持的宿主机默认运行与宿主机架构匹配的 Alpine Linux 3.23.4 客户机。项目可配置 [Ubuntu 24.04、Debian 12 或自定义校验镜像](docs/linux-guests.md)。在启用 WHPX 的原生 Windows x64 宿主机上，也可使用自行准备并固定校验和的 `.qcow2` 镜像运行 [Windows x64 客户机](docs/windows-guests.md)。

| 宿主机环境 | 虚拟化方案 | 支持的客户机 | 安装与离线指南（英文） |
| --- | --- | --- | --- |
| Windows 11 x64 | QEMU + Windows Hypervisor Platform (WHPX) | Linux x86-64 和 [Windows x86-64](docs/windows-guests.md) | [Windows setup](docs/setup.md) |
| 原生 Linux x86-64（Ubuntu 24.04、Fedora 41） | Linux QEMU + KVM | Linux x86-64 | [Native Linux setup](docs/linux.md) |
| 原生 macOS（Apple Silicon arm64 与 Intel x86-64） | macOS QEMU + Hypervisor.framework (HVF) | Linux arm64（Apple Silicon）或 x86-64（Intel） | [Native macOS setup](docs/macos.md) |
| Windows 11 Home x64 上 WSL2 内的 Alpine 3.23.4 x86-64（已于 AMD Ryzen AI 9 HX 370 验证） | Linux QEMU + 嵌套 KVM | Linux x86-64 | [WSL2 setup and lifecycle test](docs/wsl2.md) |

Windows on Arm 和其他 Linux 宿主机发行版尚待验证。

### 移动端测试

- **Android。** 在使用 KVM 的 Linux x86-64 或使用 WHPX 的 Windows x64 上，可为每个 Linux 沙箱授权一个由宿主机运行的独立 Android 模拟器。Gradle 和 ADB 在 Linux 客户机内运行。[Android 模拟器配置](docs/android.md)
- **iOS。** 可在装有 Xcode 的 Mac 上为沙箱分配独立的 iOS 模拟器。Mac 上的工作进程运行 `xcodebuild`，再将日志和测试产物返回客户机。Linux 或 Windows 宿主机通过 SSH 连接 Mac 工作进程。[iOS 模拟器配置](docs/ios.md)

## 安装或升级

当前预览版本为 [v0.2-beta](https://github.com/junzhengca/karibako/releases/tag/v0.2-beta)。安装脚本使用预编译二进制，无需提前安装 Go 或克隆代码仓库。

**Windows 11 x64** —— 在普通用户权限的 PowerShell 中执行：

```powershell
$setup = Join-Path $env:TEMP 'karibako-install.ps1'
Invoke-WebRequest -UseBasicParsing https://raw.githubusercontent.com/junzhengca/karibako/main/install.ps1 -OutFile $setup -ErrorAction Stop
& $setup
```

**Linux x86-64（Ubuntu、Fedora 或 WSL2 Alpine 3.23）和 macOS（Apple Silicon 或 Intel）** 使用同一个安装脚本。请在普通用户账户下执行。

```sh
curl -fsSL -o karibako-install.sh https://raw.githubusercontent.com/junzhengca/karibako/main/install.sh && sh karibako-install.sh
```

（在没有 `curl` 的精简 Alpine 环境中，请使用 `wget -O karibako-install.sh https://raw.githubusercontent.com/junzhengca/karibako/main/install.sh && sh karibako-install.sh`。）

在 macOS 上，请参阅 [macOS 安装指南](docs/macos.md)了解 Homebrew、QEMU 和 Hypervisor.framework 的要求。

安装脚本会自动完成以下步骤：
- 下载并校验预编译 CLI，配置 QEMU 与宿主机依赖，拉取固定校验和的 Alpine 基础镜像，并启动一台一次性虚拟机完成真实启动校验后，才切换当前生效的 `karibako`。
- Windows 与 Linux 涉及系统配置变更时可能请求管理员权限；macOS 全程以普通用户安装（无需 `sudo`，缺少 QEMU 时自动通过 Homebrew 安装）。如果 Windows 提示重启或 Linux 提示重新登录，请按提示操作后再次运行同一条安装命令。
- 在只有 root Shell 的精简 Alpine WSL2 发行版中，请运行 `sh karibako-install.sh --user YOUR_LINUX_USERNAME` 指定你的普通用户。
- **升级方法：** 直接重新运行上述同一条安装命令即可。Karibako 会完整保留现有沙箱、导出结果、工具包以及自定义 `KARIBAKO_HOME`。从 v0.2-beta 升级前，请阅读[升级指南](docs/upgrade.md)（英文），了解变更内容、如何用 `--check` 预先检查以及如何用 `--select` 回退。离线安装与源码构建请参考上方的平台指南。

运行 `karibako install versions` 可查看 PATH 找到的程序、当前激活的受管理安装，以及所选 `KARIBAKO_HOME` 中仍在运行的监控进程版本。如果其他目录遮蔽了受管理的安装，报告会列出该目录。宿主机限制进程检查时，旧版监控进程的路径可能无法读取。

### 验证安装脚本

上面的命令从 `main` 下载安装脚本，该脚本固定到最新发布的版本。v0.2-beta 之后的版本还会把 `install.sh` 和 `install.ps1` 作为发布附件提供。它们固定到该版本，并与发布包一样带有签名，因此之后对 `main` 的修改不会影响它们。运行前如需检查，请从同一版本下载脚本和 `karibako.sigstore.json`，再用 [GitHub CLI](https://cli.github.com/) 验证。将 `TAG` 替换为版本标签：

```sh
base=https://github.com/junzhengca/karibako/releases/download/TAG
curl -fsSLO "$base/install.sh" && curl -fsSLO "$base/karibako.sigstore.json"
gh attestation verify install.sh --bundle karibako.sigstore.json --repo junzhengca/karibako \
  --cert-identity https://github.com/junzhengca/karibako/.github/workflows/release.yml@refs/tags/TAG
sh install.sh
```

在 Windows 上，从同一版本下载 `install.ps1`，对它运行同样的 `gh attestation verify` 命令，然后运行 `.\install.ps1`。验证失败的安装脚本不要运行。安装脚本随后会用同一签名验证它下载的发布包。详见[发布签名](docs/releases.md#release-signatures)。

## 快速上手：运行你的第一个沙箱

以下示例使用默认的 Alpine Linux 客户机。使用 Windows 客户机时，请参阅[基础镜像配置与 PowerShell 快速上手](docs/windows-guests.md#configure-a-project-for-windows-guests)。

### 1. 创建虚拟机并执行命令

```sh
karibako create fix-parser --repo . --ref HEAD
karibako exec fix-parser -- git status --short
karibako shell fix-parser
```

- 客户机内命令均以非特权用户 `agent` 在 `/workspace` 目录下执行。
- 在 `exec`、`run` 或前台 `task` 中按 Ctrl+C 会向客户机命令发送 SIGINT；2 秒后仍在运行则发送 SIGTERM，再过 2 秒发送 SIGKILL。在 Linux 客户机上，Karibako 随后会终止该命令进程组中剩余的进程，因此即使命令忽略 SIGINT，也会在按下 Ctrl+C 约 5 秒后结束。
- **工作区导入模式：**
  - `--repo . --ref HEAD`（默认）：导入指定 Git 提交及其完整历史。
  - `--repo PATH --snapshot`：直接复制整个目录（包含未提交、未跟踪和 `.gitignore` 忽略的文件，但跳过 `.git`），请谨慎选择导入目录。
  - 不传 `--repo`：初始化一个全新的空白 `/workspace`。
- 在 `/workspace` 中提交代码改动，并将需要带回宿主机的构建产物、日志或测试报告写入 `/artifacts`。


支持 OpenSSH 的编辑器可以使用 `karibako ssh-config NAME` 生成的连接配置。将输出保存为 SSH 配置文件，在编辑器中选择其中的 `Host` 别名，再打开 Linux 客户机的 `/workspace` 或 Windows 客户机的 `C:\workspace`。重新创建同名沙箱后，请生成新的配置。

报告状态或结果的命令接受 `--json`，在标准输出打印一个带有顶层 `schema_version` 的 JSON 文档。1.x 兼容规则见 [JSON 输出说明](docs/json-output.md)。

自动化脚本可以使用 `karibako --error-format=json COMMAND`。命令失败时，标准错误的最后一行是包含 `code`、`message` 和 `exit_code` 的 JSON，进程退出码与默认模式相同。根据 `code` 判断失败原因，使用 `message` 向用户显示详情。退出码、稳定错误码以及每个命令的参数见 [CLI 参考](docs/cli.md#exit-status-and-errors)。

沙盒锁默认不等待，被占用时立即以 `busy_lock` 失败。并行自动化可以加上全局参数 `--lock-timeout DURATION`（例如 `karibako --lock-timeout 2m exec NAME -- make`），在期限内以退避方式重试获取沙盒锁。超时后命令仍以 `busy_lock` 失败，并在消息中写出持有锁的会话，例如 `exec PID 4242`。按 Ctrl-C 可停止等待。

### 2. 导出并在合并前审查

```sh
karibako export fix-parser --commits --artifacts
```

随后把导出分支拉取到宿主机代码库中检查差异：

- **PowerShell（Windows）：**
  ```powershell
  $state = if ($env:KARIBAKO_HOME) { $env:KARIBAKO_HOME } else { Join-Path $env:LOCALAPPDATA Karibako }
  git fetch (Join-Path $state staging.git) refs/heads/fix-parser
  git diff HEAD FETCH_HEAD
  ```
- **Linux（原生 / WSL2）：**
  ```sh
  git fetch "${KARIBAKO_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/karibako}/staging.git" refs/heads/fix-parser
  git diff HEAD FETCH_HEAD
  ```
- **macOS：**
  ```sh
  git fetch "${KARIBAKO_HOME:-$HOME/Library/Application Support/Karibako/data}/staging.git" refs/heads/fix-parser
  git diff HEAD FETCH_HEAD
  ```

以上是新数据目录的默认路径。`karibako install versions` 会报告正在使用的 `data_home`，包括沿用自早期版本的目录。

命令行打印的导出目录中保存了 SHA-256 校验回执，以及从 `/artifacts` 回收的全部文件。

### 3. 暂停、恢复与销毁

- `karibako stop fix-parser` 与 `karibako start fix-parser` 可随时关停与重启虚拟机，完整保留客户机磁盘状态。
- 运行 `karibako logs fix-parser --source console --tail 25 --follow` 查看并持续跟踪客户机启动日志。`supervisor` 选择宿主机监控日志，`android` 选择模拟器日志。`--tail 0` 仅显示新日志，按 Ctrl-C 退出。
- `karibako destroy fix-parser` 会先校验 `/workspace` 的 Git 状态与 `/artifacts` 文件均已导出，确认无遗漏后再删除虚拟机。
- 如果 `destroy` 提示某条较早的 Git stash 尚未保存，请在沙箱内执行提示中的 `git tag` 命令，再在主机上运行 `karibako export fix-parser --commits` 保存这条 stash。
- 如果你明确希望丢弃整块磁盘（包括未导出的修改与文件），请使用 `karibako destroy fix-parser --discard`。

## 项目配置、工具包与宿主机服务

运行 `karibako init --task test -- go test ./...` 生成最小配置，再用 `karibako plan --repo .` 检查配置。使用 `--distro ubuntu` 可选择其他 Linux 预设。使用 `--guest windows --image FILE --image-sha256 HEX` 可选择已准备的 Windows 基础镜像。命令会保留已有的 `karibako.toml`。

在代码库根目录创建 `karibako.toml`，即可声明虚拟机资源、一次性初始化钩子和命名任务。即使导入的是历史 Git 提交，CLI 也会从宿主机当前目录读取该文件；如果初始化命令失败，沙箱会保留以便排查。

```toml
[resources]
vcpus = 2
memory_mib = 1024
disk_gib = 12

[hooks]
setup = [["sh", "scripts/prepare.sh"]]

[tasks]
test = ["sh", "scripts/test.sh"]
```

- `karibako plan --repo .` 可在不启动虚拟机的前提下，预览最终解析出的资源配置、工具包、钩子、任务与服务授权。
- `karibako task fix-parser test` 在沙箱内运行已声明的命名任务。
- **可复用工具包（packs）：** 在代码库之外提供带 SHA-256 校验的 Linux 二进制工具与安装脚本。
- **宿主机服务授权（service grants）：** 无需给虚拟机开放外部网络，即可按仓库粒度显式授权访问指定的宿主机 HTTP 端点（例如只读 Bazel 缓存或本地 Sidecar）。

离线 Go 工具包、Bazel 缓存、HTTP Sidecar 以及端口转发的完整配置示例见 [Extensions and examples](docs/extensions.md)。

## 架构概览

你的编程 Agent、IDE 或自动化编排程序运行在**宿主机**上（LLM 密钥和真实代码库都留在宿主机），通过 `karibako` CLI 在独立的 Linux 或 Windows 虚拟机内执行命令、构建、启服务和跑测试。每台虚拟机拥有独立内核、私有写时复制磁盘以及纯本地回环网络（`-nic none`）。所有宿主机与客户机之间的控制、SSH 执行、端口转发、文件传输以及显式授权的 HTTP 服务流量，都通过单一的 `virtio-serial` 通道（`org.karibako.control`）经 `yamux` 多路复用传输。

[移动端测试服务](#移动端测试)会在宿主机上运行 Android 模拟器，或在 Mac 工作进程中运行 iOS 模拟器。沙箱通过当前代码工作区的授权访问这些服务。

```mermaid
flowchart LR
    subgraph Host["宿主机 OS (Windows x64、Linux 或 macOS)"]
        Agent["编程 Agent / 开发者 / 编排脚本"]
        CLI["karibako CLI (exec / shell / export / forward)"]
        subgraph Sup["单 VM 监控进程 (karibako _supervise)"]
            Mgmt["HTTP 控制接口 (127.0.0.1, Bearer Token)"]
            Proxy["SSH TCP 代理 (127.0.0.1)"]
            Mux["yamux 客户端"]
            Broker["宿主机 HTTP 服务代理 (Broker)"]
            QMP["QMP 控制 (stdio)"]
        end
        Store["KARIBAKO_HOME (基础 qcow2 / 增量盘 / 密钥 / 导出)"]
        Upstream["已授权的宿主机 HTTP(S) 服务"]
    end

    subgraph VMM["QEMU (q35 或 virt, WHPX、KVM 或 HVF, -nic none)"]
        QEMUCore["QMP + vCPU / 内存"]
        VirtIO["virtio-serial + virtio-blk + ISO9660"]
    end

    subgraph Guest["Linux 或 Windows 客户机 (仅回环网络)"]
        Bridge["karibako-guestbridge (yamux 服务端)"]
        SSHD["sshd (127.0.0.1:22, 仅 agent 公钥)"]
        Svc["本地服务监听 (127.0.0.1:PORT)"]
        Work["客户机命令、工作区和产物"]
    end

    Agent -->|"create / exec / task / export"| CLI
    CLI -->|"status / stop / force"| Mgmt
    CLI -->|"Ed25519 SSH"| Proxy
    Proxy -->|"宿主机 → 客户机流"| Mux
    Mux -->|"客户机 → 宿主机流"| Broker
    Broker -->|"白名单 HTTP/1.1"| Upstream
    QMP -->|"ACPI 关机"| QEMUCore
    Mux <-->|"本地回环 TCP"| VirtIO
    Store -.->|"只读基础盘 + 增量盘 + seed.iso"| VirtIO
    VirtIO <-->|"org.karibako.control"| Bridge
    Bridge -->|"SSH"| SSHD
    SSHD -->|"以 agent 用户运行"| Work
    Work -->|"HTTP/1.1"| Svc
    Svc -->|"service.key + 服务名"| Bridge
```

### 核心设计要点

- **宿主机驱动执行边界：** Agent 与编排循环留在宿主机上，通过 `karibako` 经 SSH 驱动沙箱。由于客户机配置了 `-nic none`，即使在虚拟机内部启动工具或 Agent 进程，也没有直接访问公网的能力，只能通过宿主机 HTTP 代理访问显式授权的端点。
- **单 VM 独立后台监控进程：** 启动沙箱时会分离出 `karibako _supervise NAME` 后台进程，独占 `running.lock` 文件锁、接管 QEMU 的 QMP `stdio` 管道、绑定本地回环临时端口，并利用操作系统机制确保监控进程退出时自动终止 QEMU。
- **无网卡的 `virtio-serial` 通道：** 客户机内的 `karibako-guestbridge` 在 `org.karibako.control` 上运行 `yamux` 服务端，将宿主机发起的流转发到 `sshd`（`127.0.0.1:22`），并将客户机发起的服务请求（携带每台 VM 独立的 `service.key` 认证）反向路由给宿主机服务代理。
- **基础镜像校验与首次启动。** 每台虚拟机从私有 `qcow2` 增量盘启动，底层镜像经过校验。`seed.iso`（卷标 `CIDATA`）提供每台虚拟机的 Ed25519 SSH 密钥、客户机桥接程序以及首次启动配置。Linux 使用 cloud-init，Windows 使用预先配置的启动程序或 Cloudbase-Init。
- **带校验的导入导出边界：** 宿主机 Git 与产物传输均实施大小配额、Git pack 膨胀校验及跨平台安全路径检查；导出时写入不可变的内容寻址目录（`exports/NAME/RECEIPT_SHA256/`）并在 `staging.git` 固定引用。

```mermaid
flowchart LR
    Create["create (增量盘 + seed.iso + 导入 + 工具包 + 钩子)"]
    Run["exec / task / shell / forward (共享会话锁)"]
    Export["export (pack 校验 → staging.git + exports/NAME/SHA256)"]
    Destroy["destroy (校验工作区与导出回执，或 --discard)"]

    Create --> Run
    Run --> Export
    Export --> Destroy
    Run -.->|"stop / start 保留 disk.qcow2"| Run
```

### 各平台详细架构文档

三大平台共享相同的客户机 `yamux` 桥接协议与导出存储模型，在底层分别使用原生操作系统能力：

| 层级 | Windows x64 | Linux x64（原生与 WSL2） | macOS（Apple Silicon 与 Intel） |
| --- | --- | --- | --- |
| 虚拟化与 QEMU 参数 | WHPX（`WinHvPlatform.dll`），`-machine q35 -accel whpx` | KVM（`/dev/kvm`），`-machine q35 -accel kvm -cpu host` | HVF（`kern.hv_support`），`-machine virt,highmem=on`（`arm64` UEFI）或 `q35`（`amd64`），`-accel hvf -cpu host` |
| 监控进程约束 | Windows Job Object（`KILL_ON_JOB_CLOSE`）、`DETACHED_PROCESS` | `setsid`、`runtime.LockOSThread()` + `Pdeathsig: SIGKILL` | `setsid`、`karibako _guard`（`kqueue EVFILT_PROC NOTE_EXIT`）+ 进程组 |
| 状态目录保护 | 受保护的 NTFS DACL（仅 `SYSTEM` 与当前用户 SID） | 严格 `0700` 权限与 `euid` 归属校验 | 严格 `0700` 权限与 `euid` 归属校验 |
| 文件锁机制 | `LockFileEx`（非阻塞共享锁 / 排他锁） | `flock`（非阻塞 `LOCK_SH` / `LOCK_EX`） | `flock`（非阻塞 `LOCK_SH` / `LOCK_EX`） |
| 默认 `KARIBAKO_HOME` | `%LOCALAPPDATA%\Karibako` | `${XDG_DATA_HOME:-$HOME/.local/share}/karibako` | `~/Library/Application Support/Karibako/data` |
| 详细架构文档（英文） | [Windows x64 architecture](docs/architecture-windows.md) | [Linux (Native KVM & WSL2) architecture](docs/architecture-linux.md) | [macOS (HVF) architecture](docs/architecture-macos.md) |

运行 `karibako support-bundle NAME report.tar.gz --check` 可预览本地诊断归档。去掉 `--check` 即可生成归档。归档包含宿主机诊断代码、组件版本，以及每个现有日志中最多 256 行脱敏记录。日志中只保留已识别的诊断事件或脱敏标记，分享前请先检查归档。

## 隔离边界与限制

- **虚拟机隔离：** 每台客户机拥有私有 `qcow2` 增量盘、独立 Ed25519 SSH 密钥、`virtio-serial` 控制连接且无虚拟网卡。Windows 通过 Job Object 将 QEMU 生命周期绑定到监控进程；Linux 通过父进程死亡信号（`Pdeathsig`）在监控进程退出时终止 QEMU；macOS 通过 `kqueue` 守卫进程监控监控进程退出。
- **不进入客户机的内容：** 宿主机代码库、环境变量、各类密钥以及 Docker Socket 均不暴露给客户机。（使用 `--snapshot` 时需注意，显式导入的目录本身可能包含敏感凭据。）
- **恢复与导出检查范围：** 导出与销毁保护覆盖工作区中的 Git 状态和产物目录中的文件。Linux 使用 `/workspace` 和 `/artifacts`，Windows 使用 `C:\workspace` 和 `C:\artifacts`。执行 `export` 或 `destroy` 前，请先停止客户机内的后台写入进程。
- **客户机工具。** 默认 Alpine 客户机配有 BusyBox、Git、OpenSSH 和客户机桥接程序。Windows 客户机使用自行准备的基础镜像，其中需包含 VirtIO 驱动、Git for Windows 和 OpenSSH Server。
- **适用定位：** 当前配置面向本地开发场景。更多信息请参阅 [QEMU security model](https://www.qemu.org/docs/master/system/security.html)。
- **报告漏洞：** 请按照 [SECURITY.md](SECURITY.md)（英文）中的说明私下报告安全问题，不要创建公开 issue。

## 免责声明

本项目为作者的个人项目，并非 Google 官方支持的产品，与 Google 没有任何关联，也不代表 Google 的立场或背书。

## 许可证

本项目基于 [MIT 许可证](LICENSE) 开源。
