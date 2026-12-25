package estimate

import (
	"math"
	"testing"

	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/synth"
)

// TestBenchmarkCorpusInvariants guards the published benchmark's shape: short
// sessions stay almost untouched, long ones save, per-rule net savings add up
// to the total, and the permissive scenario never loses money on this corpus.
func TestBenchmarkCorpusInvariants(t *testing.T) {
	if testing.Short() {
		t.Skip("generates the benchmark corpus")
	}
	root := t.TempDir()
	if _, err := synth.Generate(root, 42, synth.Workloads()); err != nil {
		t.Fatal(err)
	}
	prices := testPricesForFixture(t)
	byName := map[string]Report{}
	for _, workload := range synth.Workloads() {
		report, err := Run(Options{Root: root + "/" + workload.Name, Provider: "anthropic", Prices: prices, Rules: rules.DefaultConfig()})
		if err != nil {
			t.Fatal(err)
		}
		byName[workload.Name] = report
		var sum float64
		for _, rule := range report.Rules {
			sum += rule.NetSavings
		}
		if math.Abs(sum-report.Summary.SavingsUSD) > 1e-6 {
			t.Fatalf("%s: rule net savings %.6f != total %.6f", workload.Name, sum, report.Summary.SavingsUSD)
		}
		if report.AllowsEdits.Summary.SavingsUSD < 0 {
			t.Fatalf("%s: permissive scenario loses money", workload.Name)
		}
	}
	if got := byName["quick-fix"].Summary.SavingsPercent; got > 5 {
		t.Fatalf("short sessions should be left mostly alone, saved %.1f%%", got)
	}
	if got := byName["marathon"].Summary.SavingsPercent; got < 30 {
		t.Fatalf("long sessions should save substantially, saved %.1f%%", got)
	}
	if dup := byName["feature"].Rules[rules.DuplicateResult]; dup.Firings == 0 || dup.NetSavings <= 0 {
		t.Fatalf("feature workload should save on exact duplicates: %+v", dup)
	}
	if byName["marathon"].Summary.Prunes == 0 || byName["api-research"].Rules[rules.JSONMinify].Firings == 0 || byName["debugging"].Rules[rules.NoiseStrip].Firings == 0 {
		t.Fatal("benchmark workloads no longer exercise their rules")
	}
}
