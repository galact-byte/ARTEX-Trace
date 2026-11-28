import React from "react";

import { renderToStaticMarkup } from "react-dom/server";
import ts from "typescript";

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const root = new URL("../", import.meta.url);
const cache = new Map();
function load(path, parent = root) {
  if (path === "@/components/ui/sheet") {
    // Portals do not render on the server; test the editor's own form markup.
    const content = ({ children }) => React.createElement("div", null, children);
    return {
      Sheet: ({ open, children }) => (open ? content({ children }) : null),
      SheetContent: content,
      SheetDescription: content,
      SheetHeader: content,
      SheetTitle: content,
    };
  }
  if (!path.startsWith("@/") && !path.startsWith(".")) return require(path);
  const base = path.startsWith("@/") ? new URL(path.slice(2), root) : new URL(path, parent);
  const filename = [".tsx", ".ts"]
    .map((ext) => new URL(base.href + ext))
    .find((url) => {
      try {
        readFileSync(url);
        return true;
      } catch {
        return false;
      }
    });
  if (!filename) throw new Error(`Missing source: ${path}`);
  if (cache.has(filename.href)) return cache.get(filename.href);
  let compiled = ts.transpileModule(readFileSync(filename, "utf8"), {
    fileName: filename.pathname,
    compilerOptions: { jsx: ts.JsxEmit.ReactJSX, module: ts.ModuleKind.CommonJS },
  }).outputText;
  if (filename.pathname.endsWith("/system/tools/page.tsx")) {
    compiled += "\nexports.editors = { ToolEditor, CustomToolDialog };";
  }
  const exports = {};
  cache.set(filename.href, exports);
  new Function("exports", "require", compiled)(exports, (specifier) => load(specifier, filename));
  return exports;
}

const { default: ToolsPage, editors } = load("@/app/(main)/system/tools/page");
const { default: RuntimeChecks, RuntimeResults } = load("@/app/(main)/system/tools/runtime-checks");
function assertControlsHaveLabels(html) {
  const labels = [...html.matchAll(/<label\b([^>]*)>([\s\S]*?)<\/label>/g)];
  const labelledIds = new Set(labels.map((label) => /\bfor="([^"]+)"/.exec(label[1])?.[1]));
  const ids = [...html.matchAll(/\bid="([^"]+)"/g)].map((match) => match[1]);
  assert.equal(ids.length, new Set(ids).size, "form IDs must be unique");
  let checked = 0;
  for (const [tag] of html.matchAll(/<(?:input|textarea|button)\b[^>]*>/g)) {
    if (tag.includes('aria-hidden="true"')) continue;
    if (tag.startsWith("<button") && !/role="(?:checkbox|switch|combobox)"/.test(tag)) continue;
    const id = /\bid="([^"]+)"/.exec(tag)?.[1];
    assert.ok(id && labelledIds.has(id), `control has no associated visible label: ${tag}`);
    checked++;
  }
  assert.ok(checked >= 5, `expected editable controls, got ${checked}`);
}

test("built-in tool controls have unique IDs and visible associated labels", () => {
  const html = renderToStaticMarkup(
    React.createElement(editors.ToolEditor, {
      tool: {
        key: "sample",
        description: "Fixture",
        agents: ["worker"],
        enabled: true,
        schema: {
          type: "object",
          properties: {
            count: { type: "integer", default: 1 },
            targets: { type: "array", items: { properties: { path: { type: "string" } } } },
          },
        },
      },
      agents: [{ key: "worker", name: "Worker" }],
      captureOn: true,
      onSaved() {
        assert.fail("static rendering must not save a tool");
      },
      onClose() {
        assert.fail("static rendering must not close an editor");
      },
    }),
  );
  assertControlsHaveLabels(html);
});

test("new custom tool controls have unique IDs and visible associated labels", () => {
  const html = renderToStaticMarkup(
    React.createElement(editors.CustomToolDialog, {
      edit: "new",
      agents: [{ key: "worker", name: "Worker" }],
      onSaved() {
        assert.fail("static rendering must not save a custom tool");
      },
      onClose() {
        assert.fail("static rendering must not close a custom editor");
      },
    }),
  );
  assertControlsHaveLabels(html);
});

test("tools page exposes runtime checks separately from tool configuration", () => {
  const html = renderToStaticMarkup(React.createElement(ToolsPage));
  assert.match(html, /运行环境/);
});

test("runtime panel distinguishes initial loading from absent records", () => {
  const html = renderToStaticMarkup(React.createElement(RuntimeChecks));
  assert.match(html, /正在读取运行环境清单/);
  assert.match(html, /disabled/);
  assert.doesNotMatch(html, /版本检查通过/);
});

test("runtime results preserve failed and unknown states without claiming tools are ready", () => {
  const results = [
    {
      name: "python",
      origin: "external",
      status: "verified",
      reason: "仅版本检查通过",
      path: "E:/Python/python.exe",
      output: "Python 3.12.1\n<script>not executable</script>",
      checked_at: "2026-11-26T09:00:00Z",
    },
    ...["unverified", "missing", "timeout", "cancelled", "unusable", "error"].map((status) => ({
      name: status,
      origin: "external",
      status,
      reason: `Reason: ${status}`,
    })),
  ];
  const html = renderToStaticMarkup(React.createElement(RuntimeResults, { results }));
  for (const label of [
    "版本检查通过",
    "未检测",
    "未找到程序",
    "检测超时",
    "已取消",
    "程序不可用",
    "读取失败",
    "Python 3.12.1",
    "查看版本输出",
  ])
    assert.ok(html.includes(label), label);
  assert.match(html, /&lt;script&gt;/);
  assert.doesNotMatch(html, /<script>|已安装|工具已就绪/);
});
