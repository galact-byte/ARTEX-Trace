"use client";

import * as React from "react";

import { DownloadIcon, ExternalLinkIcon, RefreshCwIcon, RotateCwIcon } from "lucide-react";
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
  const [acting, setActing] = React.useState(false);
  const [actionError, setActionError] = React.useState("");
  const [restarting, setRestarting] = React.useState(false);
  const actionLock = React.useRef(false);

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

  const working = Boolean(info?.updating);
  const staged = info?.progress?.phase === "staged";

  React.useEffect(() => {
    if (restarting) return;
    let alive = true;
    let pending = false;
    const interval = window.setInterval(async () => {
      if (pending) return;
      pending = true;
      const id = requestId.current;
      try {
        const result = await api.checkUpdate();
        if (alive && id === requestId.current) {
          setInfo(result);
          setError(result.error ?? "");
        }
      } catch {
        // The existing progress remains visible during a transient disconnect.
      } finally { pending = false; }
    }, working ? 2000 : 30 * 60 * 1000);
    return () => { alive = false; window.clearInterval(interval); };
  }, [working, restarting]);

  React.useEffect(() => {
    if (!restarting) return;
    let alive = true;
    let disconnected = false;
    let pending = false;
    const interval = window.setInterval(async () => {
      if (pending) return;
      pending = true;
      try {
        const health = await api.health();
        if (alive && health.ok && (disconnected || health.version !== info?.current)) window.location.reload();
      } catch { disconnected = true; }
      finally { pending = false; }
    }, 3000);
    return () => { alive = false; window.clearInterval(interval); };
  }, [restarting, info?.current]);

  const act = async (restart: boolean) => {
    if (actionLock.current) return;
    actionLock.current = true;
    setActing(true);
    setActionError("");
    try {
      if (restart) {
        await api.restartUpdate();
        setRestarting(true);
      } else {
        const accepted = await api.applyUpdate();
        setInfo((previous) => previous ? { ...previous, updating: true, progress: { phase: "downloading", percent: 0, message: "正在准备更新…", version: accepted.target } } : previous);
        const result = await api.checkUpdate();
        setInfo(result);
        setError(result.error ?? "");
      }
    } catch (cause) {
      const message = cause instanceof Error ? cause.message : "操作失败，请重试";
      setActionError(message);
      toast.error(message);
    } finally {
      actionLock.current = false;
      setActing(false);
    }
  };

  const showRelease = !checking && !error;
  const delivery = info?.delivery === "desktop" ? "桌面客户端" : "Web 服务端";

  return (
    <Card id="version-update" className="mb-4 scroll-mt-4 break-inside-avoid md:mb-6">
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <DownloadIcon className="size-4" />
          版本与更新
        </CardTitle>
        <CardDescription>自动检查最新正式版。确认后下载并校验，空闲时重启完成原位更新，保留现有数据与配置。</CardDescription>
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

        {info?.boot_notice && info.boot_notice !== info.progress?.message && <p role="status" className="break-words text-sm text-muted-foreground">{info.boot_notice}</p>}
        {(working || staged || info?.progress?.phase === "failed" || restarting) && (
          <div role="status" aria-live="polite" className="space-y-2 rounded-md border p-3 text-sm">
            <p>{restarting ? "正在重启，服务就绪后将重新连接。" : info?.progress?.message}</p>
            {working && info?.progress?.phase === "downloading" && (
              <progress aria-label="更新下载进度" className="h-2 w-full accent-primary" max={100} value={Math.max(0, Math.min(100, info.progress.percent))} />
            )}
            {info?.progress?.error && <p role="alert" className="break-words text-destructive">{info.progress.error}</p>}
            {staged && !restarting && <p className="text-muted-foreground">不会打断运行中的任务或会话；请等待完成，或暂停任务后点击重启。</p>}
          </div>
        )}
        {actionError && <p role="alert" className="break-words text-sm text-destructive">{actionError}</p>}

        {showRelease && info?.notes && (
          <details className="rounded-md border p-3">
            <summary className="cursor-pointer text-sm font-medium focus-visible:outline-ring">发行说明</summary>
            <div className="mt-3 max-h-64 overflow-y-auto break-words">
              <Markdown text={info.notes} />
            </div>
          </details>
        )}

        <div className="flex flex-wrap items-center gap-2">
          {showRelease && info?.updatable && info.has_update && info.asset_available && info.mode !== "docker" && !staged && !restarting && (
            <Button type="button" size="sm" data-action="apply" disabled={acting || working} onClick={() => void act(false)}>
              <DownloadIcon className="size-3.5" />{working ? "正在准备更新…" : "下载并更新"}
            </Button>
          )}
          {staged && !restarting && (
            <Button type="button" size="sm" data-action="restart" disabled={acting} onClick={() => void act(true)}>
              <RotateCwIcon className="size-3.5" />重启并更新
            </Button>
          )}
          {restarting && <Button type="button" size="sm" variant="outline" onClick={() => window.location.reload()}>重新连接</Button>}
          {showRelease && info?.has_update && info.asset_available && info.download_url && info.mode !== "docker" && !info.updatable && !restarting && (
            <Button asChild size="sm">
              <a href={info.download_url} target="_blank" rel="noreferrer" title={info.asset}>
                <DownloadIcon className="size-3.5" />下载{delivery}
              </a>
            </Button>
          )}
          <Button type="button" size="sm" variant="outline" data-action="check" onClick={() => void check()} disabled={checking || acting || restarting}>
            <RefreshCwIcon className={checking ? "size-3.5 motion-safe:animate-spin" : "size-3.5"} />
            检查更新
          </Button>
          <Button asChild size="sm" variant="ghost">
            <a href={showRelease ? (info?.html_url ?? RELEASES_URL) : RELEASES_URL} target="_blank" rel="noreferrer">
              <ExternalLinkIcon className="size-3.5" />发行页面
            </a>
          </Button>
        </div>
        <p className="text-xs text-muted-foreground">升级前请备份数据。应用内更新不覆盖数据库、配置或便携运行时；不兼容的版本需要按发行说明安装。旧版首次接入仍需一次手动升级。</p>
      </CardContent>
    </Card>
  );
}
