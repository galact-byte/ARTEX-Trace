# 开发与服务器部署

本文面向需要从源码构建 ARTEX Trace、部署服务器或参与开发的读者。桌面客户端的下载、安装与日常使用见 [README](../README.md)；可下载的系统与架构以对应 Release 的附件和发行说明为准。下述新增平台说明适用于 v0.5.1，源码 main 可能领先于已发布版本。

## 获取源码

```bash
git clone https://github.com/galact-byte/ARTEX-Trace.git
cd ARTEX-Trace
```

后端使用 Go，版本要求以 [`go.mod`](../go.mod) 为准；前端使用 Node.js/npm，依赖由 [`web/package-lock.json`](../web/package-lock.json) 锁定。运行 API 侦察脚本需要 Node.js 22.12 或更新版本，以及系统已有的 Chromium、Chrome 或 Edge；在 `skills/api-recon/scripts` 执行 `npm ci` 恢复锁定依赖。Dockerfile 使用 Node.js 22.x。服务器模式还需自行准备 PostgreSQL，桌面发行包则自动管理随包数据库。

仓库的 `install.sh` Docker 选项和 `docker-compose.yml` 仍拉取上游 `autumn27/artex` 镜像，不包含本仓库的独立改动。打包脚本面向 Windows、macOS、Linux 的 x64／ARM64 桌面客户端与 Web 服务端：Windows 桌面为 ZIP，macOS 桌面为包含 `.app` 的 ZIP，Linux 桌面为 Ubuntu 24.04 `.deb`；Web 服务端在 Windows 使用 ZIP，在 macOS／Linux 使用 TAR.GZ。Linux 桌面由包管理器安装依赖和固定路径的 AppArmor 规则，数据写入用户配置目录，不依赖 AppImage 解包运行。macOS 桌面要求 macOS 15，未提供 Apple 开发者签名或公证；Windows ARM64 的随包 PostgreSQL 仍使用官方 x64 版本。

构建流程审计锁定的前端与浏览器采集依赖，结果仅反映检查时的状态。运行 Next.js 开发服务之前仍应按最新公告检查依赖；桌面包使用静态导出页面，不运行 Next.js 服务。

## Windows 原生构建

在仓库根目录打开 CMD。构建器使用本机 Go 和 Node.js；PostgreSQL 目录需包含完整的 `bin`、`lib`、`share` 与许可证：

```bat
build-windows.bat -version dev-trace -postgres-dir E:\runtimes\pgsql -webview-dir E:\runtimes\webview2
```

默认不自动恢复依赖或下载 Go 工具链。首次构建缺少依赖时，确认网络和依赖来源后可加 `-restore`：

```bat
build-windows.bat -restore -version dev-trace -postgres-dir E:\runtimes\pgsql -webview-dir E:\runtimes\webview2
```

其他常用参数：

| 参数 | 用途 |
| --- | --- |
| `-skip-frontend` | 复用已有的 `server/webui/dist/index.html` 及静态资源。 |
| `-webview-dir E:\runtimes\webview2` | 客户端必填，附带完整的 WebView2 固定版运行时与 `LICENSE.txt`。 |
| `-server` | 生成 Web 服务端，不带桌面窗口、WebView2 和便携数据库，需要外部 PostgreSQL；不需指定运行时目录。 |

客户端产物名为 `artex-<版本>-desktop-windows-amd64.zip`，双击免密进入工作台。服务端产物名为 `artex-<版本>-web-windows-amd64.zip`，保留密码认证；可复用前端构建：

```bat
build-windows.bat -version dev-trace -skip-frontend -server
```

解压服务端包后，把 `config.example.json` 复制为 `config.json`，填写数据库配置，再运行 `start.bat`。默认使用 8787 端口；仅供本机访问时可运行 `artex.exe -addr 127.0.0.1:8787`。首次用浏览器访问时设置管理员密码。桌面客户端与服务端分别使用各自的数据目录；两种使用方式之间的数据迁移需自行备份和导入数据库。

产物位于 `dist/`，同时生成 `SHA256SUMS`。构建器拒绝覆盖同名 ZIP。随包运行时的版本、官方来源、校验方式与许可证要求见 [`scripts/windows-runtimes.json`](../scripts/windows-runtimes.json) 和[第三方组件声明](../THIRD_PARTY_NOTICES.md)。

构建和启动脚本使用 CMD；Agent 执行命令时仍由 norma SDK 使用 PowerShell。额外命令行工具需自行准备相应 Windows 版本。

## 使用 macOS／Linux Web 服务端包

从 Releases 选择 `web-darwin-<架构>.tar.gz`（macOS）或 `web-linux-<架构>.tar.gz`（Linux），其中 `amd64` 是 x64、`arm64` 是 ARM64。完整解压后，把 `config.example.json` 复制为 `config.json`，填写已准备好的外部 PostgreSQL 连接；数据库配置格式见下文。

在解压目录中启动：

