import { Badge } from "@/components/ui/badge";
import type { Finding } from "@/lib/types";

export function FindingVerification({ finding, detail = false }: { finding: Finding; detail?: boolean }) {
  const tier = finding.verification?.tier ?? "clue";
  const label = { clue: "线索", pending: "待核实", verified: "已复验" }[tier] ?? "线索";
  const verdict = finding.verification?.verdict === "fixed" ? "修复已验证" : "漏洞已复现";
  const explanation =
    tier === "verified"
      ? `Agent 复测 #${finding.verification?.retest_id}：${verdict}，请结合复测记录人工复核。`
      : tier === "pending"
        ? "已保留证据；当前证据尚无有效复测结论。处理状态不代表证据已验证。"
        : "尚无可核对的原始证据，请先补充 PoC 或绑定流量，再发起复测。";
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Badge variant={tier === "verified" ? "secondary" : "outline"}>{label}</Badge>
      {tier === "verified" && !detail && <span className="text-xs text-muted-foreground">Agent 复测 · {verdict}</span>}
      {detail && <span className="text-xs leading-relaxed text-muted-foreground">{explanation}</span>}
    </div>
  );
}
