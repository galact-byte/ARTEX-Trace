"use client";

import * as React from "react";

import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { api } from "@/lib/api";
import type { ToolRuntime } from "@/lib/types";

const statusLabels: Record<ToolRuntime["status"], string> = {
  unverified: "未检测",
  provided: "原生处理器",
  disabled: "已停用",
  verified: "版本检查通过",
  missing: "未找到程序",
  unusable: "程序不可用",
  timeout: "检测超时",
  cancelled: "已取消",
  checking: "检测中…",
  error: "读取失败",
};

export function RuntimeResults({ results }: { results: ToolRuntime[] }) {
  return (
    <ul className="divide-y" aria-live="polite" aria-label="运行环境检测结果">
      {results.map((item) => (
        <li key={item.name} className="grid gap-2 py-4 sm:grid-cols-[7rem_minmax(0,1fr)]">
          <span className="font-medium font-mono text-sm">{item.name}</span>
          <div className="min-w-0 space-y-1 text-sm">
            <p className={item.status === "error" || item.status === "unusable" ? "text-destructive" : ""}>
              {statusLabels[item.status] ?? "未验证"}
            </p>
            <p className="break-words text-muted-foreground text-xs">{item.reason}</p>
            {item.path && <p className="break-all font-mono text-xs">{item.path}</p>}
            {item.output && (
              <details>
                <summary className="cursor-pointer py-2 text-xs focus-visible:ring-2 focus-visible:ring-ring">
                  查看版本输出
                </summary>
                <pre className="mt-1 max-h-48 overflow-y-auto whitespace-pre-wrap break-all rounded-md bg-muted p-3 font-mono text-xs">
                  {item.output}
                </pre>
              </details>
            )}
            {item.checked_at && <p className="break-all text-muted-foreground text-xs">检测时间：{item.checked_at}</p>}
          </div>
        </li>
      ))}
    </ul>
  );
}

export default function RuntimeChecks() {
  const [results, setResults] = React.useState<ToolRuntime[]>([]);
  const [error, setError] = React.useState<string | null>(null);
  const [busy, setBusy] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const active = React.useRef<AbortController | null>(null);
  const load = React.useCallback(async () => {
    active.current?.abort();
    const controller = new AbortController();
    active.current = controller;
    setError(null);
    setLoading(true);
    try {
      const declared = await api.toolRuntimes(controller.signal);
      if (!controller.signal.aborted) setResults(declared);
    } catch (e) {
      if (!controller.signal.aborted) setError((e as Error).message);
    } finally {
      if (active.current === controller) active.current = null;
      if (!controller.signal.aborted) setLoading(false);
    }
  }, []);
  React.useEffect(() => {
    void load();
    return () => active.current?.abort();
  }, [load]);

  async function check() {
    if (active.current || !results.length) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true);
    let passed = 0;
    let failed = 0;
    try {
      for (const item of results) {
        if (controller.signal.aborted) return;
        setResults((old) =>
          old.map((r) =>
            r.name === item.name
              ? { name: r.name, origin: r.origin, status: "checking", reason: "正在执行版本命令" }
              : r,
          ),
        );
        let result: ToolRuntime;
        try {
          result = await api.checkRuntime(item.name ?? "", controller.signal);
        } catch (e) {
          if (controller.signal.aborted) return;
          result = { name: item.name, origin: item.origin, status: "error", reason: (e as Error).message };
        }
        if (controller.signal.aborted) return;
        if (result.status === "verified") passed++;
        else failed++;
        setResults((old) => old.map((r) => (r.name === item.name ? result : r)));
      }
      toast.message(`检测完成：${passed} 个版本检查通过，${failed} 个未通过`);
    } finally {
      if (active.current === controller) active.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 space-y-1">
            <CardTitle>本机运行环境</CardTitle>
            <CardDescription>
              仅检查版本命令，不安装软件、不扫描目标、不连接设备。通过不代表具体工具、扫描权限或远程服务已验证。
            </CardDescription>
          </div>
          <Button
            className="min-h-11"
            variant="outline"
            disabled={busy || loading || !results.length || !!error}
            onClick={() => void check()}
          >
            {busy ? "正在检测…" : "检测本机运行环境"}
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        {loading && (
          <p role="status" className="text-muted-foreground text-sm">
            正在读取运行环境清单…
          </p>
        )}
        {!loading && error && (
          <div role="alert" className="space-y-3">
            <p className="break-words text-destructive text-sm">无法读取运行环境清单：{error}</p>
            <Button className="min-h-11" variant="outline" onClick={() => void load()}>
              重新读取
            </Button>
          </div>
        )}
        {!loading && !error && results.length > 0 && <RuntimeResults results={results} />}
        {!loading && !error && results.length === 0 && (
          <p className="text-muted-foreground text-sm">尚无运行环境清单；不会将缺失记录视为可用。</p>
        )}
      </CardContent>
    </Card>
  );
}
