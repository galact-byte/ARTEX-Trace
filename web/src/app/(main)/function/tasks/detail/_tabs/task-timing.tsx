"use client";

import * as React from "react";

import { ClockIcon } from "lucide-react";

import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { api } from "@/lib/api";
import type { TaskTimingStats } from "@/lib/types";

function duration(ms: number | undefined): string {
  if (ms === undefined) return "未记录";
  if (ms === 0) return "0 秒";
  if (ms < 1000) return "不足 1 秒";
  const seconds = Math.floor(ms / 1000);
  if (seconds < 60) return `${seconds} 秒`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} 分 ${seconds % 60} 秒`;
  return `${Math.floor(seconds / 3600)} 小时 ${Math.floor((seconds % 3600) / 60)} 分`;
}

export function TimingDetails({ stats }: { stats: TaskTimingStats }) {
  const recorded = Object.keys(stats.by_kind_ms).length > 0;
  return (
    <>
      {!recorded ? (
        <p className="text-muted-foreground text-sm">暂无已闭合的耗时记录；历史空白不代表零耗时。</p>
      ) : (
        <>
          <dl className="grid grid-cols-1 gap-x-8 gap-y-2 text-sm sm:grid-cols-2 lg:grid-cols-3">
            {[
              ["已记录运行区间", stats.by_kind_ms.run],
              ["已观测分类时长（去重）", stats.observed_ms],
              ["运行区间内未归因", stats.by_kind_ms.run === undefined ? undefined : stats.unattributed_ms],
              ["模型调用（去重）", stats.by_kind_ms.model],
              ["工具执行（去重）", stats.by_kind_ms.tool],
              ["重试退避（去重）", stats.by_kind_ms.backoff],
              ["调度等待（去重）", stats.by_kind_ms.scheduler],
            ].map(([label, ms]) => (
              <div key={String(label)} className="flex min-w-0 justify-between gap-3 border-border border-b py-2">
                <dt className="text-muted-foreground">{label}</dt>
                <dd className="shrink-0 tabular-nums">{duration(ms as number | undefined)}</dd>
              </div>
            ))}
          </dl>
          <p className="text-muted-foreground text-sm">
            累计模型调用 {duration(stats.cumulative_ms.model)}；累计工具执行 {duration(stats.cumulative_ms.tool)}。
            累计值含并发重叠，不等于任务经过的时间。各分类也可能重叠，不能直接相加。
          </p>
        </>
      )}
      {stats.unfinished > 0 && (
        <p className="text-muted-foreground text-sm">
          另有 {stats.unfinished} 条未闭合记录（可能仍在执行或曾中断），未估算其时长。
        </p>
      )}
    </>
  );
}

export function TaskTiming({ taskId }: { taskId: string }) {
  const [state, setState] = React.useState<{ taskId: string; stats?: TaskTimingStats; error?: string }>();
  React.useEffect(() => {
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    const controller = new AbortController();
    async function load() {
      try {
        const stats = await api.taskTiming(taskId, controller.signal);
        if (!disposed) setState({ taskId, stats });
      } catch (error) {
        if (!disposed) setState({ taskId, error: error instanceof Error ? error.message : "读取任务耗时失败" });
      } finally {
        if (!disposed) timer = setTimeout(load, 5000);
      }
    }
    void load();
    return () => {
      disposed = true;
      controller.abort();
      clearTimeout(timer);
    };
  }, [taskId]);
  const current = state?.taskId === taskId ? state : undefined;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <ClockIcon className="size-4 text-primary" />
          耗时观测
        </CardTitle>
        <CardDescription>仅统计已记录区间，不代表整次任务耗时；暂停不计入运行区间，历史缺失无法补算。</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {!current && (
          <p role="status" className="text-muted-foreground text-sm">
            正在读取耗时记录…
          </p>
        )}
        {current?.error && (
          <p role="alert" className="text-destructive text-sm">
            {current.error}；稍后自动重试。
          </p>
        )}
        {current?.stats && <TimingDetails stats={current.stats} />}
      </CardContent>
    </Card>
  );
}
