"use client";

import * as React from "react";

import Link from "next/link";

import {
  AlertCircleIcon,
  ChevronDownIcon,
  ClipboardListIcon,
  GlobeIcon,
  Loader2Icon,
  MessageSquareCodeIcon,
  RefreshCwIcon,
  ServerIcon,
  SlidersHorizontalIcon,
  SmartphoneIcon,
  TabletSmartphoneIcon,
  UploadIcon,
} from "lucide-react";

import {
  AssessmentConnectionFields,
  AssessmentPreparationSummary,
  TaskAssessmentChecklist,
} from "@/components/task-assessment-view";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api } from "@/lib/api";
import type { AssessmentInput, AssessmentKind, AssessmentPreparation, TaskAssessment } from "@/lib/task-assessment";
import { selectAssessmentKind } from "@/lib/task-assessment";
import { cn } from "@/lib/utils";

type KindOption = {
  value: AssessmentKind | "custom";
  label: string;
  short: string;
  hint: string;
  icon: React.ComponentType<{ className?: string }>;
};

const KIND_OPTIONS: KindOption[] = [
  { value: "custom", label: "自定义任务", short: "自定义", hint: "自由描述目标", icon: SlidersHorizontalIcon },
  { value: "web", label: "Web 应用专项", short: "Web 应用", hint: "站点与登录态", icon: GlobeIcon },
  { value: "server", label: "服务器专项", short: "服务器", hint: "主机与服务端口", icon: ServerIcon },
  { value: "android", label: "Android App 专项", short: "Android App", hint: "模拟器自动识别", icon: SmartphoneIcon },
  { value: "ios", label: "iOS App 专项", short: "iOS App", hint: "IPA 与 Appium", icon: TabletSmartphoneIcon },
  { value: "miniapp", label: "微信小程序专项", short: "微信小程序", hint: "电脑限定域名", icon: MessageSquareCodeIcon },
];

export function assessmentPreparationKey(input: AssessmentInput | undefined, profiles: string[]) {
  return JSON.stringify([input, profiles]);
}

