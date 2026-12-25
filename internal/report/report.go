// Package report renders privacy-preserving text and JSON estimate reports.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/yuseferi/token-defrag/internal/estimate"
	"github.com/yuseferi/token-defrag/internal/rules"
)

// Options controls the text report.
type Options struct {
	// Top is the number of largest sessions to list. Zero hides the table.
	Top int
	// Verbose adds safety counters, cache-rebuild detail, and every assumption.
	Verbose bool
}

// DefaultOptions is used by Text.
func DefaultOptions() Options { return Options{Top: 8} }

// JSON writes the stable, complete machine-readable schema.
func JSON(w io.Writer, value estimate.Report) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

// Text writes a readable report with the default options.
func Text(w io.Writer, value estimate.Report) error {
	return TextWith(w, value, DefaultOptions())
}

var ruleLabels = map[string]string{
	rules.OldTurns:         "Old-turn summary",
	rules.StaleReads:       "Stale file reads",
	rules.RepeatedSearches: "Repeated searches",
	rules.DuplicateResult:  "Exact duplicates",
	rules.JSONTable:        "JSON tables",
	rules.GrepPaths:        "Grep paths",
	rules.ReadOverlap:      "Overlapping reads",
	rules.LargeOutputs:     "Large-output trim",
	rules.JSONMinify:       "JSON minify",
	rules.NoiseStrip:       "Terminal noise",
}

// TextWith writes a readable report without paths, prompts, code, or credentials.
func TextWith(w io.Writer, value estimate.Report, options Options) error {
	s := value.Summary
	total := s.Before.Total()
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	line("TokenDefrag · offline estimate · nothing left this machine")
	scope := fmt.Sprintf("%s sessions · %s API calls", count(s.Sessions), count(s.Calls))
	if value.Since != "" && value.Since != "0d" {
		scope += " · last " + value.Since
	}
	line("%s · list prices as of %s", scope, value.PricesAsOf)
	line("")

	line("%-38s %12s %7s", "Where the money went", "Cost", "Share")
	for _, row := range []struct {
		name string
		cost float64
	}{
		{"Cache reads (re-reading the context)", s.Before.CacheRead},
		{"Cache writes", s.Before.Cache5m + s.Before.Cache1h},
		{"Output", s.Before.Output},
		{"Uncached input", s.Before.Input},
	} {
		line("  %-36s %12s %6.1f%%  %s", row.name, money(row.cost), share(row.cost, total), bar(share(row.cost, total), 20))
	}
	line("  %-36s %12s", "Total", money(total))
	line("")

	line("With TokenDefrag")
	line("  %-36s %12s", "Estimated cost", money(s.After.Total()))
	line("  %-36s %12s %6.1f%%", "Estimated saving", money(s.SavingsUSD), s.SavingsPercent)
	if r := value.Recall; r.Hits+r.Misses > 0 {
		line("  %-36s %12s  of %s later references still in context",
			"Summary recall", fmt.Sprintf("%.1f%%", r.Percent), count(r.Hits+r.Misses))
	}
	line("")

	if len(value.Agents) > 1 || hasRecorded(value.Agents) {
		line("%-38s %12s %7s %8s", "By agent", "Cost", "Calls", "Saving")
		for _, name := range sortedAgents(value.Agents) {
			agent := value.Agents[name]
			line("  %-36s %12s %7s %7.1f%%", agentLabel(name), money(agent.BeforeUSD), count(agent.Calls), agent.SavingsPercent)
			if agent.RecordedCostUSD > 0 {
				line("    %-34s %12s  (priced here: %s on the same calls)", "cost recorded by the agent", money(agent.RecordedCostUSD), money(agent.RecordedPricedUSD))
			}
		}
		line("")
	}

	line("%-38s %12s %7s", "Where the saving comes from", "Net saving", "Fired")
	names := rules.Names()
	sort.SliceStable(names, func(i, j int) bool { return value.Rules[names[i]].NetSavings > value.Rules[names[j]].NetSavings })
	for _, name := range names {
		rule := value.Rules[name]
		label := ruleLabels[name]
		if label == "" {
			label = name
		}
		line("  %-36s %12s %7s", label, money(rule.NetSavings), count(rule.Firings))
	}
	line("  Net savings include frozen replays on later calls and every one-time cache rebuild.")
	line("")

	if len(value.SessionLength) > 0 {
		line("%-38s %12s %7s %8s", "Saving grows with session length", "Sessions", "Spend", "Saving")
		for _, bucket := range value.SessionLength {
			line("  %-36s %12s %6.1f%% %7.1f%%", bucket.Label, count(bucket.Sessions), bucket.SpendShare, bucket.SavingsPercent)
		}
		line("")
	}

	if options.Top > 0 && len(value.Sessions) > 0 {
		line("Largest sessions (pseudonymous IDs)")
		line("  %-12s  %-12s %7s %12s %12s %8s", "Session", "Project", "Calls", "Before", "After", "Saving")
		for _, session := range value.Sessions[:min(options.Top, len(value.Sessions))] {
			line("  %-12s  %-12s %7s %12s %12s %7.1f%%", session.ID, session.Project, count(session.Calls), money(session.Before.Total()), money(session.After.Total()), session.SavingsPercent)
		}
		line("")
	}

	if value.AllowsEdits != nil {
		a := value.AllowsEdits.Summary
		line("Account scenarios: thinking-prefix enforced %.1f%% · history edits allowed %.1f%%", s.SavingsPercent, a.SavingsPercent)
	}
	line("%s of %s sessions affected · %s condensations · %s old-turn summaries · %s duplicate responses skipped",
		count(s.SessionsAffected), count(s.Sessions), count(s.Condensations), count(s.Prunes), count(s.DuplicateCalls))
	if len(value.InferredPrices) > 0 {
		calls := 0
		for _, price := range value.InferredPrices {
			calls += price.Calls
		}
		line("%d models priced from agents' recorded costs (%s calls); --verbose lists them.", len(value.InferredPrices), count(calls))
	}
	if s.UnpricedCalls > 0 {
		line("%s calls use a model with no pinned price; they are excluded from dollar totals, not treated as free.", count(s.UnpricedCalls))
	}

	if options.Verbose {
		line("")
		line("Detail")
		line("  %-46s %12s", "Calls that rewrote cached history", count(s.HistoryRewriteCalls))
		line("  %-46s %12s", "Immediate cache-rebuild effect on those calls", money(s.CacheRewriteOverheadUSD))
		for _, name := range rules.Names() {
			rule := value.Rules[name]
			line("  %-46s %12s", "Gross effect at first firing: "+ruleLabels[name], money(rule.AvoidedCost))
		}
		if len(value.InferredPrices) > 0 {
			line("")
			line("Prices inferred from recorded costs (USD per million tokens)")
			line("  %-44s %7s %7s %7s %7s %6s", "Model", "Input", "Output", "Read", "Write", "Fit")
			for _, price := range value.InferredPrices {
				write := 0.0
				if price.Price.CacheWrite != nil {
					write = *price.Price.CacheWrite
				}
				line("  %-44s %7.3f %7.3f %7.3f %7.3f %5.1f%%", clipText(price.Provider+"/"+price.Model, 44), price.Price.Input, price.Price.Output, price.Price.CacheRead, write, 100*price.FitError)
			}
		}
		if len(s.Skipped) > 0 {
			line("")
			line("Safety and parsing counters")
			keys := make([]string, 0, len(s.Skipped))
			for key := range s.Skipped {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				line("  %-46s %12s", key, count(s.Skipped[key]))
			}
		}
		line("")
		line("Assumptions and limits")
		for _, assumption := range value.Assumptions {
			line("  - %s", wrap(assumption, 92))
		}
	}
	line("")
	line("API-equivalent list prices, not an invoice. Output and agent behavior are held unchanged;")
	line("only a paired eval can prove equal quality. Method and limits: --verbose or docs/estimate-method.md")
	_, err := io.WriteString(w, b.String())
	return err
}

