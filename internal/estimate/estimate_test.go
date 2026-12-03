package estimate

import (
	"database/sql"
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
)

func TestInferenceFailureReportedInBothScenarios(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// A valid JSON cost of the wrong type causes inference's numeric scan to fail.
	for _, query := range []string{
		`CREATE TABLE session_v2 (id TEXT, directory TEXT, time_created INTEGER, time_updated INTEGER)`,
		`INSERT INTO session_v2 VALUES ('ses', '/synthetic', 1, 1)`,
		`CREATE TABLE session_message (id TEXT, session_id TEXT, type TEXT, seq INTEGER, time_created INTEGER, data TEXT)`,
		`INSERT INTO session_message VALUES ('bad', 'ses', 'assistant', 1, 1, '{"model":{"providerID":"test","id":"test"},"cost":"invalid","tokens":{"input":1,"output":1,"cache":{"read":0,"write":0}}}')`,
	} {
		if _, err := db.Exec(query); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	report, err := Run(Options{Agent: "opencode", OpenCodeDB: path, Provider: "anthropic", Prices: testPrices(t), Rules: rules.DefaultConfig()})
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.Skipped["opencode_price_inference_failed"] != 1 || report.AllowsEdits == nil || report.AllowsEdits.Summary.Skipped["opencode_price_inference_failed"] != 1 {
		t.Fatalf("inference failure should appear in both reports: %+v", report)
	}
	if report.Summary.Skipped["unreadable_transcripts"] != 0 {
		t.Fatalf("inference errors should be reported separately from transcript reading: %+v", report.Summary.Skipped)
	}
}

func TestZeroInputLongContextEstimateJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`CREATE TABLE session_v2 (id TEXT, directory TEXT, time_created INTEGER, time_updated INTEGER)`,
		`INSERT INTO session_v2 VALUES ('ses', '/synthetic', 1, 1)`,
		`CREATE TABLE session_message (id TEXT, session_id TEXT, type TEXT, seq INTEGER, time_created INTEGER, data TEXT)`,
		`INSERT INTO session_message VALUES ('user', 'ses', 'user', 1, 1, '{"text":"hello"}')`,
		`INSERT INTO session_message VALUES ('assistant', 'ses', 'assistant', 2, 2, '{"model":{"providerID":"test","id":"synthetic"},"tokens":{"input":0,"output":1,"cache":{"read":0,"write":1000000}}}')`,
	} {
		if _, err := db.Exec(query); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	table, err := pricing.Load(strings.NewReader(`version: 1
provider: anthropic
as_of: "2026-11-26"
currency: USD
cache_write: {five_minute_multiplier: 1.25, one_hour_multiplier: 2}
models:
  synthetic:
    input: 0
    cache_write: 3
    long_context: {over: 10, input: 2, output: 0, cache_read: 0}
`))
	if err != nil {
		t.Fatal(err)
	}
	report, err := Run(Options{Agent: "opencode", OpenCodeDB: path, Provider: "anthropic", Prices: table, Rules: rules.DefaultConfig()})
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.Calls != 1 || report.Summary.Before.Cache5m != 3 {
		t.Fatalf("unexpected report: %+v", report.Summary)
	}
	if _, err := json.Marshal(report); err != nil {
		t.Fatalf("report must be JSON-serializable: %v", err)
	}
}

func testPrices(t *testing.T) *pricing.Table {
	t.Helper()
	table, err := pricing.Load(strings.NewReader(`version: 1
provider: anthropic
as_of: "2026-11-26"
currency: USD
cache_write: {five_minute_multiplier: 1.25, one_hour_multiplier: 2.0}
models:
  claude-test: {input: 3, output: 15, cache_read: 0.30}
`))
	if err != nil {
		t.Fatal(err)
	}
	return table
}

func TestCounterfactualGoldenReplay(t *testing.T) {
	base := pricing.Usage{Input: 100, Output: 200, Cache5m: 1000, CacheRead: 100000}
	plan := rules.Plan{ReplaySaved: 20000, Changes: []rules.Change{{Rule: rules.StaleReads, Tokens: 20000}}}
	got := counterfactual(base, plan, 1000)
	if got.CacheRead != 80000 || got.Cache5m != 1000 || got.Input != 100 || got.Output != 200 {
		t.Fatalf("wrong replay: %#v", got)
	}
	before, _ := testPrices(t).Price("claude-test", base)
	after, _ := testPrices(t).Price("claude-test", got)
	// 20,000 fewer cache reads x $0.30/M = $0.006.
	if math.Abs((before.Total()-after.Total())-.006) > 1e-12 {
		t.Fatalf("got saving %.12f", before.Total()-after.Total())
	}
}

func TestAutomaticCacheRebuildAndFreshTrim(t *testing.T) {
	base := pricing.Usage{Input: 1000, CacheRead: 100000, Output: 100}
	got := counterfactualFor(base, rules.Plan{HistoryEdit: true, SavedTokens: 20000}, 10000, true, false)
	if got.Input != 72000 || got.CacheRead != 9000 || got.Cache5m != 0 || got.Output != 100 {
		t.Fatalf("rebuild: %+v", got)
	}
	got = counterfactualFor(base, rules.Plan{FreshSaved: 400}, 10000, true, false)
	if got.Input != 600 || got.CacheRead != 100000 {
		t.Fatalf("fresh: %+v", got)
	}
}

