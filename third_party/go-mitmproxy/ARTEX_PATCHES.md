# go-mitmproxy 本地兼容补丁

本目录来自 `github.com/lqqyt2423/go-mitmproxy v1.9.2`，复用本机已锁定的模块缓存，未下载或升级依赖。上游：https://github.com/lqqyt2423/go-mitmproxy 。作者 liqiang，MIT 许可全文保留在 `LICENSE`。

仅保留 ARTEX 编译使用的 `proxy/`、`cert/`、`internal/`，以及对应测试和模块清单；不是完整上游镜像。根目录 `go.mod` 通过本地 replace 固定此实现，修改不涉及共享模块缓存。

## 补丁范围

- `proxy.Options.UpstreamRootCAs`：在独立 HTTPS 连接、普通 Transport、WSS 和 HTTPS 出口代理握手中使用同一实例的根证书池。
- 上游验证名称取自 CONNECT 的目标地址，而不是由客户端任意提供的 SNI；IP 目标同样执行名称校验。
- 客户端没有 SNI 时，下游签发名称回退到 CONNECT 目标，支持严格客户端按 IP 访问。
- 其余上游行为保留；ARTEX 的 `traffic.Open` 不启用 `SslInsecure`。`traffic.OpenWithUpstreamCA` 只给该录制实例增加明确提供的 CA，不安装系统证书，也不自动信任录制代理自身的 CA。

## 验证与后续维护

根模块运行 `go test ./traffic -run '^TestRecording' -count=2`，覆盖未知 CA、授权 CA、过期、名称不符、无 SNI、WSS、HTTPS 出口代理、跨实例隔离、格式错误和证书错误不可触发透传降级。Android 受控实机测试显式提供独立上游 CA，不再靠跳过验链来连接本地 HTTPS 测试源。

更新上游时逐项比较上述补丁和对应测试；上游具备等价能力后再评估移除 replace。未宣称已完成整个依赖的安全审计。
