package eval

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
)

// Summary aggregates one task and variant.
type Summary struct {
	Task      string
	Variant   string
	Attempts  int
	Passed    int
	MeanCost  float64
	MinCost   float64
	MaxCost   float64
	MeanReads float64
	Rewritten int
	Fallbacks int
}

// Summarize groups runs by task and variant.
func Summarize(results Results) []Summary {
	groups := map[[2]string][]Run{}
	for _, run := range results.Runs {
		key := [2]string{run.Task, run.Variant}
		groups[key] = append(groups[key], run)
	}
	var out []Summary
	for key, runs := range groups {
		s := Summary{Task: key[0], Variant: key[1], Attempts: len(runs), MinCost: math.Inf(1)}
		for _, run := range runs {
			if run.Passed {
				s.Passed++
			}
			s.MeanCost += run.CostUSD
			s.MeanReads += float64(run.CacheRead)
			s.MinCost = math.Min(s.MinCost, run.CostUSD)
			s.MaxCost = math.Max(s.MaxCost, run.CostUSD)
			s.Rewritten += run.Rewritten
			s.Fallbacks += run.Fallbacks
		}
		s.MeanCost /= float64(len(runs))
		s.MeanReads /= float64(len(runs))
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Task != out[j].Task {
			return out[i].Task < out[j].Task
		}
		return out[i].Variant < out[j].Variant
	})
	return out
}

// WriteMarkdown renders the paired comparison.
func WriteMarkdown(w io.Writer, results Results, mock bool) error {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	summaries := Summarize(results)
	byTask := map[string]map[string]Summary{}
	var tasks []string
	for _, s := range summaries {
		if byTask[s.Task] == nil {
			byTask[s.Task] = map[string]Summary{}
			tasks = append(tasks, s.Task)
		}
		byTask[s.Task][s.Variant] = s
	}
	p("# Paired eval")
	p("")
	if mock {
		p("**Offline dry run against the mock model API.** The mock replays scripted tool calls and")
		p("reports usage the way prompt caching would, so this checks the harness and the live")
		p("rewriting path. It says nothing about model quality; only a run against a real model does.")
	} else if results.Simulated != "" {
		p("Real %s runs against a local model (`%s`). Each variant ran %d time(s) per task, alternating.", results.Agent, results.Model, results.Attempts)
		p("The local model bills nothing, so cost is **simulated**: every request actually sent is priced")
		p("at `%s` list prices with Anthropic-style prompt caching (the prefix shared with the previous", results.Simulated)
		p("request is a cache read). Pass rates are real; dollar figures show the relative difference.")
	} else {
		p("Real model calls through %s. Each variant ran %d time(s) per task, alternating.", results.Agent, results.Attempts)
		p("Costs are the billed usage of every request, priced at list prices.")
	}
	p("")
	p("| Task | Baseline pass | TokenDefrag pass | Baseline cost | TokenDefrag cost | Change | Rewritten requests | Fallbacks |")
	p("|---|---:|---:|---:|---:|---:|---:|---:|")
	var baseTotal, tdTotal float64
	var basePass, tdPass, baseRuns, tdRuns int
	for _, task := range tasks {
		base, td := byTask[task][Baseline], byTask[task][TokenDefrag]
		change := "n/a"
		if base.MeanCost > 0 {
			change = fmt.Sprintf("%+.1f%%", 100*(td.MeanCost-base.MeanCost)/base.MeanCost)
		}
		p("| `%s` | %d/%d | %d/%d | $%.4f | $%.4f | %s | %d | %d |", task, base.Passed, base.Attempts, td.Passed, td.Attempts,
			base.MeanCost, td.MeanCost, change, td.Rewritten, td.Fallbacks)
		baseTotal += base.MeanCost * float64(base.Attempts)
		tdTotal += td.MeanCost * float64(td.Attempts)
		basePass, tdPass = basePass+base.Passed, tdPass+td.Passed
		baseRuns, tdRuns = baseRuns+base.Attempts, tdRuns+td.Attempts
	}
	if baseTotal > 0 {
		p("| **All** | **%d/%d** | **%d/%d** | **$%.4f** | **$%.4f** | **%+.1f%%** | | |", basePass, baseRuns, tdPass, tdRuns,
			baseTotal, tdTotal, 100*(tdTotal-baseTotal)/baseTotal)
	}
	p("")
	if results.Simulated == "" {
		p("Total billed during the run: $%.4f%s.", results.Spent, map[bool]string{true: " (simulated)", false: ""}[mock])
	}
	if results.Stopped != "" {
		p("**The run stopped early: %s.** The run that was refused is not scored, and the table above covers only runs that finished.", results.Stopped)
	}
	p("")
	p("Cost per run is the mean over attempts. With a handful of attempts per task, differences of a few")
	p("percent are within noise; pass rates matter as much as cost.")
	_, err := io.WriteString(w, b.String())
	return err
}
