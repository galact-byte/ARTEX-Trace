import React from "react";

import { renderToStaticMarkup } from "react-dom/server";
import ts from "typescript";

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const source = readFileSync(new URL("../components/task-progress.tsx", import.meta.url), "utf8");
const compiled = ts.transpileModule(source, {
  compilerOptions: { jsx: ts.JsxEmit.ReactJSX, module: ts.ModuleKind.CommonJS },
}).outputText;
const exports = {};
new Function("exports", "require", compiled)(exports, require);
const { TaskProgress } = exports;

function render(task, compact = true) {
  return renderToStaticMarkup(React.createElement(TaskProgress, { task, compact, pendingApprovals: 0 }));
}

test("task list shows the latest progress without detail-page takeover instructions", () => {
  const html = render({
    status: "paused",
    last_progress: { summary: "已保存结果，等待继续", ts: "2026-11-26T00:00:00Z" },
  });
  assert.match(html, /最近进展：/);
  assert.match(html, /已保存结果，等待继续/);
  assert.doesNotMatch(html, /上方|记录时间/);
});

test("task list gives an honest empty state when no execution was recorded", () => {
  assert.match(render({ status: "paused" }), /尚无执行记录/);
});

test("task details retain the reason and record timestamp", () => {
  const html = render(
    { status: "paused", last_progress: { summary: "已保存结果", ts: "2026-11-26T00:00:00Z" } },
    false,
  );
  assert.match(html, /任务已暂停/);
  assert.match(html, /记录时间/);
});
