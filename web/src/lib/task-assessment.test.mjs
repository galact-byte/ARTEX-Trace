import React from "react";

import { renderToStaticMarkup } from "react-dom/server";
import ts from "typescript";

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const source = readFileSync(new URL("../components/task-assessment-view.tsx", import.meta.url), "utf8");
const compiled = ts.transpileModule(source, {
  compilerOptions: { jsx: ts.JsxEmit.ReactJSX, module: ts.ModuleKind.CommonJS },
}).outputText;
const exports = {};
new Function("exports", "require", compiled)(exports, require);
const { AssessmentPreparationSummary, TaskAssessmentChecklist, AssessmentConnectionFields } = exports;
const plan = {
  label: "Android App",
  target: "E:/fixtures/app.apk",
  preparations: [{ title: "设备", detail: "设备可达性需执行时核实" }],
  checks: [{ id: "package", title: "安装包与配置" }],
};
const render = (component, props) => renderToStaticMarkup(React.createElement(component, props));

test("connection fields differ by object and keep dynamic input out of static mode", () => {
  const show = (kind, options = {}) => render(AssessmentConnectionFields, { kind, options, onChange: () => undefined });
  assert.match(show("server"), /明确端口/);
  assert.doesNotMatch(show("server"), /会话 ID|ADB/);
  assert.match(show("web"), /业务路径/);
  assert.doesNotMatch(show("android"), /id="assessment-serial"/);
  assert.match(show("android", { mode: "workflow" }), /id="assessment-serial"/);
  assert.match(show("ios", { mode: "workflow" }), /已有 Appium 会话 ID/);
  assert.match(show("miniapp", { mode: "workflow" }), /真实 appId/);
});

test("Android emulator mode needs only an APK and keeps optional device selection separate", () => {
  const html = render(AssessmentConnectionFields, {
    kind: "android",
    options: { mode: "emulator" },
    onChange: () => undefined,
  });
  assert.match(html, /value="emulator" selected=""/);
  assert.match(html, /打开模拟器并上传 APK/);
  assert.match(html, /多台设备/);
  assert.match(html, /不会覆盖/);
  assert.doesNotMatch(html, /id="assessment-package-id"|id="assessment-identity"/);
  assert.match(html, /<details/);
});

test("desktop miniapp has exact-domain scope and explicit bounded consent, without developer fields", () => {
  const html = render(AssessmentConnectionFields, {
    kind: "miniapp",
    options: { mode: "desktop", domains: ["m.kuaidi100.com"], capture_seconds: 60, capture_consent: false },
    onChange: () => undefined,
  });
  assert.match(html, /value="desktop" selected=""/);
  assert.match(html, /id="assessment-domains"/);
  assert.match(html, /id="assessment-capture-seconds"/);
  assert.match(html, /id="assessment-capture-consent"/);
  assert.match(html, /不抢前台/);
  assert.doesNotMatch(html, /id="assessment-app-id"|id="assessment-endpoint"|id="assessment-identity"/);
});

test("checklist names the actual automatic emulator connection", () => {
  const html = render(TaskAssessmentChecklist, {
    taskId: "79",
    assessment: { plan: { ...plan, kind: "android", options: { mode: "emulator" } }, checks: [] },
  });
  assert.match(html, /模拟器自动识别/);
  assert.doesNotMatch(html, /静态或匿名公开面检查/);
});

test("checklist shows desktop miniapp authorized domains, duration and consent scope", () => {
  const html = render(TaskAssessmentChecklist, {
    taskId: "80",
    assessment: {
      plan: {
        ...plan,
        kind: "miniapp",
        label: "微信小程序",
        target: "快递100",
        options: {
          mode: "desktop",
          domains: ["m.kuaidi100.com", "poll.kuaidi100.com"],
          capture_seconds: 90,
          capture_consent: true,
        },
      },
      checks: [],
    },
  });
  assert.match(html, /电脑小程序限定域名采集/);
  assert.match(html, /m\.kuaidi100\.com/);
  assert.match(html, /poll\.kuaidi100\.com/);
  assert.match(html, /90 秒/);
  assert.match(html, /限域临时分流/);
});

test("preparation displays configuration, unverified prerequisites and planned checks separately", () => {
  const html = render(AssessmentPreparationSummary, {
    preparation: {
      plan,
      scope: "configuration_only",
      can_create: false,
      configuration: [{ title: "inspect_android", ready: false, detail: "工具未绑定 worker" }],
    },
  });
  assert.match(html, /工具未绑定 worker/);
  assert.match(html, /设备可达性需执行时核实/);
  assert.match(html, /安装包与配置/);
  assert.match(html, /不代表目标、设备或模型连接已通过/);
});

test("preparation shows parsed artifact metadata without claiming a completed audit", () => {
  const html = render(AssessmentPreparationSummary, {
    preparation: {
      plan,
      scope: "local_inputs_only",
      can_create: true,
      configuration: [],
      artifact: {
        path: "E:/sample",
        format: "wechat-project",
        app_id: "wx1234567890abcdef",
        pages: ["pages/orders/index"],
        entry_count: 2,
      },
    },
  });
  assert.match(html, /wx1234567890abcdef/);
  assert.match(html, /pages\/orders\/index/);
  assert.match(html, /完整静态审计/);
});

test("checklist retains the selected connection scope and never implies a verified identity", () => {
  const html = render(TaskAssessmentChecklist, {
    taskId: "78",
    assessment: {
      plan: {
        ...plan,
        kind: "android",
        options: {
          mode: "workflow",
          serial: "fixture-serial",
          package_id: "com.example.fixture",
          identity: "测试身份标签",
        },
      },
      checks: [],
    },
  });
  assert.match(html, /已有会话/);
  assert.match(html, /fixture-serial/);
  assert.match(html, /com.example.fixture/);
  assert.match(html, /测试身份标签/);
  assert.match(html, /不证明登录身份/);
});

test("checklist distinguishes execution metadata from security verdict and retains blocked reasons", () => {
  const html = render(TaskAssessmentChecklist, {
    taskId: "77",
    assessment: {
      plan,
      checks: [
        {
          id: "package",
          title: "安装包与配置",
          intent_id: "123",
          status: { code: "recorded", label: "已结束，有工具记录" },
          tool_results: 3,
          tool_errors: 1,
          last_summary: "解析安装包完成",
          reason: "",
        },
        {
          id: "device",
          title: "设备与真实页面",
          intent_id: "124",
          status: { code: "blocked", label: "执行受阻" },
          tool_results: 0,
          tool_errors: 0,
          reason: "未提供设备 serial",
          last_summary: "",
        },
        {
          id: "source",
          title: "检查缺失",
          intent_id: "0",
          status: { code: "missing", label: "检查记录缺失" },
          tool_results: 0,
          tool_errors: 0,
          reason: "原始意图不存在",
          last_summary: "",
        },
      ],
    },
  });
  assert.match(html, /执行结束不代表安全通过/);
  assert.match(html, /未提供设备 serial/);
  assert.match(html, /解析安装包完成/);
  assert.match(html, /失败 1/);
  assert.match(html, /session=intent%3A123/);
  assert.doesNotMatch(html, /session=intent%3A0/);
  assert.match(html, /tab=findings/);
  assert.match(html, /tab=retests/);
});
