<p align="center">
  <img src="screenshots/trace-mark.png" width="112" alt="ARTEX 标识">
</p>

<h1 align="center">ARTEX Trace</h1>

<p align="center">
  AI 辅助安全测试工作台<br>
  在同一个界面中管理任务、控制模型用量、追溯证据与复测结果。
</p>

<p align="center">
  <a href="https://github.com/galact-byte/ARTEX-Trace/releases"><strong>下载发行版</strong></a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="docs/development.md">部署文档</a> ·
  <a href="LICENSE">开源协议</a>
</p>

ARTEX Trace 基于原作者 ARTEX 0.3.15 独立维护，提供桌面客户端与 Web 服务端。接入自己的模型服务后，可以创建测试任务、查看执行进展，在需要时审批工具调用、暂停任务或介入对话。

> 仅供学习、源码研究与本地隔离环境中的技术验证。使用前请阅读[许可与免责声明](#许可与免责声明)。

![任务详情中的预算与止损设置](screenshots/trace-budget.png)

## 功能概览

- **任务执行与接管**：按目标组织规划、执行与复核，查看最近进展和等待原因，随时暂停或介入。
- **模型用量控制**：为任务设置 Token 预算，达到预算后暂停，重启后继续累计消耗。
- **证据分级与复测**：区分“线索／待核实／已复验”，保留原始证据、历次复测结论，并导出 Markdown 报告。
- **资产与流量关联**：查看域名、IP、服务和接口关系，同步 ScopeSentry 资产，将录制流量或导入的报文关联到任务证据。
- **模型与工具扩展**：在界面中配置模型、Agent、MCP 与 Skills，检查本机专项工具是否可用。

Token 预算控制模型用量，不等同于费用封顶；异常中断的请求可能留下未知消耗，需要核对后处理。“已复验”表示 Agent 针对当前证据完成了成功复测，仍需人工复核，不能通过手动修改漏洞状态获得。

<details>
<summary>查看客户端任务页</summary>

![Windows 桌面客户端的任务页](screenshots/trace-tasks.png)

界面截图使用本地示例数据。

</details>

## 快速开始

### 选择下载包

前往 [Releases](https://github.com/galact-byte/ARTEX-Trace/releases)，在对应版本的 **Assets** 中下载。普通本机使用选择桌面客户端；需要通过浏览器访问时选择 Web 服务端。

- **Windows 桌面客户端**：x64 选择 `desktop-windows-amd64.zip`，ARM64 选择 `desktop-windows-arm64.zip`。自带 PostgreSQL 与 WebView2，完整解压后双击使用。
- **macOS 桌面客户端（预览）**：选择 `desktop-darwin-amd64.zip` 或 `desktop-darwin-arm64.zip`，解压后打开 `ARTEX Trace.app`。要求 macOS 15 或更新版本；目前未提供 Apple 开发者签名或公证，下载后可能被系统安全检查阻止。
- **Ubuntu 桌面客户端**：Ubuntu 24.04 x64 选择 `desktop-linux-amd64.deb`，ARM64 选择 `desktop-linux-arm64.deb`，按下方[安装说明](#ubuntu-桌面安装与卸载)使用系统包管理器安装。不承诺其他发行版兼容。
- **Web 服务端**：选择名称中带 `web` 的对应系统与架构包。连接外部 PostgreSQL，通过浏览器使用管理员密码登录；配置方法见[部署文档](docs/development.md)。

新增的 macOS、Ubuntu 和 Windows ARM64 桌面说明适用于 v0.5.1。正式发布前，请以现有 Release 的附件清单与发行说明为准；源码 `main` 可能包含尚未发布的功能。Windows 桌面验证范围为 Windows 11；ARM64 包中的 PostgreSQL 仍为 x64，依赖 Windows 11 ARM64 的 x64 应用兼容能力。

### 启动桌面客户端

1. Windows 完整解压到有写入权限的目录，macOS 解压应用包，Ubuntu 按下方说明安装；不要在压缩包内运行。
2. Windows 双击 `artex.exe`，macOS 打开 `ARTEX Trace.app`，Ubuntu 从应用菜单打开 ARTEX Trace。等待启动完成后进入工作台，无需设置登录密码。
3. 打开「LLM 配置」，填写模型服务地址、模型名称与 API Key，测试连接并设为激活。
4. 在「任务」中点击「新建任务」，填写本地测试对象与目标，按需设置 Token 预算后启动。
5. 在任务详情查看执行进展、发现和待审批操作；需要中断时暂停或取消任务。

启动客户端无需另装 Go、Node.js 或 PostgreSQL。Windows 包自带 WebView2；Ubuntu 由系统包管理器安装图形运行依赖。调用在线模型仍需联网并使用自己的 API Key，费用由模型服务商收取。

Windows 的数据保存在软件目录中；macOS 应用包的数据保存在 `~/Library/Application Support/ARTEXTrace`；Ubuntu 安装版通常保存在 `~/.config/ARTEXTrace`，设置过 `XDG_CONFIG_HOME` 时使用该配置目录下的 `ARTEXTrace`。关闭窗口会停止后台任务并关闭数据库，重新打开后保留已有数据。程序运行时不要移动或删除数据目录。客户端不提供云账号、云备份或跨设备同步。

### Ubuntu 桌面安装与卸载

在下载目录运行以下命令，ARM64 用户将文件名中的 `amd64` 改为 `arm64`，其他版本使用实际下载的文件名：

```sh
sudo apt install ./artex-v0.5.1-desktop-linux-amd64.deb
```

安装需要管理员授权，自动安装运行依赖，并为固定路径 `/opt/artex-trace/artex` 注册专属 AppArmor 用户命名空间规则。不关闭全局防护或 WebKit 沙箱，也无需手写安全配置。安装后请以普通用户从应用菜单启动，不要使用 `sudo` 运行客户端。安装目录须由 root 拥有且不允许其他用户写入；若安装提示目录权限不安全，请联系系统管理员核对，不要通过关闭检查或沙箱绕过错误。

升级前关闭客户端，备份上述用户数据目录，再用同一命令安装新版 `.deb`。卸载使用 `sudo apt remove artex-trace`；如需清除系统中保留的安装配置，使用 `sudo apt purge artex-trace`。两者都会撤销已加载的专属规则，但不会删除用户目录中的配置或数据库。

## 使用前须知

- **专项工具**：服务器端口／服务检查、SSH 只读配置采集、Web 多账号流程验证、Android APK 检查与设备操作，需要按用途准备 Nmap、SSH、ADB、浏览器执行器等工具。浏览器采集脚本要求 Node.js 22.12 或更新版本。
- **移动端范围**：Android 已在模拟器验证；iOS 接入仍属实验功能，需要已有 Mac／Xcode 和授权设备。抓包接入不代表任意 App 或小程序都能全自动测试。
- **流量导入格式**：目前接受 scoped capture NDJSON，不直接兼容任意 HAR／Burp 文件。
- **Windows 10**：尚未完成实机验证；使用固定版 WebView2 还需按[微软部署说明](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/distribution#details-about-the-fixed-version-runtime-distribution-mode)配置运行时目录的读取和执行权限。

## 升级与备份

「系统配置 → 版本与更新」中的「检查更新」可查看本仓库的最新正式版、发行说明与当前平台的下载入口。Web 服务端按服务器的平台选择附件，不按浏览器所在电脑选择；没有匹配附件时，可前往发行页查看。

检查更新不会自动替换程序、数据库或运行时。历史版本请直接从本仓库 Releases 手动下载升级。

Windows 便携客户端按以下步骤迁移；macOS 应用包升级前备份上述用户数据目录，再替换应用包；Ubuntu 安装版按上方说明通过包管理器升级。

1. 关闭程序，备份整个旧软件目录。
2. 将新版本完整解压到另一个目录，保留旧目录用于回退。
3. 若新旧版本使用相同 PostgreSQL 大版本，将备份中的 `data`、`jwt.key`（如有）、自定义 `config.json`（如有）迁入新目录。自定义 Skills 按需合并，不要直接覆盖新版内置 Skills。
4. 从新目录启动，检查模型配置和历史任务。不要让新旧版本同时访问同一份数据库。

**不同 PostgreSQL 大版本之间不能直接复制数据库目录。** 外部数据库或其他分支的数据，应使用 PostgreSQL 逻辑导出、导入方式迁移。

发布页的 `SHA256SUMS` 可用于核对下载文件是否完整。不要将包含数据库、配置或 API Key 的软件目录或用户数据目录作为安装包转发。

## 源码与部署

- [开发与部署文档](docs/development.md)：源码运行、构建、Web 服务端配置与平台要求。
- [架构说明](docs/architecture.md)：模块划分与任务执行流程。
- [第三方组件声明](THIRD_PARTY_NOTICES.md)：随包数据库、WebView2 与其他组件的许可信息。

构建流程会审计锁定的前端与浏览器采集依赖，结果仅反映构建时的状态。Windows 发行包使用静态前端，不运行 Next.js 服务；从源码运行 Next.js 服务前，仍应按最新安全公告检查依赖。

`install.sh` 的 Docker 选项和现有 Compose 文件仍指向上游镜像 `autumn27/artex`，并非 ARTEX Trace 发行包。部署 Trace 请使用本仓库的 Web 服务端包，或按文档从源码构建。

## 项目来源

本项目基于 [Autumn-27/ARTEX](https://github.com/Autumn-27/ARTEX) 的 **0.3.15** 版本独立维护，上游基线为 [`e6ec569`](https://github.com/galact-byte/ARTEX-Trace/commit/e6ec56999175509551a1e43a3ee3b053d0941bd9)。保留原项目与贡献者的版权和许可证；原作者仓库目前已停止公开访问。

- Agent 能力使用 [norma](https://github.com/Autumn-27/norma)，资产同步对接 [ScopeSentry](https://github.com/Autumn-27/ScopeSentry)。
- 审批详情展示参考 [AegisHook](https://github.com/RuoJi6/AegisHook/blob/main/web/src/components/CallDetail.vue)，其他参考包括 [Cairn](https://github.com/oritera/Cairn)。

## 许可与免责声明

### 开源协议

本项目采用 **GNU Affero General Public License v3.0（AGPL-3.0）** 授权，完整条款见仓库根目录的 [LICENSE](LICENSE) 文件。

这意味着任何人都可以自由使用、修改和分发本项目，但**衍生作品必须同样以 AGPL-3.0 开源**；特别地，**若你修改本项目并通过网络（如部署为在线服务）向用户提供，也必须向这些用户公开对应的完整源码**。

> ⚠️ **重要提示**：开源协议本身不限制软件的使用用途。以下的「使用限制」与「免责声明」是作者对使用者的额外约定与郑重声明，请务必遵守。

**ARTEX 仅供个人学习、代码研究与本地技术验证使用，不得用于对任何线上系统或网站发起实际测试。**

### 允许使用范围

- 仅可用于**阅读、学习与研究本项目源码**，以及在**本地隔离环境**中进行技术原理验证；
- 适用于个人学习、学术研究、代码审阅等非攻击性用途。

### 禁止事项

- **严禁使用本工具对任何网站、线上服务或联网系统发起扫描、探测、利用或攻击**（无论是否获得授权、是否为自有资产）；
- 严禁将本工具用于任何实际的渗透测试、攻防对抗或生产环境；
- 严禁将本工具用于非法入侵、数据窃取、勒索、拒绝服务或任何破坏性、犯罪性活动；
- 严禁利用本工具从事违反所在国家/地区法律法规的行为。

### 合规责任

使用者须自行遵守所在国家/地区关于网络安全、数据保护与计算机犯罪的全部法律法规（在中国大陆包括但不限于《网络安全法》《数据安全法》《个人信息保护法》及相关司法解释）。**因使用本工具产生的一切法律责任与后果，均由使用者自行承担。**

### 免责声明

本项目按“现状（AS IS）”提供，不附带任何明示或默示的担保。作者及贡献者不对使用本工具（无论使用方式是否得当）所导致的任何直接或间接损失、数据丢失、系统损坏或法律纠纷承担责任。**下载、安装或使用本项目，即表示你已阅读、理解并同意上述全部条款。**
