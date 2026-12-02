import * as React from "react";

import type { AssessmentKind, AssessmentOptions, AssessmentPreparation, TaskAssessment } from "@/lib/task-assessment";

const connectionInputClass =
  "border-input bg-background dark:bg-input/30 min-h-11 w-full min-w-0 rounded-md border px-3 py-2 text-sm shadow-xs transition-[color,box-shadow] placeholder:text-muted-foreground focus-visible:border-ring focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50";

const connectionSelectClass = `${connectionInputClass} appearance-none pr-9 cursor-pointer`;

function ChevronDownSvg({ className = "size-4" }: { className?: string }) {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
    >
      <path d="m6 9 6 6 6-6" />
    </svg>
  );
}

function CheckCircleSvg({ className = "size-4" }: { className?: string }) {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
    >
      <circle cx="12" cy="12" r="10" />
      <path d="m9 12 2 2 4-4" />
    </svg>
  );
}

function AlertCircleSvg({ className = "size-4" }: { className?: string }) {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
    >
      <circle cx="12" cy="12" r="10" />
      <path d="M12 8v4" />
      <path d="M12 16h.01" />
    </svg>
  );
}

function InfoSvg({ className = "size-4" }: { className?: string }) {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
    >
      <circle cx="12" cy="12" r="10" />
      <path d="M12 16v-4" />
      <path d="M12 8h.01" />
    </svg>
  );
}

function ArrowUpRightSvg({ className = "size-3.5" }: { className?: string }) {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
    >
      <path d="M7 7h10v10" />
      <path d="M7 17 17 7" />
    </svg>
  );
}

function FileCodeSvg({ className = "size-4" }: { className?: string }) {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
    >
      <path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z" />
      <path d="M14 2v4a2 2 0 0 0 2 2h4" />
      <path d="m10 13-2 2 2 2" />
      <path d="m14 17 2-2-2-2" />
    </svg>
  );
}

function InfoNotice({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex items-start gap-2 rounded-md border border-border/70 bg-muted/40 px-3 py-2.5 text-xs leading-relaxed text-muted-foreground">
      <InfoSvg className="mt-0.5 size-3.5 shrink-0 text-muted-foreground/80" />
      <p className="min-w-0 flex-1">{children}</p>
    </div>
  );
}

function ConnectionText({
  name,
  label,
  value,
  onChange,
  placeholder,
  mono = false,
}: {
  name: string;
  label: string;
  value?: string;
  onChange: (value: string) => void;
  placeholder?: string;
  mono?: boolean;
}) {
  const id = `assessment-${name}`;
  return (
    <div className="grid min-w-0 gap-1.5">
      <label htmlFor={id} className="font-medium text-sm">
        {label}
      </label>
      <input
        id={id}
        className={`${connectionInputClass}${mono ? " font-mono text-xs" : ""}`}
        value={value ?? ""}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        autoComplete="off"
      />
    </div>
  );
}

function parsePorts(raw: string): number[] {
  return raw
    .split(/[,，]/)
    .map((s) => s.trim())
    .filter(Boolean)
    .map(Number);
}

function parseLines(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean);
}

