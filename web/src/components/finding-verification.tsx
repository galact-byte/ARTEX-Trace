import { Badge } from "@/components/ui/badge";
import { toneClasses, toneDot } from "@/lib/status";
import type { Finding } from "@/lib/types";
import { cn } from "@/lib/utils";

const tierTone = {
  clue: "slate",
  pending: "amber",
  verified: "green",
} as const;

export function FindingVerification({
  finding,
  detail = false,
  compact = false,
}: {
  finding: Finding;
  detail?: boolean;
  compact?: boolean;
}) {
  const tier = finding.verification?.tier ?? "clue";
  const label = { clue: "线索", pending: "待核实", verified: "已复验" }[tier] ?? "线索";
  const tone = tierTone[tier] ?? "slate";
  const verdict = finding.verification?.verdict === "fixed" ? "修复已验证" : "漏洞已复现";
  const explanation =
    tier === "verified"
      ? `Agent 复测 #${finding.verification?.retest_id}：${verdict}，请结合复测记录人工复核。`
      : tier === "pending"
        ? "已保留证据；当前证据尚无有效复测结论。处理状态不代表证据已验证。"
        : "尚无可核对的原始证据，请先补充 PoC 或绑定流量，再发起复测。";
  return (
    <div className="flex flex-wrap items-center gap-2" title={compact ? explanation : undefined}>
      <Badge variant="outline" className={cn("gap-1.5 font-medium", toneClasses[tone])}>
        <span className={cn("size-1.5 rounded-full", toneDot[tone])} />
        {label}
      </Badge>
      {tier === "verified" && !detail && !compact && (
        <span className="text-xs text-muted-foreground">Agent 复测 · {verdict}</span>
      )}
      {detail && <span className="text-xs leading-relaxed text-muted-foreground">{explanation}</span>}
    </div>
  );
}