```bash
./start.sh -addr 127.0.0.1:8787
```

浏览器打开 `http://127.0.0.1:8787`，首次访问时设置管理员密码。服务端包不需要 Go 或 Node.js 才能启动，但专项测试工具仍需按用途准备。上述命令只监听本机；远程访问请按下文配置监听地址与 HTTPS 反向代理。

首次部署或升级时请先使用独立测试数据库，确认配置与任务行为后再迁移日常数据。服务端用户数据保存在运行目录内，应由运行账户拥有写入权限；停止服务后再备份或移动目录。

## 从源码运行服务器版

以下命令在 Bash 环境执行。先准备 PostgreSQL 数据库，再在仓库根目录建立 `config.json`，例如：

```json
{
  "database": {
    "host": "127.0.0.1",
    "port": 5432,
    "user": "artex",
    "password": "替换为数据库密码",
    "dbname": "artex",
    "sslmode": "disable"
  },
  "skill_dir": "skills"
}
```

该示例用于本机数据库连接。远程连接的地址、凭据和 TLS 配置应按自己的数据库环境填写。其他配置方式见 [`config.example.json`](../config.example.json)；环境变量 `ARTEX_PG_DSN` 优先于文件中的数据库配置。

构建并嵌入前端，再启动服务器：

```bash
cd web
npm ci
npm run build:static
cd ..
mkdir -p server/webui/dist
cp -R web/out/. server/webui/dist/
CGO_ENABLED=0 go build -tags embedui -o artex ./cmd/artex
./artex -addr 127.0.0.1:8787 -proxy 127.0.0.1:8788
```

打开 `http://localhost:8787`，首次进入时设置管理员密码，再通过界面配置并激活模型。上述命令只监听本机；需要远程访问时，自行配置监听地址和反向代理。

模型也可通过 `ANTHROPIC_API_KEY` 或 `OPENAI_API_KEY` 等环境变量配置；使用界面管理配置更方便。服务器进程的运行账户需要能访问数据库、Skills 目录和所需命令行工具。

## HTTPS 反向代理

静态页面、API 和 SSE 共用后端端口。Nginx 需要关闭缓冲，确保实时活动流及时送达。配置自己的证书后，可参考：

```nginx
server {
    listen 443 ssl;
    server_name your.domain.com;
    ssl_certificate /path/to/fullchain.pem;
    ssl_certificate_key /path/to/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:8787;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
    }
}
```

默认无需设置 `NEXT_PUBLIC_SSE_BASE`。只有 SSE 与页面不同源时，才在前端构建期设置它；它不会读取容器启动后的新值。

## 连接 MCP 服务

在系统设置中选择 `http`（Streamable HTTP）或 `sse`（旧版 SSE）。旧版 SSE 通常填写服务的 `/sse` 地址；认证请求头按服务要求配置，例如 `Authorization=Bearer <token>`。

## 本地开发与测试

```bash
./dev.sh
```

开发脚本启动后端（8787）、流量代理（8788）和前端（5173）。可分别运行：

```bash
go run ./cmd/artex
cd web && npm run dev
```

测试后端使用 `go test ./...`，数据库相关测试需要可访问的独立测试数据库；不要指向保存日常数据的数据库。仅预览模拟界面时可在 Bash 中运行：

```bash
cd web
NEXT_PUBLIC_MOCK=1 npm run dev
```

模拟模式不代表真实目标或模型调用的测试结果。

## 维护者：托管 CI 发行

正式标签由 `.github/workflows/release.yml` 在 GitHub 托管运行器上构建。依赖检查、六平台原生测试、Ubuntu 双架构安装验收和更新界面检查全部通过，且 12 个包的来源与哈希核对无误后，直接公开正式 Release，不默认停在草稿。门禁失败时禁止发布；已发布的标签与附件不应替换，修正版使用新版本号。

同次运行的 `release-verification-evidence` 保存 `SHA256SUMS` 和 12 份构建回执，不包含安装包。维护者还应复核截图，发布后回读标签、正文、附件与哈希；写操作发生网络错误时先检查远端状态，不盲目重试。发行正文取自 `releases/<版本>.md`，不重复写 GitHub 发布页已有的版本标题。

## 升级与数据

「系统配置 → 版本与更新」从本仓库 Releases 检查最新正式版，展示发行说明，并提供与当前交付类型、服务器系统和架构匹配的已发布附件。此功能只查询版本信息，不会自动替换程序或重启；检查失败时可以直接访问发行页面。

源码部署请在备份数据库、配置和 Skills 后拉取本仓库代码，重新构建并重启；桌面客户端按[迁移与备份说明](desktop.md#迁移与备份)操作。Docker 部署应重新构建镜像，不在容器内替换程序。

PostgreSQL 不同大版本之间不能直接复制数据目录，需要按数据库升级或逻辑迁移方式处理。程序启动时的表结构迁移不能替代 PostgreSQL 大版本迁移，也不能替代升级前备份。
