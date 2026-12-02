// Pure helpers for the dashboard overview. Kept free of React and api imports
// so they can run under node:test.

export interface FindingStatsLike {
  total: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
}

export interface FindingLike {
  severity?: string;
  verification?: { tier?: string } | null;
}

export interface TrafficRespLike {
  count?: number;
  exchanges?: unknown[];
}

export interface FindingSummary {
  /** Full-table total; null when the stats request has not succeeded. */
  total: number | null;
  /** Full-table severity counts; null when stats are unavailable. */
  bySeverity: { critical: number; high: number; medium: number; low: number } | null;
  /** Verification tiers, computed from the loaded list only. */
  tiers: { verified: number; pending: number; clue: number };
  /** Number of findings the tier counts were computed from. */
  tierSampleSize: number;
}

// The findings list endpoint is capped, so its length is not a total. Totals and
// severities come from the full-table stats; the verification tier has no global
// aggregate, so it is derived from the list and reported with its sample size.
export function summarizeFindings(stats: FindingStatsLike | null | undefined, list: FindingLike[]): FindingSummary {
  const tiers = { verified: 0, pending: 0, clue: 0 };
  for (const f of list) {
    const tier = f.verification?.tier ?? "clue";
    if (tier === "verified") tiers.verified++;
    else if (tier === "pending") tiers.pending++;
    else tiers.clue++;
  }
  return {
    total: stats ? stats.total : null,
    bySeverity: stats ? { critical: stats.critical, high: stats.high, medium: stats.medium, low: stats.low } : null,
    tiers,
    tierSampleSize: list.length,
  };
}

// The traffic page is capped at the requested size; `count` is the global total.
export function trafficTotal(resp: TrafficRespLike | null | undefined): number {
  if (!resp) return 0;
  if (typeof resp.count === "number") return resp.count;
  return resp.exchanges?.length ?? 0;
}

export interface SourcesResult<T extends Record<string, () => Promise<unknown>>> {
  values: Partial<{ [K in keyof T]: Awaited<ReturnType<T[K]>> }>;
  failed: Array<keyof T & string>;
}

// Promise.all drops every result when one source fails. Settle each source on its
// own so successful data is kept and the failed source names can be surfaced.
export async function loadSources<T extends Record<string, () => Promise<unknown>>>(
  sources: T,
): Promise<SourcesResult<T>> {
  const names = Object.keys(sources) as Array<keyof T & string>;
  const settled = await Promise.allSettled(names.map(async (name) => sources[name]()));
  const values: Record<string, unknown> = {};
  const failed: Array<keyof T & string> = [];
  settled.forEach((result, index) => {
    if (result.status === "fulfilled") values[names[index]] = result.value;
    else failed.push(names[index]);
  });
  return { values: values as SourcesResult<T>["values"], failed };
}
