import type { CaptureSource } from "@/lib/types";

export function CaptureSourceDetails({ source }: { source?: CaptureSource }) {
  if (!source) return null;
  return (
    <details className="mx-5 mt-3 rounded-md border px-3 py-2 text-xs">
      <summary className="cursor-pointer font-medium">外部导入 · 来源与完整性</summary>
      <dl className="mt-3 grid min-w-0 gap-2">
        {[
          ["来源文件 SHA-256", source.sha256],
          ["源文件记录行", String(source.record)],
          ["源文件声明的采集时间", new Date(source.captured_at_ms).toLocaleString("zh-CN")],
          ["导入时间", new Date(source.imported_at).toLocaleString("zh-CN")],
          ["原始请求 SHA-256", source.request_sha256],
          ["原始响应 SHA-256", source.response_sha256],
        ].map(([label, value]) => (
          <div key={label} className="min-w-0">
            <dt className="text-muted-foreground">{label}</dt>
            <dd className="mt-0.5 break-all font-mono">{value}</dd>
          </div>
        ))}
      </dl>
      <p className="mt-3 text-muted-foreground">来源信息不是客户端身份、完整采集或漏洞成立的证明。</p>
    </details>
  );
}