func TestPremiumCacheRebuild(t *testing.T) {
	base := pricing.Usage{Input: 1000, CacheRead: 100000, Output: 100}
	plan := rules.Plan{HistoryEdit: true, SavedTokens: 20000}
	got := counterfactualFor(base, plan, 10000, true, true)
	if got.Input != 1000 || got.Cache5m != 71000 || got.CacheRead != 9000 {
		t.Fatalf("premium rebuild: %+v", got)
	}
	base.Cache5m = 300
	if got := counterfactualFor(base, rules.Plan{}, 10000, true, true); got != base {
		t.Fatalf("unchanged observed writes: %+v", got)
	}
}

func TestRuleIsolationDoesNotReusePruneFlag(t *testing.T) {
	base := pricing.Usage{Input: 100, Cache5m: 1000, CacheRead: 200000}
	plan := rules.Plan{NewPrune: true, SavedTokens: 50000, Changes: []rules.Change{{Rule: rules.OldTurns, Tokens: 50000, Created: true}}}
	full := counterfactual(base, plan, 10000)
	without := counterfactual(base, withoutPlan(plan, rules.OldTurns), 10000)
	if without != base {
		t.Fatalf("excluding prune must restore original usage: %#v", without)
	}
	if full.CacheRead != 10000 || full.Cache5m != 141000 {
		t.Fatalf("new prune not charged: %#v", full)
	}
}

func TestReplacementPruneDoesNotDoubleCountPreviousDrop(t *testing.T) {
	base := pricing.Usage{Input: 2, Cache1h: 3000, CacheRead: 257000}
	plan := rules.Plan{NewPrune: true, SavedTokens: 150000, ReplaySaved: 100000}
	got := counterfactual(base, plan, 20000)
	if got.CacheRead != 20000 || got.Cache1h != 90000 {
		t.Fatalf("current dropped span must be used exactly once: %#v", got)
	}
}

func TestReplacementPruneCountsOnlyRetainedFrozenRewrite(t *testing.T) {
	base := pricing.Usage{Input: 2, Cache1h: 3000, CacheRead: 257000}
	plan := rules.Plan{NewPrune: true, SavedTokens: 160000, ReplaySaved: 105000,
		Changes: []rules.Change{{Rule: rules.OldTurns, Tokens: 150000, Created: true}, {Rule: rules.LargeOutputs, Tokens: 10000}}}
	got := counterfactual(base, plan, 20000)
	if got.CacheRead != 20000 || got.Cache1h != 80000 {
		t.Fatalf("prune and retained rewrite overlap: %#v", got)
	}
}

func TestCounterfactualGoldenHistoryRewrite(t *testing.T) {
	base := pricing.Usage{Input: 100, Cache5m: 1000, CacheRead: 200000}
	plan := rules.Plan{HistoryEdit: true, SavedTokens: 50000, Changes: []rules.Change{{Rule: rules.StaleReads, Tokens: 50000, Created: true}}}
	got := counterfactual(base, plan, 10000)
	// Batch edit: 50k replay tokens first reduce reads,
	// then the invalidated suffix moves from reads to writes.
	if got.CacheRead != 8900 || got.Cache5m != 142100 || got.Input != 100 {
		t.Fatalf("wrong rewrite: %#v", got)
	}
	before, _ := testPrices(t).Price("claude-test", base)
	after, _ := testPrices(t).Price("claude-test", got)
	if after.Total() <= before.Total() {
		t.Fatal("test must demonstrate a paid cache rebuild")
	}
	// The immediate history saving is negative; future frozen replays can repay it.
	without := counterfactual(base, withoutPlan(plan, rules.StaleReads), 10000)
	withoutCost, _ := testPrices(t).Price("claude-test", without)
	if math.Abs((withoutCost.Total()-after.Total())+.471795) > 1e-9 {
		t.Fatalf("wrong gross effect %.12f", withoutCost.Total()-after.Total())
	}
}

func TestFreshTrimReducesCacheWrite(t *testing.T) {
	base := pricing.Usage{Cache5m: 10000, CacheRead: 50000}
	plan := rules.Plan{FreshSaved: 2000, Changes: []rules.Change{{Rule: rules.LargeOutputs, Tokens: 2000, Fresh: true, Created: true}}}
	got := counterfactual(base, plan, 1000)
	if got.CacheRead != 50000 || got.Cache5m != 8000 {
		t.Fatalf("fresh trim miscounted: %#v", got)
	}
}

func TestUnchangedCallIsIdentical(t *testing.T) {
	base := pricing.Usage{Input: 10, Cache5m: 20, Cache1h: 30, CacheRead: 40, Output: 50}
	if got := counterfactual(base, rules.Plan{}, 10); got != base {
		t.Fatalf("unchanged call differs: %#v", got)
	}
}