export function AssessmentConnectionFields({
  kind,
  options: o,
  onChange,
}: {
  kind: AssessmentKind;
  options: AssessmentOptions;
  onChange: (value: AssessmentOptions) => void;
}) {
  const workflow = o.mode === "workflow";
  const set = (name: keyof AssessmentOptions, value: string) => onChange({ ...o, [name]: value });

  // Keep raw text drafts in sync with external resets/mode switches without
  // fighting commas or trailing newlines while the user is typing.
  const portsProp = o.ports?.join(",") ?? "";
  const [portsDraft, setPortsDraft] = React.useState(portsProp);
  React.useEffect(() => {
    setPortsDraft((prev) => {
      const normalizedPrev = parsePorts(prev).join(",");
      return normalizedPrev === portsProp ? prev : portsProp;
    });
  }, [portsProp]);

  const defaultPaths = kind === "miniapp" ? "" : "/";
  const pathsProp = o.paths?.join("\n") ?? defaultPaths;
  const [pathsDraft, setPathsDraft] = React.useState(pathsProp);
  React.useEffect(() => {
    setPathsDraft((prev) => {
      const normalizedPrev = parseLines(prev).join("\n");
      return normalizedPrev === pathsProp ? prev : pathsProp;
    });
  }, [pathsProp]);

  const domainsProp = o.domains?.join("\n") ?? "";
  const [domainsDraft, setDomainsDraft] = React.useState(domainsProp);
  React.useEffect(() => {
    setDomainsDraft((prev) => {
      const normalizedPrev = parseLines(prev).join("\n");
      return normalizedPrev === domainsProp ? prev : domainsProp;
    });
  }, [domainsProp]);

  const paths = (miniapp: boolean) => (
    <div className="grid gap-1.5">
      <label htmlFor="assessment-paths" className="font-medium text-sm">
        {miniapp ? "已有小程序页面（一行一个）" : "业务路径（一行一个）"}
      </label>
      <textarea
        id="assessment-paths"
        className={`${connectionInputClass} min-h-24 font-mono text-xs leading-relaxed`}
        value={pathsDraft}
        placeholder={miniapp ? "/pages/orders/index" : "/\n/orders"}
        onChange={(e) => {
          const next = e.target.value;
          setPathsDraft(next);
          onChange({ ...o, paths: parseLines(next) });
        }}
      />
      <p className="text-muted-foreground text-xs leading-relaxed">
        {miniapp
          ? "请按上方读取到的工程页面填写，不自动登录或提交业务操作。"
          : "仅接受当前站点内以 / 开头的路径，不扩大到其他站点。"}
      </p>
    </div>
  );

  return (
    <fieldset className="grid min-w-0 gap-4">
      <legend className="sr-only">专项接入参数</legend>
      {kind === "server" ? (
        <>
          <div className="grid gap-1.5">
            <label htmlFor="assessment-ports" className="font-medium text-sm">
              明确端口（逗号分隔）
            </label>
            <input
              id="assessment-ports"
              className={`${connectionInputClass} font-mono text-xs`}
              value={portsDraft}
              placeholder="80,443；目标带端口时沿用目标端口"
              onChange={(e) => {
                const next = e.target.value;
                setPortsDraft(next);
                onChange({ ...o, ports: parsePorts(next) });
              }}
            />
          </div>
          <InfoNotice>
            仅检查这些服务端口；留空且目标未带端口时使用 80、443。此入口不连接 SSH，也不执行系统配置审计。
          </InfoNotice>
        </>
      ) : (
        <>
          <div className="grid gap-1.5">
            <label htmlFor="assessment-mode" className="font-medium text-sm">
              接入方式
            </label>
            <div className="relative">
              <select
                id="assessment-mode"
                className={connectionSelectClass}
                value={o.mode ?? "static"}
                onChange={(e) =>
                  onChange({
                    mode: e.target.value as AssessmentOptions["mode"],
                    paths: kind === "web" ? o.paths : undefined,
                    ...(e.target.value === "desktop"
                      ? { capture_seconds: 60, domains: [], capture_consent: false }
                      : {}),
                  })
                }
              >
                {kind === "android" && <option value="emulator">打开模拟器并上传 APK（自动识别）</option>}
                {kind === "miniapp" && <option value="desktop">已打开的电脑小程序（限定域名采集）</option>}
                <option value="static">{kind === "web" ? "匿名站点与公开路径" : "仅本机包或工程静态检查"}</option>
                <option value="workflow">
                  {kind === "web" ? "已有登录态的浏览器流程" : "静态检查 + 已有设备或开发工具会话"}
                </option>
              </select>
              <ChevronDownSvg className="pointer-events-none absolute top-1/2 right-3 size-4 -translate-y-1/2 text-muted-foreground" />
            </div>
          </div>

          {kind === "android" && o.mode === "emulator" && (
            <div className="grid min-w-0 gap-3">
              <InfoNotice>
                自动识别 APK 包名、启动页与唯一在线设备。仅新装或复用相同
                APK，不会覆盖其他版本、卸载或清除已有应用数据。登录和验证码需人工完成。
              </InfoNotice>
              <details className="group min-w-0 rounded-md border border-border/80 bg-muted/20 px-3 py-1">
                <summary className="flex min-h-11 cursor-pointer list-none items-center justify-between gap-2 py-2 font-medium text-sm select-none">
                  <span>多台设备时指定目标（可选）</span>
                  <ChevronDownSvg className="size-4 shrink-0 text-muted-foreground transition-transform duration-150 group-open:rotate-180" />
                </summary>
                <div className="border-t border-border/60 pt-3 pb-3">
                  <ConnectionText
                    name="serial"
                    label="目标设备 ADB serial（留空自动识别）"
                    value={o.serial}
                    onChange={(v) => set("serial", v)}
                    placeholder="例如：emulator-5554"
                    mono
                  />
                </div>
              </details>
            </div>
          )}

          {kind === "miniapp" && o.mode === "desktop" && (
            <div className="grid min-w-0 gap-4 rounded-lg border border-border/80 bg-muted/20 p-3.5">
              <div className="grid gap-1.5">
                <div className="flex items-center justify-between gap-2">
                  <label htmlFor="assessment-domains" className="font-medium text-sm">
                    本次授权域名（一行一个）
                  </label>
                  <span className="text-muted-foreground text-xs tabular-nums">
                    已填 {o.domains?.length ?? 0} / 10
                  </span>
                </div>
                <textarea
                  id="assessment-domains"
                  className={`${connectionInputClass} min-h-24 font-mono text-xs leading-relaxed`}
                  value={domainsDraft}
                  placeholder="填写小程序实际使用的精确域名，不填网址或通配符"
                  onChange={(e) => {
                    const next = e.target.value;
                    setDomainsDraft(next);
                    onChange({
                      ...o,
                      domains: parseLines(next),
                      capture_consent: false,
                    });
                  }}
                />
              </div>
              <div className="grid gap-1.5">
                <label htmlFor="assessment-capture-seconds" className="font-medium text-sm">
                  采集时长（秒，5–180）
                </label>
                <input
                  id="assessment-capture-seconds"
                  type="number"
                  min={5}
                  max={180}
                  step={1}
                  className={`${connectionInputClass} tabular-nums`}
                  value={o.capture_seconds ?? 60}
                  onChange={(e) =>
                    onChange({ ...o, capture_seconds: Number(e.target.value), capture_consent: false })
                  }
                />
              </div>
              <label
                htmlFor="assessment-capture-consent"
                className={`flex min-h-11 cursor-pointer items-start gap-3 rounded-md border px-3 py-2.5 text-sm transition-colors duration-150 ${
                  o.capture_consent
                    ? "border-emerald-500/35 bg-emerald-500/8 text-foreground"
                    : "border-border bg-background hover:bg-accent/40"
                }`}
              >
                <input
                  id="assessment-capture-consent"
                  type="checkbox"
                  className="mt-0.5 size-4.5 shrink-0 accent-primary"
                  checked={o.capture_consent ?? false}
                  onChange={(e) => onChange({ ...o, capture_consent: e.target.checked })}
                />
                <span className="leading-relaxed">
                  同意本任务仅对小程序进程与以上域名临时分流，结束或取消后恢复；不改系统代理、不新增证书、不抢前台。
                </span>
              </label>
              <InfoNotice>
                无需工程。任务进入采集阶段后，请在时限内操作已打开的小程序。复用已有 Mihomo、Java、Burp
                与受信任证书；缺失时停止，不自动安装。采集不等于接口安全检查已通过，同域名的其他小程序请求仍需辨别。
              </InfoNotice>
            </div>
          )}

          {kind === "web" && paths(false)}

          {workflow && (
            <div key={kind} className="grid min-w-0 gap-4 rounded-lg border border-border/80 bg-muted/20 p-3.5">
              <ConnectionText
                name="identity"
                label="测试账号或角色标签（不填密码）"
                value={o.identity}
                onChange={(v) => set("identity", v)}
                placeholder="例如：普通测试用户"
              />
              {kind === "web" && (
                <ConnectionText
                  name="storage-state"
                  label="已有浏览器登录态文件（可选）"
                  value={o.storage_state}
                  onChange={(v) => set("storage_state", v)}
                  placeholder="浏览器服务器上的 storageState JSON 绝对路径"
                  mono
                />
              )}
              {kind === "android" && (
                <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                  <ConnectionText
                    name="serial"
                    label="已连接设备的 ADB serial"
                    value={o.serial}
                    onChange={(v) => set("serial", v)}
                    placeholder="请与 ADB 中已有设备编号一致"
                    mono
                  />
                  <ConnectionText
                    name="package-id"
                    label="设备中已有应用包名"
                    value={o.package_id}
                    onChange={(v) => set("package_id", v)}
                    placeholder="com.example.app"
                    mono
                  />
                </div>
              )}
              {kind === "ios" && (
                <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                  <ConnectionText
                    name="endpoint"
                    label="已有 Appium 服务地址"
                    value={o.endpoint}
                    onChange={(v) => set("endpoint", v)}
                    placeholder="http://127.0.0.1:4723"
                    mono
                  />
                  <ConnectionText
                    name="session-id"
                    label="已有 Appium 会话 ID"
                    value={o.session_id}
                    onChange={(v) => set("session_id", v)}
                    mono
                  />
                  <ConnectionText
                    name="device-id"
                    label="该会话的设备 UDID"
                    value={o.device_id}
                    onChange={(v) => set("device_id", v)}
                    mono
                  />
                  <ConnectionText
                    name="package-id"
                    label="该会话的应用 bundle ID"
                    value={o.package_id}
                    onChange={(v) => set("package_id", v)}
                    placeholder="com.example.app"
                    mono
                  />
                </div>
              )}
              {kind === "miniapp" && (
                <>
                  <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                    <ConnectionText
                      name="endpoint"
                      label="已开启自动化的开发者工具 WebSocket"
                      value={o.endpoint}
                      onChange={(v) => set("endpoint", v)}
                      placeholder="ws://127.0.0.1:9420"
                      mono
                    />
                    <ConnectionText
                      name="app-id"
                      label="工程中的真实 appId"
                      value={o.app_id}
                      onChange={(v) => set("app_id", v)}
                      placeholder="wx 开头的真实 appId"
                      mono
                    />
                  </div>
                  {paths(true)}
                </>
              )}
              <InfoNotice>
                {kind === "web"
                  ? "使用现有 Playwright MCP，只访问所列路径；不替您登录、不上传密码、不修改认证或浏览器配置。"
                  : "仅复用已有会话。Android/iOS 先读取界面与截图，小程序访问所列页面；不安装应用、不配置代理或证书、不自动改变授权。"}
              </InfoNotice>
            </div>
          )}
        </>
      )}
    </fieldset>
  );
}

