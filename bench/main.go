// Command bench runs TokenDefrag's reproducible benchmark: it generates the
// synthetic transcript corpus, estimates every workload, measures estimator
// speed.
//
//	go run ./bench -out docs/benchmarks.md
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yuseferi/token-defrag/internal/estimate"
	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/synth"
)

type row struct {
	Name        string                         `json:"name"`
	Description string                         `json:"description"`
	Sessions    int                            `json:"sessions"`
	Calls       int                            `json:"calls"`
	BeforeUSD   float64                        `json:"before_usd"`
	AfterUSD    float64                        `json:"after_usd"`
	Savings     float64                        `json:"savings_percent"`
	Permissive  float64                        `json:"permissive_savings_percent"`
	Rules       map[string]estimate.RuleReport `json:"rules"`
}

type perf struct {
	Files        int     `json:"files"`
	Megabytes    float64 `json:"megabytes"`
	Calls        int     `json:"calls"`
	MedianMillis float64 `json:"median_ms"`
	CallsPerSec  float64 `json:"calls_per_second"`
	AllocMB      float64 `json:"allocated_mb_per_run"`
	CLISeconds   float64 `json:"cli_seconds,omitempty"`
	GoVersion    string  `json:"go_version"`
	Platform     string  `json:"platform"`
}

type result struct {
	Corpus string `json:"corpus,omitempty"`
	Seed   uint64 `json:"seed"`
	Rows   []row  `json:"rows"`
	Total  row    `json:"total"`
	Perf   perf   `json:"performance"`
}

