export const integrations = [
  "claude-hook",
  "opencode",
  "claude",
  "pi",
] as const;
export type ID = (typeof integrations)[number];
export const names: Record<ID, string> = {
  "claude-hook": "Claude hook",
  opencode: "OpenCode",
  claude: "Claude proxy",
  pi: "Pi",
};
export type Config = {
  mode: string;
  claude: {
    mode: string;
    disabled: boolean;
    manual: boolean;
    differentBinary: boolean;
  };
  opencode: string;
};
type Counts = {
  observed: number;
  rewritten: number;
  estimated_tokens_removed: number;
  estimated_tokens_unapplied: number;
};
type Hook = {
  outputs: number;
  shorter: number;
  estimated_token_reduction: number;
  failed: number;
};
export type Bucket = {
  start: string;
  priced: number;
  savings: number;
  rules?: Record<string, number>;
  claude_hook: { live: Hook; shadow: Hook };
  claude_proxy: Counts;
  opencode: Counts;
  pi: Counts;
};
export type Overview = {
  config: Config;
  version: string;
  since: string;
  now: string;
  activity: {
    last: Partial<Record<ID, string>>;
    buckets: Bucket[];
    recent: {
      time: string;
      integration: ID;
      outcome: string;
      tokens: number;
      ms: number;
    }[];
  };
};
export const ranges = {
  today: "Today",
  "24h": "24 hours",
  "7d": "7 days",
  "30d": "30 days",
  all: "All time",
};
export type Range = keyof typeof ranges;
export const fmt = (n: number) => n.toLocaleString("en-US");
export const stamp = (s: string) =>
  new Date(s).toLocaleString("en-US", {
    timeZone: "UTC",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
export const rate = (count: number, total: number) =>
  total ? `${((count * 100) / total).toFixed(1)}%` : "—";

export function summarize(buckets: Bucket[]) {
  const totals = {
    removed: { "claude-hook": 0, claude: 0, opencode: 0, pi: 0 },
    priced: 0,
    savings: 0,
    requests: 0,
    rewritten: 0,
    outputs: 0,
    returned: 0,
    shadow: 0,
    potential: 0,
    unapplied: 0,
    piObservations: 0,
    piEdits: 0,
    rules: {} as Record<string, number>,
  };
  for (const b of buckets) {
    totals.priced += b.priced;
    totals.savings += b.savings;
    for (const [name, n] of Object.entries(b.rules ?? {}))
      totals.rules[name] = (totals.rules[name] ?? 0) + n;
    const { live, shadow } = b.claude_hook;
    totals.outputs += live.outputs;
    totals.returned += live.shorter;
    totals.shadow += shadow.outputs;
    totals.potential += shadow.estimated_token_reduction;
    totals.removed["claude-hook"] += live.estimated_token_reduction;
    for (const id of ["claude", "opencode", "pi"] as const) {
      const c = id === "claude" ? b.claude_proxy : b[id];
      totals.removed[id] += c.estimated_tokens_removed;
      totals.unapplied += c.estimated_tokens_unapplied;
      if (id === "pi") {
        totals.piObservations += c.observed;
        totals.piEdits += c.rewritten;
      } else {
        totals.requests += c.observed;
        totals.rewritten += c.rewritten;
      }
    }
  }
  return {
    ...totals,
    total: Object.values(totals.removed).reduce((a, b) => a + b, 0),
  };
}

// Fill calendar gaps rather than plotting nonconsecutive hours as neighbours.
export function points(data: Overview, range: Range) {
  const hour = 3600000,
    day = hour * 24,
    end = Date.parse(data.now);
  const start =
    range === "all"
      ? Date.parse(data.activity.buckets[0]?.start ?? data.now)
      : Date.parse(data.since);
  const unit =
    range === "today" || range === "24h"
      ? hour
      : day * Math.max(1, Math.ceil((end - start) / (day * 31)));
  const first =
    Math.floor(start / day) * day + (unit === hour ? start % day : 0);
  const bins = Array.from(
    { length: Math.floor((end - first) / unit) + 1 },
    () => [] as Bucket[],
  );
  for (const b of data.activity.buckets)
    bins[Math.floor((Date.parse(b.start) - first) / unit)]?.push(b);
  return bins.map((bin, i) => ({
    label: stamp(new Date(first + i * unit).toISOString()),
    ...summarize(bin),
  }));
}
