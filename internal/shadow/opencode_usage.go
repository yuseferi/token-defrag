package shadow

import (
	"sort"
	"time"

	"github.com/yuseferi/token-defrag/internal/opencode"
	"github.com/yuseferi/token-defrag/internal/pricing"
)

// A call is matched to the latest rewrite of the same model planned in its
// session from shortly before the call was recorded until just after: the
// plugin plans inside the context hook, and OpenCode creates the call's
// message as the request goes out. On real sessions the call was recorded
// between 0.7 s before and 12 ms after the plan started.
const (
	matchEarly = time.Second
	matchLate  = 2 * time.Second
	// anchorLookback loads earlier calls so the first matched call of the
	// window knows whether its prompt was warm in the cache.
	anchorLookback = time.Hour
)

// OpenCodeRewrites counts the OpenCode rewrites AttachOpenCodeUsage can
// try to join; zero means the database need not be read.
func (s Stats) OpenCodeRewrites() int { return len(s.openCodeLive) }

// AttachOpenCodeUsage joins OpenCode rewrites to the usage OpenCode stored
// for the same calls in its database, read-only. Matched rewrites gain the
// provider-reported usage, an estimated original built the same way as for
// the Claude Code proxy, and list prices when the model is priced. Records
// written before the ledger kept the session pseudonym cannot be matched.
func AttachOpenCodeUsage(stats *Stats, db string, prices *pricing.Table) error {
	agent := stats.Agents[opencode.Agent]
	if agent == nil || len(stats.openCodeLive) == 0 {
		return nil
	}
	byThread := map[string][]Record{}
	keys := map[string]bool{}
	earliest := stats.openCodeLive[0].Time
	for _, record := range stats.openCodeLive {
		byThread[record.Thread] = append(byThread[record.Thread], record)
		keys[record.Thread] = true
		if record.Time.Before(earliest) {
			earliest = record.Time
		}
	}
	steps, err := opencode.Steps(db, earliest.Add(-anchorLookback), keys)
	if err != nil {
		return err
	}
	for thread, records := range byThread {
		sort.SliceStable(records, func(i, j int) bool { return records[i].Time.Before(records[j].Time) })
		joinThread(agent, records, steps[thread], prices)
	}
	if agent.LiveBaselineUSD > 0 {
		agent.LiveSavingsPct = 100 * (agent.LiveBaselineUSD - agent.LiveBilledUSD) / agent.LiveBaselineUSD
	}
	return nil
}

// joinThread walks one session's calls in order, replaying the engine's
// baseline state: the previous call's original prompt, time, and model. A
// compaction starts a new conversation, as the engine's key changes with the
// first message.
func joinThread(agent *AgentStats, records []Record, steps []opencode.Step, prices *pricing.Table) {
	var lastAt time.Time
	var lastModel string
	var lastOriginal int64
	next := 0
	for _, step := range steps {
		if step.Reset {
			lastAt, lastModel, lastOriginal = time.Time{}, "", 0
			continue
		}
		// Plans too old for this call never reached a recorded call.
		for next < len(records) && step.At.Sub(records[next].Time) > matchLate {
			next++
		}
		// Of several plans before this call, the latest is the one sent;
		// earlier ones belong to aborted or failed requests.
		for next+1 < len(records) && records[next+1].Time.Sub(step.At) <= matchEarly {
			next++
		}
		var matched *Record
		if next < len(records) && records[next].Time.Sub(step.At) <= matchEarly && records[next].Model == step.Model {
			matched = &records[next]
			next++
		}
		original := step.Usage.PromptTokens()
		if matched != nil {
			original += matched.Saved
			anchor, cold := baselineAnchor(step.Usage, lastAt, step.At, lastModel, step.Model, lastOriginal, matched.NewPrune || matched.Edit)
			baseline := estimateBaseline(step.Usage, original, anchor, cold)
			if agent.LiveUsage == nil {
				agent.LiveUsage = &LiveUsageComparison{}
			}
			agent.LiveUsage.Requests++
			addUsage(&agent.LiveUsage.Observed, step.Usage)
			addUsage(&agent.LiveUsage.Baseline, baseline)
			if prices != nil {
				key := priceKey(prices, step.Provider, step.Model)
				before, okBefore := prices.Price(key, baseline)
				after, okAfter := prices.Price(key, step.Usage)
				if okBefore && okAfter {
					agent.LivePriced++
					agent.LiveBaselineUSD += before.Total()
					agent.LiveBilledUSD += after.Total()
				}
			}
		}
		lastAt, lastModel, lastOriginal = step.At, step.Model, original
	}
}

// priceKey prefers a provider-scoped inferred price, then the model alone.
func priceKey(prices *pricing.Table, provider, model string) string {
	if provider != "" {
		scoped := provider + "/" + model
		if _, _, ok := prices.Lookup(scoped); ok {
			return scoped
		}
	}
	return model
}
