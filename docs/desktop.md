# 桌面客户端安装、升级与备份

下载包与首次启动步骤见 [README](../README.md#快速开始)。本文说明各平台的数据位置、Ubuntu 安装细节与版本迁移。

## 系统要求与运行依赖

- Windows 桌面验证范围为 Windows 11。ARM64 包中的 PostgreSQL 仍为 x64，依赖 Windows 11 ARM64 的 x64 应用兼容能力。
- macOS 要求 15 或更新版本；应用目前未提供 Apple 开发者签名或公证，下载后可能被系统安全检查阻止。
- Linux 桌面包面向 Ubuntu 24.04，不承诺其他发行版兼容。

客户端无需另装 Go、Node.js 或 PostgreSQL。Windows 包自带 WebView2；Ubuntu 由系统包管理器安装图形运行依赖。调用在线模型仍需联网并使用自己的 API Key，费用由模型服务商收取。

Windows 10 尚未完成实机验证；使用固定版 WebView2 还需按[微软部署说明](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/distribution#details-about-the-fixed-version-runtime-distribution-mode)配置运行时目录的读取和执行权限。

## 数据位置

| 平台 | 默认数据位置 |
| --- | --- |
| Windows | 软件解压目录。 |
| macOS | `~/Library/Application Support/ARTEXTrace`。 |
| Ubuntu | `~/.config/ARTEXTrace`；设置过 `XDG_CONFIG_HOME` 时，使用该配置目录下的 `ARTEXTrace`。 |

关闭窗口会停止后台任务并关闭数据库，重新打开后保留已有数据。程序运行时不要移动或删除数据目录。客户端不提供云账号、云备份或跨设备同步。

## 工作空间与运行数据

工作空间只展示用户文件和 `tasks`、`sessions`、`drafts` 产物目录，不再展示数据库、流量记录、日志或浏览器运行数据。三个产物根目录不能整体删除，其内的文件仍可查看、下载和管理；删除任务文件同样不可恢复，请先备份。

v0.5.2 起，新建和上传的工作文件保存在数据目录内的 `workspace` 子目录。历史任务文件仍在原位，无需迁移。旧版直接放在数据目录根部的普通文件不会自动移动或删除；如升级后看不到，请从备份中找到自己保存的文件，再通过工作空间上传。不要上传整个数据目录或把数据库、配置密钥当作工作文件导入。

## Ubuntu 安装与卸载

在下载目录运行以下命令。ARM64 用户将文件名中的 `amd64` 改为 `arm64`，其他版本使用实际下载的文件名：

```sh
sudo apt install ./artex-v0.5.1-desktop-linux-amd64.deb
```

安装需要管理员授权，自动安装运行依赖，并为固定路径 `/opt/artex-trace/artex` 注册专属 AppArmor 用户命名空间规则。不关闭全局防护或 WebKit 沙箱，也无需手写安全配置。

安装后请以普通用户从应用菜单启动，不要使用 `sudo` 运行客户端。安装目录须由 root 拥有且不允许其他用户写入；若安装提示目录权限不安全，请联系系统管理员核对，不要通过关闭检查或沙箱绕过错误。

升级前关闭客户端，备份用户数据目录，再用同一命令安装新版 `.deb`。

- 卸载：`sudo apt remove artex-trace`。
- 清除系统中保留的安装配置：`sudo apt purge artex-trace`。

两者都会撤销已加载的专属规则，但不会删除用户目录中的配置或数据库。

## 检查更新

「系统配置 → 版本与更新」中的「检查更新」展示本仓库的最新正式版、发行说明与当前平台的下载入口，不会自动替换程序、数据库或运行时。历史版本可从 Releases 手动下载升级。

Web 服务端按服务器的平台选择附件，不按浏览器所在电脑选择；没有匹配附件时，前往发行页查看。

## 迁移与备份

Windows 便携客户端按以下步骤迁移：

1. 关闭程序，备份整个旧软件目录。
2. 将新版本完整解压到另一个目录，保留旧目录用于回退。
3. 若新旧版本使用相同 PostgreSQL 大版本，将备份中的 `data`、`jwt.key`（如有）、自定义 `config.json`（如有）迁入新目录。自定义 Skills 按需合并，不要直接覆盖新版内置 Skills。
4. 从新目录启动，检查模型配置和历史任务。不要让新旧版本同时访问同一份数据库。

macOS 应用包升级前备份用户数据目录，再替换应用包；Ubuntu 安装版通过包管理器升级。

**不同 PostgreSQL 大版本之间不能直接复制数据库目录。** 外部数据库或其他分支的数据，应使用 PostgreSQL 逻辑导出、导入方式迁移。

发布页的 `SHA256SUMS` 可用于核对下载文件是否完整。不要将包含数据库、配置或 API Key 的软件目录或用户数据目录作为安装包转发。

## 专项工具与功能边界

- 服务器端口／服务检查、SSH 只读配置采集、Web 多账号流程验证、Android APK 检查与设备操作，需要按用途准备 Nmap、SSH、ADB、浏览器执行器等工具。浏览器采集脚本要求 Node.js 22.12 或更新版本。
- Android 已在模拟器验证；iOS 接入仍属实验功能，需要已有 Mac／Xcode 和授权设备。抓包接入不代表任意 App 或小程序都能全自动测试。
- 流量导入目前接受 scoped capture NDJSON，不直接兼容任意 HAR／Burp 文件。
