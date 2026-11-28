# 第三方组件说明

ARTEX Trace 基于 ARTEX 0.3.15 独立演进，保留原项目及贡献者的版权与许可。项目本身适用根目录的 LICENSE；第三方运行时适用各自许可。

## 便携 PostgreSQL

Windows 客户端包含 PostgreSQL 16.16，来自 EnterpriseDB 提供的 PostgreSQL 官方 Windows 二进制分发。只使用 bin、lib、share 三个程序目录，不包含 pgAdmin、StackBuilder 或任何现有数据库。

- PostgreSQL 许可：pgsql/server_license.txt。
- 所附依赖许可：pgsql/commandlinetools_3rd_party_licenses.txt。涉及 LGPL 的共享库仍可替换，具体条款与依赖名称以该文件为准。
- 上游项目与源代码：https://www.postgresql.org/ftp/source/ 。依赖来源见 https://www.enterprisedb.com/download-postgresql-binaries 。
- 构建所用分发 URL 和 SHA-256 记录在 scripts/windows-runtimes.json。

## WebView2

标准包使用机器已有的 Microsoft Edge WebView2 Runtime。完整离线包另附 Microsoft 官方固定版本运行时，放在 runtime/webview2；该运行时不属于本项目的开源许可范围。

离线包的微软许可全文位于 runtime/webview2/LICENSE.txt。使用该运行时即表示接受所附 Microsoft 软件许可条款；再分发时，必须保留完整运行时及通知，并使分发方和最终用户同意同样的许可保护条款。完整条款优先于本说明。

WebView2 包含默认启用的 Microsoft Defender SmartScreen，并可能收集和向 Microsoft 发送最终用户信息。详见 https://aka.ms/privacy 和 https://learn.microsoft.com/en-us/microsoft-edge/privacy-whitepaper#smartscreen 。本项目不关闭浏览器沙箱或 SmartScreen。

固定版本不会自行更新，随 ARTEX Trace 新版本更新；需要自行维护运行时的用户应关注 Microsoft 安全更新。Windows 10 上的固定版本还需要微软文档列出的目录读取/执行权限，程序不会擅自修改这些系统权限。说明见 https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/distribution 。

## 桌面与前端

桌面窗口使用 Wails v3（MIT），复用现有 Go HTTP 服务；前端使用 Next.js、React 及 package-lock.json 中锁定的组件。依赖的源码、版本与许可由 go.mod、go.sum 和 web/package-lock.json 记录。各组件的原有版权与许可不因本项目更名而改变。
