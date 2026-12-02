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

以上为旧版预算界面示意；v0.5.3 调整了界面布局，预算控制方式不变。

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

截图使用旧版界面和本地示例数据；新版布局有所调整。

</details>

## 快速开始

### 选择下载包

前往 [Releases](https://github.com/galact-byte/ARTEX-Trace/releases)，在对应版本的 **Assets** 中下载。普通本机使用选择桌面客户端；需要通过浏览器访问时选择 Web 服务端。

- **Windows 桌面客户端**：x64 选择 `desktop-windows-amd64.zip`，ARM64 选择 `desktop-windows-arm64.zip`。自带 PostgreSQL 与 WebView2，完整解压后双击使用。
- **macOS 桌面客户端（预览）**：选择 `desktop-darwin-amd64.zip` 或 `desktop-darwin-arm64.zip`，解压后打开 `ARTEX Trace.app`。要求 macOS 15 或更新版本；目前未提供 Apple 开发者签名或公证，下载后可能被系统安全检查阻止。
- **Ubuntu 桌面客户端**：Ubuntu 24.04 x64 选择 `desktop-linux-amd64.deb`，ARM64 选择 `desktop-linux-arm64.deb`，按[安装说明](docs/desktop.md#ubuntu-安装与卸载)使用系统包管理器安装。不承诺其他发行版兼容。
- **Web 服务端**：选择名称中带 `web` 的对应系统与架构包。连接外部 PostgreSQL，通过浏览器使用管理员密码登录；配置方法见[部署文档](docs/development.md)。

Windows 桌面验证范围为 Windows 11；ARM64 包的 PostgreSQL 仍为 x64，需要系统的 x64 应用兼容能力。可下载平台以对应 Release 的附件为准。

### 启动桌面客户端

1. Windows 完整解压到有写入权限的目录，macOS 解压应用包，Ubuntu 按安装说明安装；不要在压缩包内运行。
2. Windows 双击 `artex.exe`，macOS 打开 `ARTEX Trace.app`，Ubuntu 从应用菜单打开 ARTEX Trace。等待启动完成后进入工作台，无需设置登录密码。
3. 打开「LLM 配置」，填写模型服务地址、模型名称与 API Key，测试连接并设为激活。
4. 在「任务」中点击「新建任务」，填写本地测试对象与目标，按需设置 Token 预算后启动。
5. 在任务详情查看执行进展、发现和待审批操作；需要中断时暂停或取消任务。

客户端无需另装 Go、Node.js 或 PostgreSQL；模型服务需使用自己的 API Key，费用由服务商收取。专项测试按用途另需 Nmap、ADB 等工具，移动端与流量导入的限制见[使用说明](docs/desktop.md#专项工具与功能边界)。

## 升级与备份

v0.5.3 起，受支持的 Desktop 和独立 Web 安装可在「系统配置 → 版本与更新」下载并校验新版，待任务与会话空闲后确认重启安装；Docker、包管理器安装和外部托管部署仍按原部署方式更新。v0.5.2 及更早版本需先从 Releases 手动升级一次。升级前请备份数据；不要让新旧版本同时访问同一份数据库，也不要跨 PostgreSQL 大版本直接复制数据库目录。

各平台的数据位置、Ubuntu 安装卸载和 Windows 数据迁移步骤见[桌面客户端指南](docs/desktop.md)。不要将包含数据库、配置或 API Key 的数据目录作为安装包转发。

## 文档

- [桌面客户端指南](docs/desktop.md)：安装卸载、数据位置、升级与备份。
- [开发与部署](docs/development.md)：Web 服务端配置、源码运行与构建。
- [架构说明](docs/architecture.md) · [第三方组件声明](THIRD_PARTY_NOTICES.md)。

## 项目来源

本项目基于 [Autumn-27/ARTEX](https://github.com/Autumn-27/ARTEX) 的 **0.3.15** 版本独立维护，上游基线为 [`e6ec569`](https://github.com/galact-byte/ARTEX-Trace/commit/e6ec56999175509551a1e43a3ee3b053d0941bd9)。保留原项目与贡献者的版权和许可证；原作者仓库目前已停止公开访问。

- Agent 能力使用 [norma](https://github.com/Autumn-27/norma)，资产同步对接 [ScopeSentry](https://github.com/Autumn-27/ScopeSentry)。
- 审批详情展示参考 [AegisHook](https://github.com/RuoJi6/AegisHook/blob/main/web/src/components/CallDetail.vue)，其他参考包括 [Cairn](https://github.com/oritera/Cairn)。

## 许可与免责声明

本项目采用 [AGPL-3.0](LICENSE)。仅限个人学习、源码研究与本地隔离环境验证，不得用于线上系统测试或实际渗透测试，即使已获授权也不例外。

完整使用限制、合规责任与免责条款见[许可与免责声明](docs/disclaimer.md)。
