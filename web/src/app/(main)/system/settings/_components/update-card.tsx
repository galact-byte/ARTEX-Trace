"use client";

import * as React from "react";

import { DownloadIcon, ExternalLinkIcon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Markdown } from "@/components/markdown";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { api } from "@/lib/api";
import type { UpdateCheck } from "@/lib/types";

const RELEASES_URL = "https://github.com/galact-byte/ARTEX-Trace/releases";

export function UpdateCard() {
  const [info, setInfo] = React.useState<UpdateCheck | null>(null);
  const [checking, setChecking] = React.useState(true);
  const [error, setError] = React.useState("");
  const requestId = React.useRef(0);

  const check = React.useCallback(async (quiet = false) => {
    const id = ++requestId.current;
    setChecking(true);
    setError("");
    try {
      const result = await api.checkUpdate(!quiet);
      if (id !== requestId.current) return;
      setInfo(result);
      setError(result.error ?? "");
      if (!quiet) {
        if (result.error) toast.error("检查更新未完成：" + result.error);
        else if (result.has_update) toast.success(`发现新版本 ${result.latest}`);
        else if (result.comparable) toast.success("当前版本不低于最新正式版");
        else toast.info("当前为开发构建，请查看最新正式版");
      }
    } catch (cause) {
      if (id !== requestId.current) return;
      const message = cause instanceof Error ? cause.message : "请求失败，请重试";
      setError(message);
      if (!quiet) toast.error("检查更新未完成：" + message);
    } finally {
      if (id === requestId.current) setChecking(false);
    }
  }, []);

  React.useEffect(() => {
    void check(true);
    return () => { requestId.current++; };
  }, [check]);

  const showRelease = !checking && !error;
  const delivery = info?.delivery === "desktop" ? "桌面客户端" : "Web 服务端";

  return (
    <Card id="version-update" className="mb-4 scroll-mt-4 break-inside-avoid md:mb-6">
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <DownloadIcon className="size-4" />
          版本与更新
        </CardTitle>
        <CardDescription>检查 ARTEX Trace 最新正式版与发行说明。下载后手动升级，不会自动替换文件或重启程序。</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span className="text-muted-foreground">当前版本</span>
          <Badge variant="secondary" className="font-mono">{info?.current ?? "…"}</Badge>
          {info && (
            <>
              <Badge variant="outline">{delivery}</Badge>
              <Badge variant="outline" className="font-mono">{info.os}/{info.arch}</Badge>
              {info.mode === "docker" && <Badge variant="outline">Docker</Badge>}
            </>
          )}
          {showRelease && info?.latest && (
            <>
              <span className="text-muted-foreground">最新正式版</span>
              <Badge variant={info.has_update ? "default" : "secondary"} className="font-mono">{info.latest}</Badge>
            </>
          )}
        </div>

        <div aria-live="polite" aria-busy={checking} className="space-y-2 text-sm">
          {checking ? (
            <p className="text-muted-foreground">正在检查最新正式版…</p>
          ) : error ? (
            <p role="alert" className="break-words rounded-md border border-destructive/40 bg-destructive/10 p-2 text-destructive">
              检查更新未完成：{error}。可以重试，或到发行页面查看。
            </p>
          ) : info?.has_update ? (
            <p>发现新版本 {info.latest}。</p>
          ) : info?.comparable ? (
            <p className="text-muted-foreground">当前版本不低于最新正式版。</p>
          ) : (
            <p className="text-muted-foreground">{info?.reason ?? "当前版本无法与正式版自动比较，请查看发行页面。"}</p>
          )}
          {showRelease && info?.has_update && !info.asset_available && (
            <p className="text-muted-foreground">此版本暂未提供 {info.os}/{info.arch} 的{delivery}包，请到发行页面查看可用下载。</p>
          )}
          {info?.mode === "docker" && (
            <p className="text-muted-foreground">Docker 部署请按发行说明重新构建镜像，不要在容器内替换程序。</p>
          )}
        </div>

        {showRelease && info?.notes && (
          <details className="rounded-md border p-3">
            <summary className="cursor-pointer text-sm font-medium focus-visible:outline-ring">发行说明</summary>
            <div className="mt-3 max-h-64 overflow-y-auto break-words">
              <Markdown text={info.notes} />
            </div>
          </details>
        )}

        <div className="flex flex-wrap items-center gap-2">
          {showRelease && info?.has_update && info.asset_available && info.download_url && info.mode !== "docker" && (
            <Button asChild size="sm">
              <a href={info.download_url} target="_blank" rel="noreferrer" title={info.asset}>
                <DownloadIcon className="size-3.5" />下载{delivery}
              </a>
            </Button>
          )}
          <Button type="button" size="sm" variant="outline" onClick={() => void check()} disabled={checking}>
            <RefreshCwIcon className={checking ? "size-3.5 motion-safe:animate-spin" : "size-3.5"} />
            检查更新
          </Button>
          <Button asChild size="sm" variant="ghost">
            <a href={showRelease ? (info?.html_url ?? RELEASES_URL) : RELEASES_URL} target="_blank" rel="noreferrer">
              <ExternalLinkIcon className="size-3.5" />发行页面
            </a>
          </Button>
        </div>
        <p className="text-xs text-muted-foreground">升级前关闭程序并备份数据；将新版完整解压到新目录后，再按发行说明迁移数据与配置。</p>
      </CardContent>
    </Card>
  );
}
