// Command bench runs TokenDefrag's reproducible benchmark: it generates the
// synthetic transcript corpus, estimates every workload, measures estimator
// speed, and optionally compares with a Lightfoot installation.
//
//	go run ./bench -out docs/benchmarks.md
//	go run ./bench -out docs/benchmarks.md -lightfoot "$(command -v lightfoot)" -bin bin/tokendefrag
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	Lightfoot   *external                      `json:"lightfoot,omitempty"`
}

type external struct {
	BeforeUSD float64 `json:"before_usd"`
	Savings   float64 `json:"savings_percent"`
	Seconds   float64 `json:"seconds"`
}

type perf struct {
	Files        int     `json:"files"`
	Megabytes    float64 `json:"megabytes"`
	Calls        int     `json:"calls"`
	MedianMillis float64 `json:"median_ms"`
	CallsPerSec  float64 `json:"calls_per_second"`
	AllocMB      float64 `json:"allocated_mb_per_run"`
	CLISeconds   float64 `json:"cli_seconds,omitempty"`
	LightfootSec float64 `json:"lightfoot_seconds,omitempty"`
	GoVersion    string  `json:"go_version"`
	Platform     string  `json:"platform"`
}

type result struct {
	Seed  uint64 `json:"seed"`
	Rows  []row  `json:"rows"`
	Total row    `json:"total"`
	Perf  perf   `json:"performance"`
}

