package shadow

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
)

// AgentStats aggregates one agent's ledger records.
type AgentStats struct {
	NativeRequests int              `json:"native_requests,omitempty"`
	Requests       int              `json:"requests"`
	Sessions       int              `json:"sessions"`
	Priced         int              `json:"priced_requests"`
	BeforeUSD      float64          `json:"measured_usd"`
	AfterUSD       float64          `json:"would_be_usd"`
	SavingsPct     float64          `json:"savings_percent"`
	TokensSaved    int64            `json:"approx_tokens_saved"`
	Prunes         int              `json:"old_turn_summaries"`
	HistoryEdits   int              `json:"history_edits"`
	Errors         int              `json:"errors"`
	ErrorCodes     map[string]int   `json:"error_codes,omitempty"`
	Skipped        map[string]int   `json:"skipped,omitempty"`
	PlanP50MS      float64          `json:"plan_p50_ms"`
	PlanP95MS      float64          `json:"plan_p95_ms"`
	Rules          map[string]int64 `json:"rule_tokens"`
	RecallHits     int              `json:"recall_hits"`
	RecallMisses   int              `json:"recall_misses"`

	// Live counts describe the adapter boundary: sent requests for Claude Code,
	// edits before dispatch for OpenCode, and returned edits for Pi.
	// LiveBilledUSD retains its original JSON key but represents usage priced
	// at list rates. LiveBaselineUSD estimates the cost of the originals.
	LiveRequests    int                  `json:"live_requests"`
	LiveTokensSaved int64                `json:"live_approx_tokens_saved"`
	LivePriced      int                  `json:"live_priced_requests"`
	LiveBilledUSD   float64              `json:"live_billed_usd"`
	LiveBaselineUSD float64              `json:"live_baseline_estimate_usd"`
	LiveSavingsPct  float64              `json:"live_savings_estimate_percent"`
	Rejected        int                  `json:"rejected_rewrites"`
	LiveSummaries   int                  `json:"live_new_summaries,omitempty"`
	SummaryReplays  int                  `json:"live_summary_replays,omitempty"`
	LiveUsage       *LiveUsageComparison `json:"live_usage_comparison,omitempty"`
}

// LiveUsageComparison covers only rewritten requests with both usage records.
type LiveUsageComparison struct {
	Requests int           `json:"requests"`
	Observed pricing.Usage `json:"observed"`
	Baseline pricing.Usage `json:"estimated_original"`
}

// Stats is the `tokendefrag stats` report.
type Stats struct {
	Schema       string                 `json:"schema"`
	Since        string                 `json:"since,omitempty"`
	Mode         string                 `json:"mode"`
	OpenCodeMode string                 `json:"opencode_mode"`
	Agents       map[string]*AgentStats `json:"agents"`
	ClaudeHook   *HookStats             `json:"claude_hook,omitempty"`

	// openCodeLive holds OpenCode rewrites awaiting the usage join.
	openCodeLive []Record
}

// ReadStats aggregates the ledger at path, keeping records at or after since.
func ReadStats(path string, since time.Time) (Stats, error) {
	return readStats(path, since, nil)
}

