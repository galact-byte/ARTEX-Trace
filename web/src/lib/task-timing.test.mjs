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
  const compiled = ts.transpileModule(readFileSync(filename, "utf8"), {
    fileName: filename.pathname,
    compilerOptions: { jsx: ts.JsxEmit.ReactJSX, module: ts.ModuleKind.CommonJS },
  }).outputText;
  const exports = {};
  cache.set(filename.href, exports);
  new Function("exports", "require", compiled)(exports, (specifier) => load(specifier, filename));
  return exports;
}

const { TimingDetails } = load("@/app/(main)/function/tasks/detail/_tabs/task-timing");
const fixture = {
  scope: "recorded_intervals_only",
  active_ms: 10000,
  observed_ms: 8000,
  unattributed_ms: 2000,
  unfinished: 2,
  by_kind_ms: { run: 10000, model: 6000, tool: 4000, backoff: 500, scheduler: 0 },
  cumulative_ms: { model: 12000, tool: 5000 },
};

test("timing separates overlapping wall time from cumulative calls and incomplete records", () => {
  const html = renderToStaticMarkup(React.createElement(TimingDetails, { stats: fixture }));
  assert.match(html, /去重/);
  assert.match(html, /8 秒/);
  assert.match(html, /2 秒/);
  assert.match(html, /累计模型调用 12 秒/);
  assert.match(html, /不能直接相加/);
  assert.match(html, /2 条未闭合/);
  assert.match(html, /不足 1 秒/);
  assert.match(html, /0 秒/);
});

test("no closed intervals stays unknown rather than reporting zero lifetime", () => {
  const html = renderToStaticMarkup(
    React.createElement(TimingDetails, {
      stats: {
        ...fixture,
        active_ms: 0,
        observed_ms: 0,
        unattributed_ms: 0,
        by_kind_ms: {},
        cumulative_ms: {},
      },
    }),
  );
  assert.match(html, /历史空白不代表零耗时/);
  assert.doesNotMatch(html, /0 秒/);
  assert.match(html, /未闭合/);
});

test("missing run boundary does not claim zero unattributed time", () => {
  const html = renderToStaticMarkup(
    React.createElement(TimingDetails, {
      stats: {
        ...fixture,
        by_kind_ms: { model: 6000 },
        cumulative_ms: { model: 6000 },
      },
    }),
  );
  assert.match(html, /运行区间内未归因<\/dt><dd[^>]*>未记录/);
  assert.match(html, /工具执行（去重）<\/dt><dd[^>]*>未记录/);
});

const { OverviewTab } = load("@/app/(main)/function/tasks/detail/_tabs/overview-tab");
test("task overview exposes timing without requiring a model usage record", () => {
  const html = renderToStaticMarkup(React.createElement(OverviewTab, { taskId: "17" }));
  assert.match(html, /耗时观测/);
  assert.match(html, /读取耗时记录/);
});