export function AssessmentSetup({
  value,
  profileIDs,
  onChange,
  onPrepared,
}: {
  value: AssessmentInput | undefined;
  profileIDs: string[];
  onChange: (value: AssessmentInput | undefined) => void;
  onPrepared: (value: { key: string; canCreate: boolean }) => void;
}) {
  const [result, setResult] = React.useState<{ key: string; preparation?: AssessmentPreparation; error?: string }>();
  const [revision, setRevision] = React.useState(0);
  const [uploading, setUploading] = React.useState(false);
  const [uploadedName, setUploadedName] = React.useState<string>();
  const [uploadError, setUploadError] = React.useState<string>();
  const uploadRevision = React.useRef(0);
  React.useEffect(
    () => () => {
      uploadRevision.current++;
    },
    [],
  );
  const change = (next: AssessmentInput | undefined) => {
    uploadRevision.current++;
    setUploading(false);
    setUploadError(undefined);
    if (next?.kind !== value?.kind) setUploadedName(undefined);
    onChange(next);
  };
  const upload = async (file: File) => {
    if (!value) return;
    const snapshot = value;
    const ticket = ++uploadRevision.current;
    setUploading(true);
    setUploadError(undefined);
    setUploadedName(file.name);
    onChange({ ...snapshot, target: "" });
    try {
      const result = await api.chatUpload("staging", crypto.randomUUID(), [file]);
      if (ticket !== uploadRevision.current) return;
      const path = result.attachments[0]?.abs;
      if (!path) throw new Error("上传响应缺少文件路径，请重试");
      onChange({ ...snapshot, target: path });
    } catch (error) {
      if (ticket === uploadRevision.current) {
        setUploadError((error as Error).message);
        setUploadedName(undefined);
      }
    } finally {
      if (ticket === uploadRevision.current) setUploading(false);
    }
  };
  const key = assessmentPreparationKey(value, profileIDs);
  let targetLabel = value?.kind === "web" || value?.kind === "server" ? "授权测试目标" : "本机包或工程路径";
  if (value?.kind === "miniapp" && value.options?.mode === "desktop") targetLabel = "已打开的小程序名称";
  // biome-ignore lint/correctness/useExhaustiveDependencies: key snapshots both input and ordered profiles; revision retries the same snapshot.
  React.useEffect(() => {
    if (!value?.target.trim()) return;
    let cancelled = false;
    const timer = setTimeout(() => {
      const [input, profiles] = JSON.parse(key) as [AssessmentInput, string[]];
      api
        .prepareAssessment(input, profiles.map(Number))
        .then((preparation) => {
          if (cancelled) return;
          setResult({ key, preparation });
          onPrepared({ key, canCreate: preparation.can_create });
        })
        .catch((error: Error) => {
          if (!cancelled) {
            setResult({ key, error: error.message });
            onPrepared({ key, canCreate: false });
          }
        });
    }, 400);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [key, revision, onPrepared]);
  const current = result?.key === key ? result : undefined;
  const activeKind = value?.kind ?? "custom";
  const placeholders: Record<AssessmentKind, string> = {
    web: "https://已授权的测试站点",
    server: "主机、IP 或主机:端口",
    android: "运行服务的电脑上的 APK 绝对路径",
    ios: "运行服务的电脑上的 IPA 绝对路径",
    miniapp: "微信小程序工程目录或未加密 wxapkg 路径",
  };
  const acceptMap: Record<AssessmentKind, string> = {
    android: ".apk",
    ios: ".ipa",
    miniapp: ".wxapkg",
    web: "",
    server: "",
  };
  const showFileUpload =
    !!value && (["android", "ios", "miniapp"] as string[]).includes(value.kind) && value.options?.mode !== "desktop";

  return (
    <section
      className="grid min-w-0 gap-4 rounded-xl border bg-card/70 p-4 shadow-xs"
      aria-label="专项测试设置"
    >
      <div className="grid gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="space-y-0.5">
            <Label htmlFor="assessment-kind" className="text-sm font-medium">
              测试对象
            </Label>
            <p className="text-muted-foreground text-xs">
              选择专项模式后将按测试对象生成接入参数、前置核对与执行清单。
            </p>
          </div>
          <div className="relative w-full sm:w-44">
            <select
              id="assessment-kind"
              className="border-input bg-background dark:bg-input/30 min-h-11 w-full cursor-pointer appearance-none rounded-md border px-3 pr-9 text-sm shadow-xs transition-[color,box-shadow] focus-visible:border-ring focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
              value={activeKind}
              onChange={(e) => change(selectAssessmentKind(value, e.target.value as AssessmentKind | "custom"))}
            >
              {KIND_OPTIONS.map((item) => (
                <option key={item.value} value={item.value}>
                  {item.label}
                </option>
              ))}
            </select>
            <ChevronDownIcon
              aria-hidden="true"
              className="pointer-events-none absolute top-1/2 right-3 size-4 -translate-y-1/2 text-muted-foreground"
            />
          </div>
        </div>

        <div className="@container min-w-0">
          <fieldset className="grid min-w-0 grid-cols-2 gap-2 @md:grid-cols-3">
            <legend className="sr-only">快捷切换测试对象</legend>
            {KIND_OPTIONS.map((item) => {
              const Icon = item.icon;
              const selected = activeKind === item.value;
              return (
                <button
                  key={item.value}
                  type="button"
                  aria-pressed={selected}
                  onClick={() => change(selectAssessmentKind(value, item.value))}
                  className={cn(
                    "flex min-h-11 min-w-0 cursor-pointer items-center gap-2.5 rounded-lg border px-3 py-2 text-left transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                    selected
                      ? "border-primary/60 bg-primary/8 text-foreground shadow-xs"
                      : "border-border/80 bg-background/80 text-muted-foreground hover:bg-accent/50 hover:text-foreground",
                  )}
                >
                  <Icon
                    className={cn("size-4 shrink-0", selected ? "text-primary" : "text-muted-foreground")}
                    aria-hidden="true"
                  />
                  <span className="grid min-w-0">
                    <span className="truncate text-xs font-medium text-foreground">{item.short}</span>
                    <span className="truncate text-[11px] text-muted-foreground">{item.hint}</span>
                  </span>
                </button>
              );
            })}
          </fieldset>
        </div>
      </div>

      {value && (
        <div className="grid min-w-0 gap-4 border-t border-border/70 pt-4">
          <div className="grid gap-1.5">
            <Label htmlFor="assessment-target">{targetLabel}</Label>
            <Input
              id="assessment-target"
              className="min-h-11"
              value={value.target}
              placeholder={
                value.kind === "miniapp" && value.options?.mode === "desktop"
                  ? "例如：快递100"
                  : placeholders[value.kind]
              }
              disabled={uploading}
              onChange={(e) => {
                setUploadedName(undefined);
                change({ ...value, target: e.target.value });
              }}
            />
            <p className="text-muted-foreground text-xs leading-relaxed">
              {(value.kind === "web" || value.kind === "server") && "下方补充描述不会替换这里的目标与接入范围。"}
              {value.kind === "android" &&
                "打开测试模拟器，选择下方 APK 上传即可。任务开始后识别设备、安装并启动；不会覆盖其他版本或清除数据。"}
              {value.kind === "miniapp" &&
                value.options?.mode === "desktop" &&
                "保持电脑小程序打开，在下方限定本次授权范围；此模式不需要上传工程或安装包。"}
              {(value.kind === "ios" || (value.kind === "miniapp" && value.options?.mode !== "desktop")) &&
                "可直接选取安装包上传，或填写运行服务的电脑上的绝对路径。小程序填写含 project.config.json 的微信工程根目录。"}
            </p>
          </div>

          {showFileUpload && (
            <div className="grid gap-1.5">
              <Label htmlFor="assessment-file">
                {value.kind === "miniapp" ? "选择未加密 wxapkg（工程目录用上方路径）" : "选择本机安装包"}
              </Label>
              <div
                className={cn(
                  "relative flex min-h-16 items-center gap-3 rounded-lg border border-dashed border-border bg-muted/25 px-3.5 py-3 transition-colors duration-150 focus-within:border-ring focus-within:ring-[3px] focus-within:ring-ring/50",
                  uploading ? "opacity-60" : "hover:bg-accent/40",
                )}
              >
                <div className="flex size-9 shrink-0 items-center justify-center rounded-md border bg-background text-muted-foreground">
                  {uploading ? (
                    <Loader2Icon className="size-4 animate-spin motion-reduce:animate-none" />
                  ) : (
                    <UploadIcon className="size-4" />
                  )}
                </div>
                <div className="min-w-0 flex-1">
                  <p className="truncate text-xs font-medium text-foreground">
                    {uploading
                      ? `正在上传 ${uploadedName ?? "文件"}…`
                      : uploadedName
                        ? `已上传：${uploadedName}（点击可重新选择）`
                        : `点击选择或拖入 ${acceptMap[value.kind]} 文件`}
                  </p>
                  <p className="mt-0.5 text-[11px] text-muted-foreground">
                    上传后自动填入上方路径并只读校验文件结构（上限 512 MiB）
                  </p>
                </div>
                <span className="hidden shrink-0 rounded-md border bg-background px-2.5 py-1 text-xs font-medium text-foreground sm:inline-flex">
                  选择文件
                </span>
                <input
                  key={value.kind}
                  id="assessment-file"
                  type="file"
                  className="absolute inset-0 h-full w-full cursor-pointer opacity-0 disabled:cursor-not-allowed"
                  accept={acceptMap[value.kind]}
                  disabled={uploading}
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    e.target.value = "";
                    if (file) void upload(file);
                  }}
                />
              </div>
            </div>
          )}

          <fieldset disabled={uploading} className="min-w-0 disabled:opacity-50">
            <AssessmentConnectionFields
              key={value.kind}
              kind={value.kind}
              options={value.options ?? {}}
              onChange={(options) => change({ ...value, options })}
            />
          </fieldset>

          <div aria-live="polite" className="grid min-w-0 gap-2">
            {uploading && (
              <div className="flex items-center gap-2 rounded-md border bg-muted/40 px-3 py-2.5 text-xs text-muted-foreground">
                <Loader2Icon className="size-3.5 shrink-0 animate-spin motion-reduce:animate-none" />
                <span>正在上传到本机服务，完成后检查真实文件…</span>
              </div>
            )}
            {uploadError && (
              <div
                role="alert"
                className="flex items-start gap-2 rounded-md border border-red-500/25 bg-red-500/10 px-3 py-2.5 text-xs text-red-700 dark:text-red-300"
              >
                <AlertCircleIcon className="mt-0.5 size-4 shrink-0" />
                <p className="min-w-0 flex-1">{uploadError}</p>
              </div>
            )}
            {!uploading && !value.target.trim() && (
              <p className="rounded-md border border-dashed bg-muted/20 px-3 py-2.5 text-xs text-muted-foreground">
                请填写目标或选择文件以检查准备条件。
              </p>
            )}
            {!!value.target.trim() && !current && (
              <div className="flex items-center gap-2 rounded-md border bg-muted/40 px-3 py-2.5 text-xs text-muted-foreground">
                <Loader2Icon className="size-3.5 shrink-0 animate-spin motion-reduce:animate-none" />
                <span>正在只读检查输入与已有依赖…</span>
              </div>
            )}
            {!!value.target.trim() && current?.error && (
              <div
                role="alert"
                className="flex items-start gap-2 rounded-md border border-red-500/25 bg-red-500/10 px-3 py-2.5 text-xs text-red-700 dark:text-red-300"
              >
                <AlertCircleIcon className="mt-0.5 size-4 shrink-0" />
                <p className="min-w-0 flex-1">{current.error}</p>
              </div>
            )}
            {!!value.target.trim() && current?.preparation && (
              <AssessmentPreparationSummary preparation={current.preparation} />
            )}
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-3">
            <span className="text-muted-foreground text-xs">调整本地环境或模型配置后可重新核对</span>
            <Button
              type="button"
              variant="outline"
              className="min-h-11"
              onClick={() => {
                setResult(undefined);
                onPrepared({ key, canCreate: false });
                setRevision((n) => n + 1);
              }}
              disabled={!value.target.trim()}
            >
              <RefreshCwIcon className="size-3.5" />
              重新检查输入与环境
            </Button>
          </div>
        </div>
      )}
    </section>
  );
}