export function AssessmentPreparationSummary({ preparation }: { preparation: AssessmentPreparation }) {
  const readyCount = preparation.configuration.filter((item) => item.ready).length;
  const pendingCount = preparation.configuration.length - readyCount;

  return (
    <section className="grid min-w-0 gap-3 text-sm" aria-label="专项准备检查结果">
      <div
        className={`flex items-start gap-2.5 rounded-lg border px-3.5 py-2.5 ${
          preparation.can_create
            ? "border-emerald-500/25 bg-emerald-500/8 text-emerald-700 dark:text-emerald-300"
            : "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300"
        }`}
      >
        {preparation.can_create ? (
          <CheckCircleSvg className="mt-0.5 size-4 shrink-0" />
        ) : (
          <AlertCircleSvg className="mt-0.5 size-4 shrink-0" />
        )}
        <div className="min-w-0 flex-1 space-y-0.5">
          <p className="font-medium text-xs">
            {preparation.can_create
              ? `只读核对通过（${readyCount}/${preparation.configuration.length} 项配置就绪），可创建任务`
              : `尚有 ${pendingCount} 项配置需要处理后才能创建`}
          </p>
          <p className="text-muted-foreground text-xs leading-relaxed">
            只读核对本机输入与配置，不代表目标、设备或模型连接已通过，也不代表已完成完整静态审计。
          </p>
        </div>
      </div>

      {preparation.configuration.length > 0 && (
        <ul className="divide-y divide-border/70 overflow-hidden rounded-lg border bg-card">
          {preparation.configuration.map((item) => (
            <li key={item.title} className="flex items-start gap-2.5 px-3.5 py-2.5 [overflow-wrap:anywhere]">
              {item.ready ? (
                <CheckCircleSvg className="mt-0.5 size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
              ) : (
                <AlertCircleSvg className="mt-0.5 size-4 shrink-0 text-red-600 dark:text-red-400" />
              )}
              <div className="min-w-0 flex-1 space-y-0.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="font-medium text-xs text-foreground">
                    {item.title} · {item.ready ? "配置就绪" : "需要处理"}
                  </p>
                  <span
                    className={`inline-flex items-center rounded-md border px-1.5 py-0.5 text-[11px] font-medium ${
                      item.ready
                        ? "border-emerald-500/20 bg-emerald-500/12 text-emerald-600 dark:text-emerald-400"
                        : "border-red-500/20 bg-red-500/12 text-red-600 dark:text-red-400"
                    }`}
                  >
                    {item.ready ? "就绪" : "待处理"}
                  </span>
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">{item.detail}</p>
              </div>
            </li>
          ))}
        </ul>
      )}

      {preparation.artifact && (
        <section
          className="grid min-w-0 gap-2 rounded-lg border bg-muted/30 p-3.5 text-xs [overflow-wrap:anywhere]"
          aria-label="已读取的本机输入"
        >
          <div className="flex items-center gap-1.5 font-medium text-foreground">
            <FileCodeSvg className="size-3.5 shrink-0 text-muted-foreground" />
            <h3>已读取的本机输入</h3>
          </div>
          <p className="rounded bg-background/80 px-2 py-1 font-mono text-[11px] text-foreground">
            {preparation.artifact.path}
          </p>
          {preparation.artifact.app_id && (
            <p className="font-mono text-foreground">工程 appId：{preparation.artifact.app_id}</p>
          )}
          {preparation.artifact.manifest && (
            <p className="text-muted-foreground">
              包内主配置：{preparation.artifact.manifest} · 文件条目 {preparation.artifact.entry_count}
            </p>
          )}
          {preparation.artifact.format === "wxapkg-header-only" && (
            <p className="text-muted-foreground">已核对未加密包头与长度；完整索引解析在任务内执行。</p>
          )}
          {!!preparation.artifact.pages?.length && (
            <p className="text-muted-foreground leading-relaxed">
              工程页面：{preparation.artifact.pages.join("、")}
            </p>
          )}
        </section>
      )}

      <details className="group rounded-lg border bg-card px-3.5 py-1">
        <summary className="flex min-h-11 cursor-pointer list-none items-center justify-between gap-2 py-2 font-medium text-xs select-none">
          <span>执行条件与检查清单</span>
          <span className="inline-flex items-center gap-2 text-muted-foreground font-normal tabular-nums">
            <span>
              {preparation.plan.preparations.length} 项前提 · {preparation.plan.checks.length} 项检查
            </span>
            <ChevronDownSvg className="size-4 transition-transform duration-150 group-open:rotate-180" />
          </span>
        </summary>
        <ul className="grid gap-2.5 border-t border-border/70 py-3 text-xs">
          {preparation.plan.preparations.map((item) => (
            <li key={item.title} className="rounded-md bg-muted/40 px-2.5 py-2">
              <p className="font-medium text-foreground">{item.title}</p>
              <p className="mt-0.5 text-muted-foreground leading-relaxed">{item.detail}</p>
            </li>
          ))}
          {preparation.plan.checks.map((item, index) => (
            <li key={item.id} className="flex items-start gap-2 text-foreground">
              <span className="mt-0.5 inline-flex size-4.5 shrink-0 items-center justify-center rounded-full bg-muted font-mono text-[11px] text-muted-foreground tabular-nums">
                {index + 1}
              </span>
              <span className="leading-relaxed">
                {item.title}
              </span>
            </li>
          ))}
        </ul>
      </details>
    </section>
  );
}

