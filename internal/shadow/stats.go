package shadow

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// AgentStats aggregates one agent's ledger records.
type AgentStats struct {
	Requests     int              `json:"requests"`
	Sessions     int              `json:"sessions"`
	Priced       int              `json:"priced_requests"`
	BeforeUSD    float64          `json:"measured_usd"`
	AfterUSD     float64          `json:"would_be_usd"`
	SavingsPct   float64          `json:"savings_percent"`
	TokensSaved  int64            `json:"approx_tokens_saved"`
	Prunes       int              `json:"old_turn_summaries"`
	HistoryEdits int              `json:"history_edits"`
	Errors       int              `json:"errors"`
	PlanP50MS    float64          `json:"plan_p50_ms"`
	PlanP95MS    float64          `json:"plan_p95_ms"`
	Rules        map[string]int64 `json:"rule_tokens"`
	RecallHits   int              `json:"recall_hits"`
	RecallMisses int              `json:"recall_misses"`

	// Live requests were actually sent condensed. LiveBilledUSD is what they
	// cost, from the usage the provider reported; LiveBaselineUSD estimates
	// what the original requests would have cost.
	LiveRequests    int     `json:"live_requests"`
	LiveTokensSaved int64   `json:"live_approx_tokens_saved"`
	LivePriced      int     `json:"live_priced_requests"`
	LiveBilledUSD   float64 `json:"live_billed_usd"`
	LiveBaselineUSD float64 `json:"live_baseline_estimate_usd"`
	LiveSavingsPct  float64 `json:"live_savings_estimate_percent"`
	Rejected        int     `json:"rejected_rewrites"`
}

// Stats is the `tokendefrag stats` report.
type Stats struct {
	Schema string                 `json:"schema"`
	Since  string                 `json:"since,omitempty"`
	Mode   string                 `json:"mode"`
	Agents map[string]*AgentStats `json:"agents"`
}

// ReadStats aggregates the ledger at path, keeping records at or after since.
func ReadStats(path string, since time.Time) (Stats, error) {
	stats := Stats{Schema: "tokendefrag.stats.v1", Mode: ReadMode(), Agents: map[string]*AgentStats{}}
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
		if json.Unmarshal(scanner.Bytes(), &record) != nil || record.Time.Before(since) {
			continue
		}
		agent := stats.Agents[record.Agent]
		if agent == nil {
			agent = &AgentStats{Rules: map[string]int64{}}
			stats.Agents[record.Agent] = agent
			sessions[record.Agent] = map[string]bool{}
		}
		agent.Requests++
		sessions[record.Agent][record.Session] = true
		if record.Error != "" {
			agent.Errors++
		}
		switch {
		case record.Live:
			agent.LiveRequests++
			agent.LiveTokensSaved += record.Saved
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
		if record.Fallback {
			agent.Rejected++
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

// WriteText renders stats for people.
func WriteText(w io.Writer, stats Stats) error {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	p("TokenDefrag · measurements · mode: %s", stats.Mode)
	if len(stats.Agents) == 0 {
		p("")
		p("No shadow measurements yet. Start a session with `tokendefrag claude`, or install the")
		p("OpenCode plugin with `tokendefrag opencode install`. Requests are forwarded unchanged.")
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
		if name == "pi" {
			p("Pi · %d sessions · %d context observations", a.Sessions, a.Requests)
			row := func(name, value string) { p("  %-48s %14s", name, value) }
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
			p("  Context observations and token savings are estimates, not confirmed dispatches or provider usage.")
			continue
		}
		p("%s · %d sessions · %d requests", label(name), a.Sessions, a.Requests)
		row := func(name, value string) { p("  %-48s %14s", name, value) }
		if a.LiveRequests > 0 {
			if name == "opencode" {
				p("  Live: %d requests condensed before dispatch", a.LiveRequests)
				row("Approximate tokens removed by live rewrites", fmt.Sprint(a.LiveTokensSaved))
				p("  Usage is not visible to the plugin; no live cost is reported.")
			} else {
				p("  Live: %d requests sent condensed", a.LiveRequests)
			}
			if a.LivePriced > 0 {
				row("Billed (provider-reported usage, list prices)", money(a.LiveBilledUSD))
				row("Estimated without TokenDefrag (modelled)", money(a.LiveBaselineUSD))
				row("Estimated saving", fmt.Sprintf("%s  %5.1f%%", money(a.LiveBaselineUSD-a.LiveBilledUSD), a.LiveSavingsPct))
			}
			if a.Rejected > 0 {
				row("Rejected rewrites (original sent instead)", fmt.Sprint(a.Rejected))
			}
		}
		if a.Priced > 0 {
			p("  Shadow: %d requests measured, sent unchanged", a.Priced)
			row("Measured cost (recorded usage, list prices)", money(a.BeforeUSD))
			row("Would have cost with TokenDefrag", money(a.AfterUSD))
			row("Would-be saving", fmt.Sprintf("%s  %5.1f%%", money(a.BeforeUSD-a.AfterUSD), a.SavingsPct))
		} else if a.LiveRequests == 0 {
			p("  No request could be priced (the usage is not visible, or the model has no known price); for dollars run `tokendefrag estimate --agent %s`.", name)
		}
		if name != "opencode" || a.LiveRequests == 0 {
			row("Approximate tokens removed or removable", fmt.Sprint(a.TokensSaved))
		}
		row("Old-turn summaries", fmt.Sprint(a.Prunes))
		if total := a.RecallHits + a.RecallMisses; total > 0 {
			row("Summary recall", fmt.Sprintf("%.1f%% of %d", 100*float64(a.RecallHits)/float64(total), total))
		}
		row("Planning time p50 / p95", fmt.Sprintf("%.1f / %.1f ms", a.PlanP50MS, a.PlanP95MS))
		if a.Errors > 0 {
			row("Shadow errors (requests still went out unchanged)", fmt.Sprint(a.Errors))
		}
	}
	p("")
	p("Shadow figures are estimates; live costs, when available, use provider usage with an estimated baseline.")
	_, err := io.WriteString(w, b.String())
	return err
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