func readStats(path string, since time.Time, series *timeSeries) (Stats, error) {
	stats := Stats{Schema: "tokendefrag.stats.v1", Mode: ReadMode(), OpenCodeMode: OpenCodeMode(), Agents: map[string]*AgentStats{}}
	if filepath.Base(path) == "ledger.jsonl" {
		if err := readHooks(filepath.Dir(path), since, func(event HookEvent) {
			if stats.ClaudeHook == nil {
				stats.ClaudeHook = &HookStats{}
			}
			stats.ClaudeHook.add(event)
			if series != nil {
				series.bucket(event.Time).ClaudeHook.add(event)
			}
		}); err != nil {
			return stats, err
		}
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return stats, nil
	}
	if err != nil {
		return stats, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	sessions := map[string]map[string]bool{}
	latencies := map[string][]float64{}
	for scanner.Scan() {
		var record Record
		if json.Unmarshal(scanner.Bytes(), &record) != nil || record.Time.Before(since) || record.Agent == "" || record.Version < 0 || record.Version > 1 {
			continue
		}
		if series != nil {
			series.add(record)
		}
		agent := stats.Agents[record.Agent]
		if agent == nil {
			agent = &AgentStats{Rules: map[string]int64{}, ErrorCodes: map[string]int{}, Skipped: map[string]int{}}
			stats.Agents[record.Agent] = agent
			sessions[record.Agent] = map[string]bool{}
		}
		agent.Requests++
		if record.Native {
			agent.NativeRequests++
		}
		sessions[record.Agent][record.Session] = true
		if record.Error != "" {
			agent.Errors++
			agent.ErrorCodes[record.Error]++
		}
		for reason, count := range record.Skipped {
			agent.Skipped[reason] += count
		}
		// Keep failures in the observed count but never claim their planned
		// reductions as live savings or as a shadow opportunity.
		if record.Fallback || record.Error != "" {
			if record.Fallback {
				agent.Rejected++
			}
			latencies[record.Agent] = append(latencies[record.Agent], record.PlanMS)
			continue
		}
		switch {
		case record.Live:
			agent.LiveRequests++
			agent.LiveTokensSaved += record.Saved
			if record.Agent == "opencode" && record.Thread != "" && record.Usage == nil {
				stats.openCodeLive = append(stats.openCodeLive, record)
			}
			if record.NewPrune {
				agent.LiveSummaries++
			} else if record.Rules[rules.OldTurns] > 0 {
				agent.SummaryReplays++
			}
			if record.Usage != nil && record.Baseline != nil {
				if agent.LiveUsage == nil {
					agent.LiveUsage = &LiveUsageComparison{}
				}
				agent.LiveUsage.Requests++
				addUsage(&agent.LiveUsage.Observed, *record.Usage)
				addUsage(&agent.LiveUsage.Baseline, *record.Baseline)
			}
			if record.Priced {
				agent.LivePriced++
				agent.LiveBaselineUSD += record.BeforeUSD
				agent.LiveBilledUSD += record.AfterUSD
			}
		case record.Priced:
			agent.Priced++
			agent.BeforeUSD += record.BeforeUSD
			agent.AfterUSD += record.AfterUSD
		}
		agent.TokensSaved += record.Saved
		if record.NewPrune {
			agent.Prunes++
		}
		if record.Edit && !record.NewPrune {
			agent.HistoryEdits++
		}
		for rule, tokens := range record.Rules {
			agent.Rules[rule] += tokens
		}
		if record.Recall != nil {
			agent.RecallHits += record.Recall.Hits
			agent.RecallMisses += record.Recall.Misses
		}
		latencies[record.Agent] = append(latencies[record.Agent], record.PlanMS)
	}
	for name, agent := range stats.Agents {
		agent.Sessions = len(sessions[name])
		if agent.BeforeUSD > 0 {
			agent.SavingsPct = 100 * (agent.BeforeUSD - agent.AfterUSD) / agent.BeforeUSD
		}
		if agent.LiveBaselineUSD > 0 {
			agent.LiveSavingsPct = 100 * (agent.LiveBaselineUSD - agent.LiveBilledUSD) / agent.LiveBaselineUSD
		}
		values := latencies[name]
		sort.Float64s(values)
		if len(values) > 0 {
			agent.PlanP50MS = values[len(values)/2]
			agent.PlanP95MS = values[min(len(values)-1, len(values)*95/100)]
		}
	}
	return stats, scanner.Err()
}

func addUsage(total *pricing.Usage, usage pricing.Usage) {
	total.Input += usage.Input
	total.Output += usage.Output
	total.Cache5m += usage.Cache5m
	total.Cache1h += usage.Cache1h
	total.CacheRead += usage.CacheRead
}

// WriteText renders stats for people.
func WriteText(w io.Writer, stats Stats) error {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	p("TokenDefrag · measurements · global default: %s", stats.Mode)
	if stats.OpenCodeMode != "" && stats.OpenCodeMode != stats.Mode {
		p("OpenCode mode: %s", stats.OpenCodeMode)
	}
	if h := stats.ClaudeHook; h != nil {
		p("")
		p("Claude native hook · Bash outputs (separate from requests and pricing)")
		if n := h.Shadow.NativeFallbacks + h.Live.NativeFallbacks; n > 0 {
			p("  Native plugin: %d Bash-only observations without full request access", n)
		}
		if h.Shadow.Outputs > 0 {
			p("  Shadow: %d observed, %d could shrink · %d estimated tokens potentially removable", h.Shadow.Outputs, h.Shadow.Shorter, h.Shadow.Tokens)
		}
		if h.Live.Outputs > 0 {
			p("  Live: %d observed, %d replacements returned · %d estimated tokens removed · %d failures", h.Live.Outputs, h.Live.Shorter, h.Live.Tokens, h.Live.Failed)
		}
	}
	if len(stats.Agents) == 0 && stats.ClaudeHook == nil {
		p("")
		p("No measurements in this period. Run `tokendefrag doctor` to check your integrations.")
		_, err := io.WriteString(w, b.String())
		return err
	}
	names := make([]string, 0, len(stats.Agents))
	for name := range stats.Agents {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		a := stats.Agents[name]
		p("")
		row := func(name, value string) { p("  %-48s %14s", name, value) }
		if name == "pi" {
			p("Pi · %d sessions · %d context observations", a.Sessions, a.Requests)
			if a.LiveRequests > 0 {
				p("  Live: %d context observations returned edits before provider serialization", a.LiveRequests)
				row("Approximate tokens removed by returned edits", fmt.Sprint(a.LiveTokensSaved))
			}
			if a.Requests > a.LiveRequests {
				p("  Other observations include shadow plans and live attempts with no edits.")
			}
			row("Approximate tokens removed or removable", fmt.Sprint(a.TokensSaved))
			row("Planning time p50 / p95", fmt.Sprintf("%.1f / %.1f ms", a.PlanP50MS, a.PlanP95MS))
			if a.Errors > 0 {
				row("Planning errors (context unchanged)", fmt.Sprint(a.Errors))
			}
			writeStatsReasons(row, a)
			p("  Context observations and token savings are estimates, not confirmed dispatches or provider usage.")
			continue
		}
		p("%s · %d sessions · %d requests", label(name), a.Sessions, a.Requests)
		if a.NativeRequests > 0 {
			p("  Native full-context mode: %d completed steps", a.NativeRequests)
		}
		if a.LiveRequests > 0 {
			if name == "opencode" {
				p("  Live: %d requests condensed before dispatch", a.LiveRequests)
				if a.LiveUsage != nil {
					p("  Usage: provider-reported tokens from OpenCode's database for %d of %d rewrites.", a.LiveUsage.Requests, a.LiveRequests)
				} else {
					p("  Usage is not visible to the plugin; no live cost is reported.")
				}
			} else {
				p("  Live: %d requests sent condensed", a.LiveRequests)
			}
			row("Approximate tokens removed by live rewrites", fmt.Sprint(a.LiveTokensSaved))
			if a.LiveSummaries > 0 || a.SummaryReplays > 0 {
				row("Live summaries created / requests replaying them", fmt.Sprintf("%d / %d", a.LiveSummaries, a.SummaryReplays))
			}
			if a.LivePriced > 0 {
				p("  List-price comparison (%d priced rewrites):", a.LivePriced)
				row("Usage at list prices", money(a.LiveBilledUSD))
				row("Estimated original at list prices", money(a.LiveBaselineUSD))
				row("Estimated list-price savings", fmt.Sprintf("%s  %5.1f%%", money(a.LiveBaselineUSD-a.LiveBilledUSD), a.LiveSavingsPct))
			}
			if usage := a.LiveUsage; usage != nil {
				p("  Live prompt breakdown (%d requests; sent / estimated original):", usage.Requests)
				row("Uncached input tokens", fmt.Sprintf("%d / %d", usage.Observed.Input, usage.Baseline.Input))
				row("Cache-read tokens", fmt.Sprintf("%d / %d", usage.Observed.CacheRead, usage.Baseline.CacheRead))
				row("Cache-write tokens", fmt.Sprintf("%d / %d", usage.Observed.Cache5m+usage.Observed.Cache1h, usage.Baseline.Cache5m+usage.Baseline.Cache1h))
			}
		}
		if a.Rejected > 0 {
			row("Rejected rewrites (original sent instead)", fmt.Sprint(a.Rejected))
		}
		if a.Priced > 0 {
			p("  Unchanged: %d requests with usage priced", a.Priced)
			row("Measured cost (recorded usage, list prices)", money(a.BeforeUSD))
			row("Would have cost with TokenDefrag", money(a.AfterUSD))
			row("Would-be saving", fmt.Sprintf("%s  %5.1f%%", money(a.BeforeUSD-a.AfterUSD), a.SavingsPct))
		} else if a.LiveRequests == 0 {
			p("  No request could be priced (the usage is not visible, or the model has no known price); for dollars run `tokendefrag estimate --agent %s`.", name)
		}
		if a.Requests > a.LiveRequests {
			row("Approximate tokens removable in other requests", fmt.Sprint(a.TokensSaved-a.LiveTokensSaved))
		}
		if planned := a.Prunes - a.LiveSummaries; planned > 0 {
			row("Old-turn summaries planned in shadow", fmt.Sprint(planned))
		}
		if total := a.RecallHits + a.RecallMisses; total > 0 {
			row("Summary recall", fmt.Sprintf("%.1f%% of %d", 100*float64(a.RecallHits)/float64(total), total))
		}
		row("Planning time p50 / p95", fmt.Sprintf("%.1f / %.1f ms", a.PlanP50MS, a.PlanP95MS))
		if a.Errors > 0 {
			row("Recorded errors", fmt.Sprint(a.Errors))
		}
		writeStatsReasons(row, a)
	}
	p("")
	p("Shadow figures and original-request baselines are estimates. List prices do not show bills or subscription allowance.")
	_, err := io.WriteString(w, b.String())
	return err
}

func writeStatsReasons(row func(string, string), stats *AgentStats) {
	for _, group := range []struct {
		prefix string
		counts map[string]int
	}{{"Skipped: ", stats.Skipped}, {"Error: ", stats.ErrorCodes}} {
		codes := make([]string, 0, len(group.counts))
		for code := range group.counts {
			codes = append(codes, code)
		}
		sort.Slice(codes, func(i, j int) bool {
			if group.counts[codes[i]] == group.counts[codes[j]] {
				return codes[i] < codes[j]
			}
			return group.counts[codes[i]] > group.counts[codes[j]]
		})
		for _, code := range codes[:min(3, len(codes))] {
			label := strings.ReplaceAll(code, "_", " ")
			switch code {
			case "history_edit_before_thinking":
				label = "history protected by signed thinking"
			case "history_batch_below_break_even":
				label = "too little eligible history to rewrite"
			case "history_batch_deferred_break_even":
				label = "history cache rebuild unlikely to pay off"
			case "prune_deferred_break_even":
				label = "summary cache rebuild unlikely to pay off"
			case "live_unpriced_model":
				label = "no pricing for model"
			}
			row(group.prefix+label, fmt.Sprint(group.counts[code]))
		}
	}
}

func money(value float64) string {
	if value != 0 && value < 1 && value > -1 {
		return fmt.Sprintf("$%.4f", value)
	}
	return fmt.Sprintf("$%.2f", value)
}

func label(agent string) string {
	switch agent {
	case "claude":
		return "Claude Code"
	case "opencode":
		return "OpenCode"
	case "pi":
		return "Pi"
	}
	return agent
}
