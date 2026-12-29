package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/estimate"
	"github.com/yuseferi/token-defrag/internal/pricing"
)

func TestReportContainsNoPrivateContent(t *testing.T) {
	value := estimate.Report{Schema: "tokendefrag.estimate.v1", PricesAsOf: "2026-11-26",
		Summary:  estimate.Summary{Files: 1, Sessions: 1, Calls: 1, Before: pricing.Costs{CacheRead: 10}, After: pricing.Costs{CacheRead: 8}},
		Sessions: []estimate.SessionReport{{ID: "abc123", Project: "def456", Before: pricing.Costs{CacheRead: 10}, After: pricing.Costs{CacheRead: 8}}}, Assumptions: []string{"counts only"}}
	var text, machine bytes.Buffer
	if err := Text(&text, value); err != nil {
		t.Fatal(err)
	}
	if err := JSON(&machine, value); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private prompt", "source code", "sk-secret", "/Users/private", "secret-project"} {
		if strings.Contains(text.String()+machine.String(), secret) {
			t.Fatalf("report leaked %q", secret)
		}
	}
	if !strings.Contains(text.String(), "$10.00") || !strings.Contains(machine.String(), `"schema"`) {
		t.Fatal("expected report fields missing")
	}
}

func TestMoneyAndCountFormatting(t *testing.T) {
	for value, want := range map[float64]string{0: "$0.00", 1234.567: "$1,234.57", -0.5: "-$0.50", 1e6: "$1,000,000.00"} {
		if got := money(value); got != want {
			t.Fatalf("money(%v) = %q, want %q", value, got, want)
		}
	}
	if count(1234567) != "1,234,567" || count(12) != "12" {
		t.Fatal("count formatting")
	}
}

func TestVerboseAddsAssumptionsAndCounters(t *testing.T) {
	value := estimate.Report{PricesAsOf: "2026-11-26", Assumptions: []string{"assumption text"},
		Summary: estimate.Summary{Skipped: map[string]int{"history_batch_deferred_break_even": 2}}}
	var short, long bytes.Buffer
	if err := TextWith(&short, value, Options{}); err != nil {
		t.Fatal(err)
	}
	if err := TextWith(&long, value, Options{Verbose: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(short.String(), "assumption text") || !strings.Contains(long.String(), "assumption text") ||
		!strings.Contains(long.String(), "history_batch_deferred_break_even") {
		t.Fatal("verbose sections misplaced")
	}
}

func TestAgentsScenariosAndInferredPrices(t *testing.T) {
	write := 1.25
	value := estimate.Report{
		Since:   "30d",
		Summary: estimate.Summary{SavingsPercent: 12.5, UnpricedCalls: 1200},
		Agents: map[string]estimate.AgentSummary{
			"opencode": {Calls: 3, BeforeUSD: 4, RecordedCostUSD: 3.5, RecordedPricedUSD: 3.75},
			"claude":   {Calls: 2, BeforeUSD: 9}, "codex": {}, "pi": {}, "other": {},
		},
		Recall:        estimate.Recall{Hits: 3, Misses: 1, Percent: 75},
		SessionLength: []estimate.LengthBucket{{Label: "200+ calls", Sessions: 2, SpendShare: 60, SavingsPercent: 20}},
		AllowsEdits:   &estimate.Report{Summary: estimate.Summary{SavingsPercent: 18}},
		InferredPrices: []estimate.InferredPrice{
			{Provider: "gateway", Model: strings.Repeat("m", 60), Calls: 7, Price: pricing.Model{Input: 1, CacheWrite: &write}},
			{Provider: "gateway", Model: "short", Calls: 5},
		},
	}
	var short, long bytes.Buffer
	if err := Text(&short, value); err != nil {
		t.Fatal(err)
	}
	if err := TextWith(&long, value, Options{Verbose: true}); err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, label := range []string{"  Claude Code ", "  Codex CLI ", "  OpenCode ", "cost recorded by the agent", "  other ", "  Pi "} {
		at := strings.Index(short.String(), label)
		if at <= last {
			t.Errorf("%q is missing or out of order", label)
		}
		last = at
	}
	for _, want := range []string{"last 30d", "$3.50", "priced here: $3.75", "75.0%", "200+ calls", "enforced 12.5% · history edits allowed 18.0%",
		"2 models priced from agents' recorded costs (12 calls)", "1,200 calls use a model with no pinned price"} {
		if !strings.Contains(short.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(short.String(), "gateway/") || !strings.Contains(long.String(), "gateway/short") {
		t.Error("inferred prices belong only in the verbose report")
	}
	if strings.Contains(long.String(), strings.Repeat("m", 60)) || !strings.Contains(long.String(), "m… ") || !strings.Contains(long.String(), "1.250") {
		t.Error("a long model name must be shortened and keep its prices")
	}
}