type CheckTone = {
  badge: string;
  dot: string;
};

const checkStatusTones: Record<string, CheckTone> = {
  waiting: {
    badge: "bg-slate-500/15 text-slate-600 dark:text-slate-400 border-slate-500/20",
    dot: "bg-slate-500",
  },
  running: {
    badge: "bg-blue-500/15 text-blue-600 dark:text-blue-400 border-blue-500/20",
    dot: "bg-blue-500",
  },
  paused: {
    badge: "bg-amber-500/15 text-amber-600 dark:text-amber-400 border-amber-500/20",
    dot: "bg-amber-500",
  },
  blocked: {
    badge: "bg-red-500/15 text-red-600 dark:text-red-400 border-red-500/20",
    dot: "bg-red-500",
  },
  recorded: {
    badge: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border-emerald-500/20",
    dot: "bg-emerald-500",
  },
  unrecorded: {
    badge: "bg-amber-500/15 text-amber-600 dark:text-amber-400 border-amber-500/20",
    dot: "bg-amber-500",
  },
  skipped: {
    badge: "bg-muted text-muted-foreground border-border",
    dot: "bg-muted-foreground",
  },
  missing: {
    badge: "bg-red-500/15 text-red-600 dark:text-red-400 border-red-500/20",
    dot: "bg-red-500",
  },
};

