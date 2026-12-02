export type AssessmentKind = "web" | "server" | "android" | "ios" | "miniapp";
export interface AssessmentOptions {
  mode?: "static" | "workflow" | "emulator" | "desktop";
  domains?: string[];
  capture_seconds?: number;
  capture_consent?: boolean;
  ports?: number[];
  paths?: string[];
  serial?: string;
  package_id?: string;
  identity?: string;
  endpoint?: string;
  session_id?: string;
  device_id?: string;
  app_id?: string;
  storage_state?: string;
}
export interface AssessmentInput {
  kind: AssessmentKind;
  target: string;
  options?: AssessmentOptions;
}
export interface AssessmentPlan extends AssessmentInput {
  version: number;
  label: string;
  description: string;
  goal: string;
  tools: string[];
  preparations: { title: string; detail: string }[];
  checks: { id: string; title: string; instruction: string }[];
}
export interface AssessmentPreparation {
  scope: "configuration_only" | "local_inputs_only";
  artifact?: {
    path: string;
    format: string;
    bytes?: number;
    entry_count?: number;
    manifest?: string;
    app_id?: string;
    pages?: string[];
  };
  can_create: boolean;
  plan: AssessmentPlan;
  configuration: { title: string; ready: boolean; detail: string }[];
}
export function createDefaultAssessment(kind: AssessmentKind | "custom"): AssessmentInput | undefined {
  if (kind === "custom") return undefined;
  return {
    kind,
    target: "",
    options:
      kind === "miniapp"
        ? { mode: "desktop", capture_seconds: 60, domains: [], capture_consent: false }
        : { mode: kind === "android" ? "emulator" : "static" },
  };
}

// 再次点击当前已选的测试对象时保持原草稿，避免清空已填写的目标与选项。
export function selectAssessmentKind(
  current: AssessmentInput | undefined,
  kind: AssessmentKind | "custom",
): AssessmentInput | undefined {
  if ((current?.kind ?? "custom") === kind) return current;
  return createDefaultAssessment(kind);
}

export interface TaskAssessment {
  plan: AssessmentPlan;
  checks: {
    id: string;
    title: string;
    intent_id: string;
    state: string;
    status: { code: string; label: string };
    reason: string;
    tool_results: number;
    tool_errors: number;
    last_summary: string;
  }[];
}