func main() {
	seed := flag.Uint64("seed", 42, "corpus seed")
	out := flag.String("out", "", "write Markdown here (default stdout)")
	jsonOut := flag.String("json", "", "also write JSON results here")
	runs := flag.Int("runs", 5, "timed estimator runs")
	keep := flag.String("keep", "", "write the corpus here and keep it")
	bin := flag.String("bin", "", "optional tokendefrag binary for end-to-end CLI timing")
	prices := flag.String("prices", "prices.yaml", "price table")
	corpus := flag.String("corpus", "standard", "synthetic corpus: standard or extended")
	flag.Parse()
	if *corpus == "extended" {
		if *out == "" {
			*out = "docs/benchmarks-extended.md"
		}
		if *jsonOut == "" {
			*jsonOut = "docs/assets/benchmarks-extended.json"
		}
	}
	if err := run(*seed, *out, *jsonOut, *runs, *keep, *bin, *prices, *corpus); err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

func run(seed uint64, out, jsonOut string, runs int, keep, bin, pricePath, corpus string) error {
	var workloads []synth.Workload
	switch corpus {
	case "standard":
		workloads = synth.Workloads()
	case "extended":
		workloads = synth.ExtendedWorkloads()
	default:
		return fmt.Errorf("unknown corpus %q (want standard or extended)", corpus)
	}
	table, err := pricing.LoadFile(pricePath)
	if err != nil {
		return err
	}
	root := keep
	if root == "" {
		root, err = os.MkdirTemp("", "tokendefrag-bench-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
	}
	paths, err := synth.Generate(root, seed, workloads)
	if err != nil {
		return err
	}
	res := result{Seed: seed}
	if corpus == "extended" {
		res.Corpus = corpus
	}
	for _, workload := range workloads {
		r, err := estimateRow(filepath.Join(root, workload.Name), table)
		if err != nil {
			return err
		}
		r.Name, r.Description = workload.Name, workload.Description
		res.Rows = append(res.Rows, r)
	}
	if res.Total, err = estimateRow(root, table); err != nil {
		return err
	}
	res.Total.Name = "all workloads"
	if res.Perf, err = measure(root, paths, table, runs); err != nil {
		return err
	}
	if bin != "" {
		start := time.Now()
		if output, err := exec.Command(bin, "estimate", "--root", root, "--since", "0d", "--json").CombinedOutput(); err != nil {
			return fmt.Errorf("tokendefrag CLI: %v: %s", err, output)
		}
		res.Perf.CLISeconds = time.Since(start).Seconds()
	}
	if jsonOut != "" {
		data, _ := json.MarshalIndent(res, "", "  ")
		if err := os.WriteFile(jsonOut, append(data, '\n'), 0o644); err != nil {
			return err
		}
	}
	var w io.Writer = os.Stdout
	if out != "" {
		file, err := os.Create(out)
		if err != nil {
			return err
		}
		defer file.Close()
		w = file
	}
	return render(w, res, table.AsOf)
}

func estimateRow(root string, table *pricing.Table) (row, error) {
	report, err := estimate.Run(estimate.Options{Root: root, Provider: "anthropic", Prices: table, Rules: rules.ConfigFromEnv()})
	if err != nil {
		return row{}, err
	}
	s := report.Summary
	r := row{Sessions: s.Sessions, Calls: s.Calls, BeforeUSD: s.Before.Total(), AfterUSD: s.After.Total(),
		Savings: s.SavingsPercent, Rules: report.Rules}
	if report.AllowsEdits != nil {
		r.Permissive = report.AllowsEdits.Summary.SavingsPercent
	}
	return r, nil
}

func measure(root string, paths []string, table *pricing.Table, runs int) (perf, error) {
	p := perf{Files: len(paths), GoVersion: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH}
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil {
			p.Megabytes += float64(info.Size()) / 1e6
		}
	}
	var durations []time.Duration
	var allocated uint64
	for i := 0; i < max(1, runs); i++ {
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		report, err := estimate.Run(estimate.Options{Root: root, Provider: "anthropic", Prices: table, Rules: rules.ConfigFromEnv()})
		if err != nil {
			return p, err
		}
		durations = append(durations, time.Since(start))
		runtime.ReadMemStats(&after)
		allocated = after.TotalAlloc - before.TotalAlloc
		p.Calls = report.Summary.Calls
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	median := durations[len(durations)/2]
	p.MedianMillis = float64(median.Microseconds()) / 1000
	p.CallsPerSec = float64(p.Calls) / median.Seconds()
	p.AllocMB = float64(allocated) / 1e6
	return p, nil
}

var ruleLabels = []struct{ name, label string }{
	{rules.OldTurns, "Old-turn summary"}, {rules.LargeOutputs, "Large-output trim"},
	{rules.NoiseStrip, "Terminal noise"}, {rules.JSONMinify, "JSON minify"},
	{rules.StaleReads, "Stale reads"}, {rules.RepeatedSearches, "Repeated searches"},
	{rules.DuplicateResult, "Exact duplicates"},
	{rules.JSONTable, "JSON tables"},
	{rules.GrepPaths, "Grep paths"},
	{rules.ReadOverlap, "Overlapping reads"},
}

func render(w io.Writer, res result, pricesAsOf string) error {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	if res.Corpus == "extended" {
		p("# Extended scenarios (generated sessions, simulated prices)")
		p("")
		p("<!-- Generated by `task bench-extended` (go run ./bench -corpus extended). Do not edit by hand. -->")
	} else {
		p("# Benchmarks")
		p("")
		p("<!-- Generated by `task bench` (go run ./bench). Do not edit by hand. -->")
	}
	p("")
	p("These numbers come from a **generated, reproducible set of sessions**: %d Claude Code-style transcripts", res.Perf.Files)
	p("generated from seed `%d` by [`internal/synth`](../internal/synth/synth.go). No real prompts, code, or", res.Seed)
	p("model output are involved, so anyone can regenerate the same corpus and get the same results.")
	p("The corpus is a regression and comparison harness. Your own sessions are the real test:")
	p("run `tokendefrag estimate` on them.")
	p("")
	p("Costs are API-equivalent list prices as of %s. Savings are offline estimates with output", pricesAsOf)
	p("and agent behaviour held unchanged; they are not measured bills.")
	p("")
	p("## Savings by workload")
	p("")
	p("| Workload | What it simulates | Sessions | API calls | Cost before | Cost after | Saving |")
	p("|---|---|---:|---:|---:|---:|---:|")
	for _, r := range res.Rows {
		p("| `%s` | %s | %d | %s | %s | %s | **%.1f%%** |", r.Name, r.Description, r.Sessions, count(r.Calls), money(r.BeforeUSD), money(r.AfterUSD), r.Savings)
	}
	t := res.Total
	p("| **All** | | %d | %s | %s | %s | **%.1f%%** |", t.Sessions, count(t.Calls), money(t.BeforeUSD), money(t.AfterUSD), t.Savings)
	p("")
	p("The saving column is the conservative scenario (accounts that enforce the thinking-prefix check).")
	if math.Abs(t.Permissive-t.Savings) < 0.05 {
		p("On this corpus the history-edits-allowed scenario gives the same %.1f%% saving.", t.Permissive)
	} else {
		p("With history edits allowed, the whole corpus saves %.1f%%.", t.Permissive)
	}
	p("")
	if res.Corpus == "extended" {
		p("These additional scenarios are separate from the standard benchmark, not a representative sample")
		p("of real sessions. Savings vary with session length, tool output and cache rebuild costs.")
	} else {
		p("Short sessions are left almost untouched by design: nothing is condensed until it pays for")
		p("its own cache rebuild. The saving grows with session length and with noisy tool output.")
	}
	p("")
	p("## Where the saving comes from")
	p("")
	header := "| Rule |"
	divider := "|---|"
	for _, r := range res.Rows {
		header += " `" + r.Name + "` |"
		divider += "---:|"
	}
	p("%s All |", header)
	p("%s---:|", divider)
	for _, rule := range ruleLabels {
		line := "| " + rule.label + " |"
		for _, r := range res.Rows {
			line += " " + money(r.Rules[rule.name].NetSavings) + " |"
		}
		p("%s %s |", line, money(t.Rules[rule.name].NetSavings))
	}
	p("")
	p("Net saving per rule includes frozen replays on later calls and every one-time cache rebuild,")
	p("so each column adds up to its workload's total saving.")
	p("")
	p("## Estimator performance")
	p("")
	p("| Corpus | API calls | Median run | Throughput | Allocated per run |")
	p("|---|---:|---:|---:|---:|")
	p("| %d files, %.1f MB | %s | %.0f ms | %s calls/s | %.0f MB |", res.Perf.Files, res.Perf.Megabytes, count(res.Perf.Calls), res.Perf.MedianMillis, count(int(res.Perf.CallsPerSec)), res.Perf.AllocMB)
	p("")
	p("Measured in-process on %s with %s; timings vary by machine and run. Each run parses every", res.Perf.Platform, res.Perf.GoVersion)
	p("transcript once and replays both account scenarios.")
	if res.Perf.CLISeconds > 0 {
		p("One full CLI run, including startup, took %.2f s.", res.Perf.CLISeconds)
	}
	p("")
	p("## Reproduce")
	p("")
	p("```sh")
	if res.Corpus == "extended" {
		p("task bench-extended                               # regenerate this page")
		p("go run ./bench -corpus extended -keep /tmp/corpus # keep the corpus, then:")
	} else {
		p("task bench                      # regenerate this page")
		p("go run ./bench -keep /tmp/corpus # keep the corpus, then:")
	}
	p("tokendefrag estimate --root /tmp/corpus --since 0d")
	p("go test -bench . ./internal/estimate")
	p("```")
	_, err := io.WriteString(w, b.String())
	return err
}

func money(value float64) string { return fmt.Sprintf("$%.2f", value) }

func count(value int) string {
	text := strconv.Itoa(value)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}
