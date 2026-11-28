import type { Task } from "@/lib/types";

export function TaskProgress({
  task,
  pendingApprovals,
  compact = false,
}: {
  task: Task;
  pendingApprovals: number;
  compact?: boolean;
}) {
  const latest = task.last_progress;
  if (compact) {
    return (
      <p
        title={latest?.summary}
        className="mt-1 line-clamp-2 max-w-48 whitespace-normal text-xs font-normal leading-relaxed text-muted-foreground [overflow-wrap:anywhere]"
      >
        <span className="font-medium">最近进展：</span>
        {latest ? latest.summary || "已记录一条活动，请到会话查看。" : "尚无执行记录。"}
      </p>
    );
  }
  let reason = "当前没有模型调用，请结合最近记录查看进展。";
  if (["done", "failed", "timeout"].includes(task.status)) {
    reason = "任务已结束，可在会话中查看执行记录。";
  } else if (task.paused || task.status === "paused") {
    reason = "任务已暂停。请先查看最近记录与预算，再使用上方“恢复”继续。";
  } else if (task.queued) {
    reason = "等待运行名额，暂未执行。";
  } else if (task.llm_failover_state === "chain_exhausted") {
    reason = "模型配置链已耗尽，请检查模型配置与额度。";
  } else if (task.llm_configured === false) {
    reason = "等待配置可用模型。";
  } else if (pendingApprovals > 0) {
    reason = `有 ${pendingApprovals} 项拦截审批待处理，请查看“拦截审批”。`;
  } else if (task.engine_mode === "stalled") {
    reason = "执行记录暂未更新。请查看会话；需要接管时先暂停任务。";
  } else if (task.engine_mode === "exploring") {
    reason = "模型正在处理任务。需要接管时可先暂停，再查看会话或发送调整说明。";
  }
  return (
    <section
      aria-label="任务进展"
      className="mb-4 space-y-1 border-b pb-3 text-xs leading-relaxed text-muted-foreground"
    >
      <p>{reason}</p>
      <p className="line-clamp-2 [overflow-wrap:anywhere]">
        <span className="font-medium text-foreground">最近进展：</span>
        {latest ? latest.summary || "已记录一条活动，请到会话查看。" : "尚无执行记录。"}
      </p>
      {latest && (
        <p>
          记录时间：<time dateTime={latest.ts}>{new Date(latest.ts).toLocaleString("zh-CN")}</time>
        </p>
      )}
    </section>
  );
}
