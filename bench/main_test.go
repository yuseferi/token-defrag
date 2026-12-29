package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunWritesReportAndData(t *testing.T) {
	dir := t.TempDir()
	out, data := filepath.Join(dir, "report.md"), filepath.Join(dir, "report.json")
	if err := run(42, out, data, 1, "", "", "../prices.yaml", "standard"); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(out)
	if err != nil || !strings.HasPrefix(string(text), "# Benchmarks\n") {
		t.Fatalf("report: %v\n%.200s", err, text)
	}
	raw, err := os.ReadFile(data)
	if err != nil {
		t.Fatal(err)
	}
	var res result
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	calls, before := 0, 0.0
	for _, r := range res.Rows {
		calls += r.Calls
		before += r.BeforeUSD
		if !strings.Contains(string(text), "| `"+r.Name+"` |") {
			t.Errorf("no row for %s", r.Name)
		}
	}
	if calls == 0 || calls != res.Total.Calls || math.Abs(before-res.Total.BeforeUSD) > 1e-6 {
		t.Errorf("rows (%d calls, $%f) do not add up to the total (%d, $%f)", calls, before, res.Total.Calls, res.Total.BeforeUSD)
	}
}

func TestExtendedReportIsLabelled(t *testing.T) {
	var b strings.Builder
	if err := render(&b, result{Corpus: "extended", Perf: perf{Calls: 1234567, CLISeconds: 1.5}}, "2026-11-26"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Extended scenarios", "not a representative sample", "1,234,567", "took 1.50 s", "-corpus extended"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestRunRejectsBadInput(t *testing.T) {
	if err := run(42, "", "", 1, "", "", "../prices.yaml", "other"); err == nil || !strings.Contains(err.Error(), "unknown corpus") {
		t.Errorf("unknown corpus: %v", err)
	}
	if err := run(42, "", "", 1, "", "", filepath.Join(t.TempDir(), "missing.yaml"), "standard"); err == nil {
		t.Error("a missing price table was accepted")
	}
}
