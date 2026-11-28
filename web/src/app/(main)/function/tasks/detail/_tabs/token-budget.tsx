"use client";

import * as React from "react";

import { toast } from "sonner";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api } from "@/lib/api";
import type { TaskTokenBudget } from "@/lib/types";

export function TokenBudgetControl({ taskId, paused }: { taskId: string; paused: boolean }) {
  const [budget, setBudget] = React.useState<TaskTokenBudget | null>(null);
  const [draft, setDraft] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const alive = React.useRef(false);
  const dirty = React.useRef(false);
  const inputId = React.useId();
  const helpId = React.useId();

  React.useEffect(() => {
    alive.current = true;
    const load = async () => {
      try {
        const value = await api.taskTokenBudget(taskId);
        if (!alive.current) return;
        setBudget(value);
        if (!dirty.current) setDraft(String(value.limit));
        setError("");
      } catch {
        if (alive.current) setError("预算暂时无法读取，请稍后重试；未读取前不会替您修改配置。");
      }
    };
    void load();
    const timer = setInterval(load, 5000);
    return () => {
      alive.current = false;
      clearInterval(timer);
    };
  }, [taskId]);

  async function save(event: React.FormEvent) {
    event.preventDefault();
    const limit = Number(draft);
    if (!/^\d+$/.test(draft) || !Number.isSafeInteger(limit)) {
      toast.error("预算必须是非负整数，0 表示不限额");
      return;
    }
    setBusy(true);
    try {
      const next = await api.updateTaskTokenBudget(taskId, limit);
      if (!alive.current) return;
      setBudget(next);
      setDraft(String(next.limit));
      dirty.current = false;
      toast.success("任务预算已保存，下次模型调用生效");
    } catch (error) {
      if (alive.current) toast.error(`保存预算失败：${(error as Error).message}`);
    } finally {
      if (alive.current) setBusy(false);
    }
  }

  async function reconcile() {
    setBusy(true);
    try {
      const next = await api.reconcileTaskTokenBudget(taskId);
      if (!alive.current) return;
      setBudget(next);
      toast.success("已核对中断预留，服务商已报送的真实消耗保持不变");
    } catch (error) {
      if (alive.current) toast.error(`核对失败：${(error as Error).message}`);
    } finally {
      if (alive.current) setBusy(false);
    }
  }

  const format = (value: number) => value.toLocaleString("zh-CN");
  return (
    <section aria-label="任务预算" className="mb-6 rounded-lg border bg-card p-4 text-card-foreground sm:p-6">
      <h2 className="text-sm font-semibold">任务预算与止损</h2>
      <p className="mt-2 text-sm text-muted-foreground">
        预算不足会暂停任务，不会自动更换模型继续消费。调整后请手动恢复，已有结果不会删除。
      </p>
      {error && (
        <p role="status" className="mt-3 text-sm text-destructive">
          {error}
        </p>
      )}
      {budget && (
        <dl className="my-4 flex flex-wrap gap-x-8 gap-y-3 text-sm" aria-live="polite">
          <div>
            <dt className="text-muted-foreground">已报送消耗</dt>
            <dd className="font-mono tabular-nums">{format(budget.spent)} Token</dd>
          </div>
          <div>
            <dt className="text-muted-foreground">在途及中断预留</dt>
            <dd className="font-mono tabular-nums">{format(budget.reserved)} Token</dd>
          </div>
          <div>
            <dt className="text-muted-foreground">当前限额</dt>
            <dd className="font-mono tabular-nums">
              {budget.limit === 0 ? "不限额" : `${format(budget.limit)} Token`}
            </dd>
          </div>
        </dl>
      )}
      <form onSubmit={save} className="mt-4 space-y-3">
        <div className="max-w-md space-y-2">
          <Label htmlFor={inputId}>任务 Token 预算</Label>
          <Input
            id={inputId}
            aria-describedby={helpId}
            inputMode="numeric"
            value={draft}
            className="min-h-11"
            disabled={!budget || busy}
            onChange={(event) => {
              dirty.current = true;
              setDraft(event.target.value);
            }}
          />
          <p id={helpId} className="text-xs leading-relaxed text-muted-foreground">
            0 表示不限额。包含输入、输出和缓存 Token，重启后继续累计。请求输入按 JSON
            字节数保守预留，不是精确分词或账单金额；在途请求不会因降低限额而立即撤回。
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <Button type="submit" className="min-h-11" disabled={!budget || busy || draft === String(budget.limit)}>
            {busy ? "处理中…" : "保存预算"}
          </Button>
          {!!budget?.uncertain && (
            <AlertDialog>
              <AlertDialogTrigger asChild>
                <Button type="button" variant="outline" className="min-h-11" disabled={!paused || busy}>
                  核对中断预留
                </Button>
              </AlertDialogTrigger>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>确认核对中断前的模型消耗？</AlertDialogTitle>
                  <AlertDialogDescription>
                    有 {format(budget.uncertain)} Token
                    预留无法确认最终消耗。请先确认没有其他实例仍在运行此任务，并到服务商核对账单。此操作仅释放未知预留，不会删除真实用量；请按实际剩余额度调整预算后再恢复。
                  </AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel>暂不处理</AlertDialogCancel>
                  <AlertDialogAction onClick={() => void reconcile()}>已核对，释放中断预留</AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          )}
        </div>
      </form>
      {!!budget?.uncertain && (
        <p className="mt-3 text-sm text-muted-foreground">存在中断预留，请先暂停任务并等待调用退出，再核对处理。</p>
      )}
    </section>
  );
}