func main() {
	seed := flag.Uint64("seed", 42, "corpus seed")
	out := flag.String("out", "", "write Markdown here (default stdout)")
	jsonOut := flag.String("json", "", "also write JSON results here")
	runs := flag.Int("runs", 5, "timed estimator runs")
	keep := flag.String("keep", "", "write the corpus here and keep it")
	lightfoot := flag.String("lightfoot", "", "optional lightfoot executable for a head-to-head run")
	bin := flag.String("bin", "", "optional tokendefrag binary, timed as a CLI next to lightfoot")
	prices := flag.String("prices", "prices.yaml", "price table")
	flag.Parse()
	if err := run(*seed, *out, *jsonOut, *runs, *keep, *lightfoot, *bin, *prices); err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

func run(seed uint64, out, jsonOut string, runs int, keep, lightfoot, bin, pricePath string) error {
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
	workloads := synth.Workloads()
	paths, err := synth.Generate(root, seed, workloads)
	if err != nil {
		return err
	}
	res := result{Seed: seed}
	for _, workload := range workloads {
		r, err := estimateRow(filepath.Join(root, workload.Name), table)
		if err != nil {
			return err
		}
		r.Name, r.Description = workload.Name, workload.Description
		if lightfoot != "" {
			if r.Lightfoot, err = runLightfoot(lightfoot, filepath.Join(root, workload.Name)); err != nil {
				return err
			}
		}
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
	if lightfoot != "" {
		lf, err := runLightfoot(lightfoot, root)
		if err != nil {
			return err
		}
		res.Total.Lightfoot = lf
		res.Perf.LightfootSec = lf.Seconds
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
	report, err := estimate.Run(estimate.Options{Root: root, Provider: "anthropic", Prices: table, Rules: rules.DefaultConfig()})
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
		report, err := estimate.Run(estimate.Options{Root: root, Provider: "anthropic", Prices: table, Rules: rules.DefaultConfig()})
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

var (
	lightfootTotal    = regexp.MustCompile(`(?m)^\s*total\s+\$\s*([0-9,.]+)`)
	lightfootEnforced = regexp.MustCompile(`(?m)^Account enforces the thinking-prefix check\s+\$\s*[0-9,.]+\s+(-?[0-9.]+)%`)
)

func runLightfoot(executable, root string) (*external, error) {
	start := time.Now()
	command := exec.Command(executable, "estimate", "--path", root, "--days", "100000")
	command.Dir = os.TempDir()
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("lightfoot: %v", err)
	}
	seconds := time.Since(start).Seconds()
	total := lightfootTotal.FindStringSubmatch(output.String())
	saving := lightfootEnforced.FindStringSubmatch(output.String())
	if total == nil || saving == nil {
		return nil, fmt.Errorf("could not parse lightfoot output")
	}
	before, _ := strconv.ParseFloat(strings.ReplaceAll(total[1], ",", ""), 64)
	percent, _ := strconv.ParseFloat(saving[1], 64)
	return &external{BeforeUSD: before, Savings: percent, Seconds: seconds}, nil
}

var ruleLabels = []struct{ name, label string }{
	{rules.OldTurns, "Old-turn summary"}, {rules.LargeOutputs, "Large-output trim"},
	{rules.NoiseStrip, "Terminal noise"}, {rules.JSONMinify, "JSON minify"},
	{rules.StaleReads, "Stale reads"}, {rules.RepeatedSearches, "Repeated searches"},
}

func render(w io.Writer, res result, pricesAsOf string) error {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	p("# Benchmarks")
	p("")
	p("<!-- Generated by `make bench` (go run ./bench). Do not edit by hand. -->")
	p("")
	p("These numbers come from a **synthetic, reproducible corpus**: %d Claude Code-style transcripts", res.Perf.Files)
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
	p("With history edits allowed, the whole corpus saves %.1f%%.", t.Permissive)
	p("")
	p("Short sessions are left almost untouched by design: nothing is condensed until it pays for")
	p("its own cache rebuild. The saving grows with session length and with noisy tool output.")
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
	if t.Lightfoot != nil {
		p("## Compared with Lightfoot")
		p("")
		p("The same corpus replayed by [Lightfoot](https://github.com/miska-voutilainen/lightfoot)'s")
		p("offline estimator (conservative scenario). Lightfoot uses its own pinned price table, so")
		p("baselines can differ slightly; compare the percentages.")
		p("")
		p("| Workload | TokenDefrag saving | Lightfoot saving |")
		p("|---|---:|---:|")
		for _, r := range res.Rows {
			if r.Lightfoot != nil {
				p("| `%s` | %.1f%% | %.1f%% |", r.Name, r.Savings, r.Lightfoot.Savings)
			}
		}
		p("| **All** | **%.1f%%** | **%.1f%%** |", t.Savings, t.Lightfoot.Savings)
		p("")
		if res.Perf.CLISeconds > 0 {
			p("Full-corpus run time: TokenDefrag **%.2f s**, Lightfoot **%.2f s** (%.0fx).", res.Perf.CLISeconds, t.Lightfoot.Seconds, t.Lightfoot.Seconds/res.Perf.CLISeconds)
		} else {
			p("Full-corpus run time: Lightfoot %.2f s.", t.Lightfoot.Seconds)
		}
		p("")
		p("Where Lightfoot saves more, it is trading fidelity for tokens: it decides whether to trim")
		p("an output before collapsing repeated lines, so more outputs lose their middle. TokenDefrag")
		p("collapses repeats and minifies JSON first and only trims what is still large, so more tool")
		p("output reaches the model complete.")
		p("Times are wall-clock for one full CLI run, including process start-up.")
		p("")
	}
	p("## Estimator performance")
	p("")
	p("| Corpus | API calls | Median run | Throughput | Allocated per run |")
	p("|---|---:|---:|---:|---:|")
	p("| %d files, %.1f MB | %s | %.0f ms | %s calls/s | %.0f MB |", res.Perf.Files, res.Perf.Megabytes, count(res.Perf.Calls), res.Perf.MedianMillis, count(int(res.Perf.CallsPerSec)), res.Perf.AllocMB)
	p("")
	p("Measured in-process on %s with %s. Each run parses every transcript once and replays both", res.Perf.Platform, res.Perf.GoVersion)
	p("account scenarios.")
	p("")
	p("## Reproduce")
	p("")
	p("```sh")
	p("make bench                      # regenerate this page")
	p("go run ./bench -keep /tmp/corpus # keep the corpus, then:")
	p("tokendefrag estimate --root /tmp/corpus --since 0d")
	p("go test -bench . ./internal/estimate")
	p("```")
	p("")
	p("For the comparison table, install Lightfoot and run")
	p("`make build && go run ./bench -out docs/benchmarks.md -bin bin/tokendefrag -lightfoot \"$(command -v lightfoot)\"`.")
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
