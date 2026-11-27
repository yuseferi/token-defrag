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
