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
const { AssessmentPreparationSummary } = exports;

const preparation = {
  scope: "configuration_only",
  can_create: true,
  configuration: [],
  plan: {
    label: "Web 应用",
    target: "https://fixture.invalid",
    preparations: [],
    checks: [
      { id: "entry", title: "入口与攻击面" },
      { id: "exposure", title: "暴露面与安全配置" },
    ],
  },
};

test("each check row shows a single sequence number", () => {
  const html = renderToStaticMarkup(React.createElement(AssessmentPreparationSummary, { preparation })).replace(
    /<!-- -->/g,
    "",
  );
  assert.match(html, /入口与攻击面/);
  assert.match(html, /暴露面与安全配置/);
  assert.doesNotMatch(html, /\d+\. 入口与攻击面/);
  assert.doesNotMatch(html, /\d+\. 暴露面与安全配置/);
});