func clipText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit-1] + "…"
}

func hasRecorded(agents map[string]estimate.AgentSummary) bool {
	for _, agent := range agents {
		if agent.RecordedCostUSD > 0 {
			return true
		}
	}
	return false
}

func sortedAgents(agents map[string]estimate.AgentSummary) []string {
	names := make([]string, 0, len(agents))
	for name := range agents {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func agentLabel(name string) string {
	switch name {
	case "claude":
		return "Claude Code"
	case "opencode":
		return "OpenCode"
	case "codex":
		return "Codex CLI"
	case "pi":
		return "Pi"
	}
	return name
}

func money(value float64) string {
	sign := ""
	if value < 0 {
		sign, value = "-", -value
	}
	cents := int64(value*100 + 0.5)
	return fmt.Sprintf("%s$%s.%02d", sign, count(int(cents/100)), cents%100)
}

func count(value int) string {
	text := fmt.Sprint(value)
	if value < 0 {
		return "-" + count(-value)
	}
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

func bar(percent float64, width int) string {
	filled := int(percent/100*float64(width) + 0.5)
	filled = max(0, min(width, filled))
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func share(part, total float64) float64 {
	if total == 0 {
		return 0
	}
	return 100 * part / total
}

func wrap(text string, width int) string {
	words := strings.Fields(text)
	var lines []string
	current := ""
	for _, word := range words {
		if current != "" && len(current)+1+len(word) > width {
			lines = append(lines, current)
			current = ""
		}
		if current == "" {
			current = word
		} else {
			current += " " + word
		}
	}
	if current != "" {
		lines = append(lines, current)
	}
	return strings.Join(lines, "\n    ")
}
