import { selectAssessmentKind } from "./task-assessment.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("re-selecting the current kind keeps the draft untouched", () => {
  const draft = { kind: "web", target: "https://fixture.invalid", options: { mode: "workflow", paths: ["/a"] } };
  assert.equal(selectAssessmentKind(draft, "web"), draft);
  assert.equal(selectAssessmentKind(undefined, "custom"), undefined);
});

test("switching kind builds fresh defaults for the new kind", () => {
  const draft = { kind: "web", target: "https://fixture.invalid" };
  assert.deepEqual(selectAssessmentKind(draft, "android"), { kind: "android", target: "", options: { mode: "emulator" } });
  assert.equal(selectAssessmentKind(draft, "custom"), undefined);
  assert.deepEqual(selectAssessmentKind(undefined, "miniapp"), {
    kind: "miniapp",
    target: "",
    options: { mode: "desktop", capture_seconds: 60, domains: [], capture_consent: false },
  });
});
