import { expect, test } from "vitest";
import {
  changes,
  points,
  summarize,
  rate,
  type Bucket,
  type Overview,
} from "./data";
const counts = {
  observed: 10,
  rewritten: 3,
  estimated_tokens_removed: 90,
  estimated_tokens_unapplied: 22,
};
const hook = {
  outputs: 7,
  shorter: 4,
  estimated_token_reduction: 34,
  failed: 1,
};
const fixture: Bucket = {
  start: "2026-12-01T21:00:00Z",
  priced: 1,
  savings: -0.03,
  claude_proxy: counts,
  opencode: counts,
  pi: counts,
  claude_hook: {
    live: hook,
    shadow: { ...hook, estimated_token_reduction: 2000 },
  },
};
test("separates request, hook and Pi counts and potential reductions", () => {
  const s = summarize([fixture]);
  expect(s.total).toBe(304);
  expect(s.requests).toBe(20);
  expect(s.rewritten).toBe(6);
  expect(s.potential).toBe(2000);
  expect(s.savings).toBe(-0.03);
  expect(rate(0, 0)).toBe("—");
});
test("keeps gaps and UTC days across month boundaries", () => {
  const data = {
    since: "2026-11-30T00:00:00Z",
    now: "2026-12-02T13:15:00Z",
    activity: { buckets: [fixture] },
  } as Overview;
  expect(points(data, "7d").map((x) => x.total)).toEqual([0, 304, 0]);
});
test("trends exclude partial hours and undefined or negative baselines", () => {
  const data = {
    now: "2026-12-01T22:15:00Z",
    previous: [fixture],
    activity: {
      buckets: [
        fixture,
        fixture,
        { ...fixture, start: "2026-12-01T22:00:00Z" },
      ],
    },
  } as Overview;
  expect(changes(data)).toEqual([100, null, 100, 100]);
  expect(changes({ ...data, previous: null })).toEqual([
    null,
    null,
    null,
    null,
  ]);
});
