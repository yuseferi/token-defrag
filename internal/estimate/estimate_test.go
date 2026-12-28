package estimate

import (
	"database/sql"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/jsonl"
	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/transcript"
)

func TestAstraReplay(t *testing.T) {
	prices, err := pricing.LoadFile("../../prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		agent, provider, model string
		want                   float64
	}{
		{"opencode", "amazon-bedrock", "global.openai.gpt-6.3-astra", .0184},
		{"opencode", "amazon-bedrock", "us.openai.gpt-6.3-astra", .02024},
		{"codex", "codex", "gpt-6-3-astra-high", .0184},
	} {
		s := newScenario(Options{Prices: prices, Rules: rules.DefaultConfig()}, 1)
		call := transcript.Call{ID: "request", Root: "session", Provider: tc.provider, Model: tc.model, Usage: pricing.Usage{Input: 1000, Cache5m: 1000, CacheRead: 1000}, Messages: []transcript.Message{{Role: "user"}}}
		s.visit(transcript.File{ID: "session", Agent: tc.agent}, call)
		if got := s.finish(nil).Summary.Before.Total(); math.Abs(got-tc.want) > 1e-10 {
			t.Errorf("%s: got %v want %v", tc.model, got, tc.want)
		}
		_, id, _ := prices.Lookup(priceKey(prices, call))
		if cacheTTL(id, call.Usage, false) != 30*time.Minute {
			t.Errorf("short tier: %s", id)
		}
	}
	if cacheTTL("other/gpt-6.3-astra", pricing.Usage{Cache5m: 1}, false) != 5*time.Minute || cacheTTL("openai/gpt-6.3-astra", pricing.Usage{Cache1h: 1}, false) != 12*time.Hour {
		t.Fatal("incorrect provider or extended TTL")
	}
}

func TestAuxiliaryUsageCountsCostButNotCalls(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "opencode", "pi"} {
		t.Run(agent, func(t *testing.T) {
			s := newScenario(Options{Prices: testPrices(t), Rules: rules.DefaultConfig()}, 1)
			file := transcript.File{ID: "session", Agent: agent}
			call := transcript.Call{ID: "request", Root: "session", Model: "claude-test", Usage: pricing.Usage{Input: 100, Output: 10}, Messages: []transcript.Message{{Role: "user"}}}
			s.visit(file, call)
			call.ID, call.Auxiliary, call.Usage = "aux", true, pricing.Usage{Input: 50, Output: 5}
			s.visit(file, call)
			report := s.finish(nil)
			want, _ := testPrices(t).Price("claude-test", pricing.Usage{Input: 150, Output: 15})
			if report.Summary.Calls != 1 || len(report.Sessions) != 1 || report.Sessions[0].Calls != 1 || report.Agents[agent].Calls != 1 || report.SessionLength[0].Calls != 1 || math.Abs(report.Summary.Before.Total()-want.Total()) > 1e-12 || math.Abs(report.Summary.After.Total()-want.Total()) > 1e-12 {
				t.Fatalf("auxiliary usage not accounted correctly: %+v", report)
			}
		})
	}
}

func TestPiAuxiliaryRecordsInEstimate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sessions", "project", "session.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data := `{"type":"session","version":3,"cwd":"/project"}
{"type":"message","id":"u","message":{"role":"user","content":"hello"}}
{"type":"message","id":"a","parentId":"u","message":{"role":"assistant","provider":"anthropic","model":"claude-test","usage":{"input":100,"output":10}}}
{"type":"message","id":"t","parentId":"a","message":{"role":"toolResult","usage":{"input":20,"output":2}}}
{"type":"compaction","id":"c","parentId":"t","usage":{"input":30,"output":3}}
{"type":"usage","id":"v","parentId":"c","usage":{"input":40,"output":4}}
{"type":"message","id":"z","parentId":"v","message":{"role":"assistant","provider":"anthropic","model":"claude-test","usage":{"input":50,"output":5}}}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := Run(Options{Agent: "pi", PiDir: dir, Provider: "anthropic", Prices: testPrices(t), Rules: rules.DefaultConfig()})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := testPrices(t).Price("claude-test", pricing.Usage{Input: 240, Output: 24})
	for _, got := range []*Report{&report, report.AllowsEdits} {
		if got == nil || got.Summary.Calls != 2 || len(got.Sessions) != 1 || got.Sessions[0].Calls != 2 || got.Agents["pi"].Calls != 2 || got.Summary.TokenUsage == nil || got.Summary.TokenUsage.Input != 240 || got.Summary.TokenUsage.Output != 24 || math.Abs(got.Summary.Before.Total()-want.Total()) > 1e-12 || math.Abs(got.Summary.After.Total()-want.Total()) > 1e-12 {
			t.Fatalf("unexpected Pi auxiliary accounting: %+v", got)
		}
	}
}

func TestOversizedRecordsReportedForEachReader(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "pi"} {
		t.Run(agent, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "project", "session.jsonl")
			opts := Options{Agent: agent, Root: dir, CodexHome: dir, PiDir: dir, Provider: "anthropic", Prices: testPrices(t), Rules: rules.DefaultConfig(), NoInferPrices: true}
			header := ""
			valid := `{"uuid":"u","type":"user","message":{"role":"user","content":"hello"}}
{"uuid":"a","parentUuid":"u","type":"assistant","message":{"id":"m","model":"claude-test","usage":{"input_tokens":1}}}
`
			if agent == "codex" {
				path = filepath.Join(dir, "sessions", "rollout-test.jsonl")
				header = "{\"type\":\"session_meta\",\"payload\":{\"cwd\":\"/project\"}}\n"
				valid = `{"type":"turn_context","payload":{"model":"claude-test"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"hello"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":"answer"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1,"output_tokens":1}}}}
`
			} else if agent == "pi" {
				path = filepath.Join(dir, "sessions", "project", "session.jsonl")
				header = "{\"type\":\"session\",\"version\":3,\"cwd\":\"/project\"}\n"
				valid = `{"type":"message","id":"u","message":{"role":"user","content":"hello"}}
{"type":"message","id":"a","parentId":"u","message":{"role":"assistant","model":"claude-test","usage":{"input":1}}}
`
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString(header); err != nil {
				t.Fatal(err)
			}
			chunk := strings.Repeat("x", 64*1024)
			for written := 0; written < jsonl.MaxLine; written += len(chunk) {
				if _, err := f.WriteString(chunk); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.WriteString("x\n" + valid); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			report, err := Run(opts)
			if err != nil {
				t.Fatal(err)
			}
			for _, got := range []*Report{&report, report.AllowsEdits} {
				if got == nil || got.Summary.Skipped["oversized_record"] != 1 || got.Summary.Calls != 1 {
					t.Fatalf("oversized record not reported or later call lost: %+v", got)
				}
			}
		})
	}
}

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

func TestRereadsCostAnExtraRequestAndStayInContext(t *testing.T) {
	base := pricing.Usage{Input: 10, CacheRead: 50000, Cache5m: 1000, Output: 100}
	if got := withRereads(base, 0, 0); got != base {
		t.Fatalf("no rereads changed usage: %+v", got)
	}
	first := withRereads(base, 0, 4000)
	if first.Cache5m != 5000 || first.CacheRead != base.CacheRead+base.PromptTokens() || first.Output != 100+rereadOutput {
		t.Fatalf("first reread: %+v", first)
	}
	if later := withRereads(base, 4000, 0); later.CacheRead != 54000 || later.Cache5m != 1000 || later.Output != 100 {
		t.Fatalf("carried reread: %+v", later)
	}
}