export interface AssessmentLinkProps {
  href: string;
  className?: string;
  children: React.ReactNode;
}

export function TaskAssessmentChecklist({
  taskId,
  assessment,
  LinkComponent,
}: {
  taskId: string;
  assessment: TaskAssessment;
  LinkComponent?: React.ComponentType<AssessmentLinkProps>;
}) {
  const Anchor: React.ElementType = LinkComponent ?? "a";
  const href = (tab: string) => `/function/tasks/detail/?id=${encodeURIComponent(taskId)}&tab=${tab}`;
  const options = assessment.plan.options ?? {};
  let connectionTitle = options.mode === "workflow" ? "静态检查与已有会话" : "静态或匿名公开面检查";
  if (assessment.plan.kind === "server") connectionTitle = "明确端口的服务检查";
  if (options.mode === "emulator") connectionTitle = "模拟器自动识别、安装与启动";
  if (options.mode === "desktop") connectionTitle = "电脑小程序限定域名采集";

  const connection: [string, string | undefined, boolean?][] = [
    ["明确端口", options.ports?.join(", "), true],
    ["业务路径", options.paths?.join("、"), true],
    ["本次授权域名", options.domains?.length ? options.domains.join("、") : undefined, true],
    ["采集时长", options.capture_seconds ? `${options.capture_seconds} 秒` : undefined, false],
    ["分流授权", options.capture_consent ? "已确认仅限域临时分流，任务结束或取消后自动恢复" : undefined, false],
    ["测试身份标签", options.identity, false],
    ["ADB serial", options.serial, true],
    ["应用标识", options.package_id, true],
    ["已有服务地址", options.endpoint, true],
    ["Appium 会话", options.session_id, true],
    ["设备 UDID", options.device_id, true],
    ["工程 appId", options.app_id, true],
    ["浏览器登录态文件", options.storage_state, true],
  ];
  const visibleConnection = connection.filter(([, value]) => Boolean(value));

  const totalChecks = assessment.checks.length;
  const recordedCount = assessment.checks.filter((c) => c.status.code === "recorded").length;
  const activeCount = assessment.checks.filter((c) => c.status.code === "running" || c.status.code === "waiting").length;
  const blockedCount = assessment.checks.filter(
    (c) => c.status.code === "blocked" || c.status.code === "missing" || c.status.code === "unrecorded",
  ).length;
  const totalToolResults = assessment.checks.reduce((sum, c) => sum + c.tool_results, 0);
  const totalToolErrors = assessment.checks.reduce((sum, c) => sum + c.tool_errors, 0);

  const modeTag =
    assessment.plan.kind === "server"
      ? "端口服务检查"
      : options.mode === "desktop"
        ? "限定域名采集"
        : options.mode === "emulator"
          ? "模拟器自动"
          : options.mode === "workflow"
            ? "已有会话流程"
            : "静态 / 公开面";
  const actionLinkClass =
    "inline-flex min-h-11 items-center gap-1.5 rounded-md border border-border bg-background px-3 py-2 text-xs font-medium text-foreground shadow-xs transition-colors duration-150 hover:bg-accent dark:border-input dark:bg-input/30 dark:hover:bg-input/50";

  return (
    <section className="grid min-w-0 gap-4" aria-label="专项执行清单">
      <div className="grid min-w-0 gap-4 rounded-xl border bg-card p-5 shadow-xs">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="grid min-w-0 gap-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="font-semibold text-base tracking-tight">{assessment.plan.label} · 专项执行清单</h2>
              <span className="inline-flex items-center rounded-md border border-border/80 bg-muted px-2 py-0.5 text-xs font-medium text-muted-foreground">
                {modeTag}
              </span>
            </div>
            <p className="break-all font-mono text-xs text-muted-foreground">目标：{assessment.plan.target}</p>
          </div>

          <nav className="flex flex-wrap items-center gap-2" aria-label="专项结果核验">
            <Anchor className={actionLinkClass} href={href("findings")}>
              查看发现与证据核验
              <ArrowUpRightSvg />
            </Anchor>
            <Anchor className={actionLinkClass} href={href("retests")}>
              查看复测
              <ArrowUpRightSvg />
            </Anchor>
          </nav>
        </div>

        <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
          <div className="rounded-lg border bg-muted/30 px-3 py-2.5">
            <div className="text-[11px] text-muted-foreground">检查项总数</div>
            <div className="mt-0.5 font-semibold text-lg tabular-nums">{totalChecks}</div>
          </div>
          <div className="rounded-lg border bg-emerald-500/8 px-3 py-2.5">
            <div className="text-[11px] text-emerald-700 dark:text-emerald-400">有工具记录</div>
            <div className="mt-0.5 font-semibold text-lg text-emerald-700 tabular-nums dark:text-emerald-300">
              {recordedCount}
            </div>
          </div>
          <div className="rounded-lg border bg-muted/30 px-3 py-2.5">
            <div className="text-[11px] text-muted-foreground">待执行 / 进行中</div>
            <div className="mt-0.5 font-semibold text-lg tabular-nums">{activeCount}</div>
          </div>
          <div
            className={`rounded-lg border px-3 py-2.5 ${
              blockedCount > 0 ? "border-red-500/25 bg-red-500/8" : "bg-muted/30"
            }`}
          >
            <div
              className={`text-[11px] ${
                blockedCount > 0 ? "text-red-700 dark:text-red-400" : "text-muted-foreground"
              }`}
            >
              受阻 / 缺证据
            </div>
            <div
              className={`mt-0.5 font-semibold text-lg tabular-nums ${
                blockedCount > 0 ? "text-red-700 dark:text-red-300" : ""
              }`}
            >
              {blockedCount}
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
          <p className="leading-relaxed">
            执行结束不代表安全通过；工具记录只说明发生过调用，漏洞结论请查看发现的证据核验与复测结果。
          </p>
          <span className="shrink-0 font-mono tabular-nums">
            工具调用 {totalToolResults} 次 · 失败 {totalToolErrors} 次
          </span>
        </div>
      </div>

      <section
        className="grid min-w-0 gap-3 rounded-xl border bg-card p-5 text-sm shadow-xs"
        aria-label="本任务接入范围"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="font-medium text-sm">{connectionTitle}</h3>
          <span className="rounded-md bg-muted px-2 py-0.5 text-xs text-muted-foreground">创建时锁定范围</span>
        </div>
        {visibleConnection.length > 0 && (
          <dl className="grid gap-x-6 gap-y-2.5 text-xs sm:grid-cols-2 [overflow-wrap:anywhere]">
            {visibleConnection.map(([label, value, mono]) => (
              <div key={label} className="rounded-md border border-border/60 bg-muted/25 px-3 py-2">
                <dt className="text-muted-foreground">{label}：</dt>
                <dd className={`mt-0.5 text-foreground ${mono ? "font-mono text-[11px]" : ""}`}>{value}</dd>
              </div>
            ))}
          </dl>
        )}
        {options.mode === "workflow" && (
          <InfoNotice>标签不证明登录身份；设备与会话是否可用，以任务内真实执行记录为准。</InfoNotice>
        )}
      </section>

      <div className="overflow-hidden rounded-xl border bg-card shadow-xs">
        <div className="border-b px-5 py-3">
          <div className="font-medium text-sm">逐项执行明细</div>
        </div>
        <ol className="divide-y divide-border/70">
          {assessment.checks.map((check, index) => {
            const tone = checkStatusTones[check.status.code] ?? checkStatusTones.skipped;
            return (
              <li key={check.id} className="grid min-w-0 gap-2.5 px-5 py-4">
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2.5">
                    <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-md border bg-muted/60 font-mono text-xs text-muted-foreground tabular-nums">
                      {index + 1}
                    </span>
                    <h3 className="font-medium text-sm">{check.title}</h3>
                  </div>
                  <span
                    className={`inline-flex shrink-0 items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs font-medium whitespace-nowrap ${tone.badge}`}
                  >
                    <span className={`size-1.5 rounded-full ${tone.dot}`} />
                    {check.status.label}
                  </span>
                </div>

                <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground tabular-nums">
                  <p>
                    工具记录 {check.tool_results} ·{" "}
                    <span className={check.tool_errors > 0 ? "font-medium text-red-600 dark:text-red-400" : ""}>
                      失败 {check.tool_errors}
                    </span>
                  </p>
                </div>

                {check.reason && (
                  <p className="rounded-md border border-red-500/20 bg-red-500/8 px-3 py-2 text-xs text-red-700 [overflow-wrap:anywhere] dark:text-red-300">
                    原因：{check.reason}
                  </p>
                )}

                {check.last_summary && (
                  <p className="rounded-md border border-border/60 bg-muted/35 px-3 py-2 text-xs leading-relaxed text-foreground [overflow-wrap:anywhere]">
                    最近记录：{check.last_summary}
                  </p>
                )}

                {check.status.code === "unrecorded" && (
                  <p className="rounded-md border border-amber-500/25 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
                    没有工具执行证据，不能据此认定已完成检查。
                  </p>
                )}

                {check.intent_id !== "0" && (
                  <div className="pt-0.5">
                    <Anchor className={`${actionLinkClass} w-fit`} href={`${href("sessions")}&session=${encodeURIComponent(`intent:${check.intent_id}`)}`}>
                      查看执行记录 #{check.intent_id}
                      <ArrowUpRightSvg />
                    </Anchor>
                  </div>
                )}
              </li>
            );
          })}
        </ol>
      </div>
    </section>
  );
}