export function TaskAssessmentPanel({ taskId }: { taskId: string }) {
  const [state, setState] = React.useState<{ taskId: string; assessment?: TaskAssessment | null; error?: string }>();
  const [revision, setRevision] = React.useState(0);
  // biome-ignore lint/correctness/useExhaustiveDependencies: revision retries a failed load without changing task ownership.
  React.useEffect(() => {
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout>;
    const load = async () => {
      try {
        const result = await api.taskAssessment(taskId);
        if (!cancelled) setState({ taskId, assessment: result.assessment });
      } catch (error) {
        if (!cancelled) setState({ taskId, error: (error as Error).message });
      }
      if (!cancelled) timer = setTimeout(() => void load(), 10000);
    };
    void load();
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [taskId, revision]);
  const current = state?.taskId === taskId ? state : undefined;
  if (!current)
    return (
      <Card>
        <CardContent className="flex items-center gap-2.5 py-8 text-muted-foreground text-sm" role="status">
          <Loader2Icon className="size-4 animate-spin motion-reduce:animate-none" />
          <span>正在读取专项清单…</span>
        </CardContent>
      </Card>
    );
  if (current.error)
    return (
      <Card className="border-red-500/25">
        <CardContent className="grid gap-3 py-5">
          <div role="alert" className="flex items-start gap-2 text-sm text-red-700 dark:text-red-300">
            <AlertCircleIcon className="mt-0.5 size-4 shrink-0" />
            <p>专项清单读取失败：{current.error}</p>
          </div>
          <div className="flex">
            <Button variant="outline" className="min-h-11" onClick={() => setRevision((n) => n + 1)}>
              <RefreshCwIcon className="size-3.5" />
              重试读取清单
            </Button>
          </div>
        </CardContent>
      </Card>
    );
  if (!current.assessment)
    return (
      <Card>
        <CardContent className="flex flex-col items-center gap-2 py-10 text-center">
          <ClipboardListIcon className="size-7 text-muted-foreground/60" aria-hidden="true" />
          <p className="max-w-md text-muted-foreground text-sm">
            此任务未使用专项模式创建；不会将旧的执行记录追认为专项覆盖。
          </p>
        </CardContent>
      </Card>
    );
  return <TaskAssessmentChecklist taskId={taskId} assessment={current.assessment} LinkComponent={Link} />;
}
