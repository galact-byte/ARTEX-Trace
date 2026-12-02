import { loadSources, summarizeFindings, trafficTotal } from "./dashboard-stats.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("finding total and severities come from full-table stats, not list length", () => {
  const stats = { total: 1234, pending: 5, critical: 10, high: 20, medium: 30, low: 40 };
  const list = [{ severity: "low", verification: { tier: "verified" } }];
  const summary = summarizeFindings(stats, list);
  assert.equal(summary.total, 1234);
  assert.deepEqual(summary.bySeverity, { critical: 10, high: 20, medium: 30, low: 40 });
});

test("verification tiers are computed from the list and report the sample size", () => {
  const list = [
    { severity: "high", verification: { tier: "verified" } },
    { severity: "high", verification: { tier: "pending" } },
    { severity: "low" },
  ];
  const summary = summarizeFindings(null, list);
  assert.deepEqual(summary.tiers, { verified: 1, pending: 1, clue: 1 });
  assert.equal(summary.tierSampleSize, 3);
});

test("without stats the total is unknown instead of the list length", () => {
  const summary = summarizeFindings(null, [{ severity: "low" }]);
  assert.equal(summary.total, null);
  assert.equal(summary.bySeverity, null);
});

test("traffic total prefers the global count over the page length", () => {
  assert.equal(trafficTotal({ enabled: true, count: 9000, exchanges: new Array(50).fill({}) }), 9000);
  assert.equal(trafficTotal({ enabled: true, exchanges: [{}, {}] }), 2);
  assert.equal(trafficTotal(null), 0);
});

test("one failed source does not discard the others", async () => {
  const result = await loadSources({
    ok: () => Promise.resolve(1),
    bad: () => Promise.reject(new Error("boom")),
    thrown: () => {
      throw new Error("sync boom");
    },
  });
  assert.equal(result.values.ok, 1);
  assert.equal("bad" in result.values, false);
  assert.deepEqual(result.failed.sort(), ["bad", "thrown"]);
});

test("no failures yields an empty failed list", async () => {
  const result = await loadSources({ a: () => Promise.resolve("x") });
  assert.deepEqual(result.failed, []);
  assert.equal(result.values.a, "x");
});
