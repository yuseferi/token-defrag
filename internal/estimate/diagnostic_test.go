package estimate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/transcript"
)

// diagnosticFingerprint mirrors the structural identity check without exposing content.
func diagnosticFingerprint(messages []transcript.Message) string {
	h := sha256.New()
	field := func(b transcript.Block, name string) string { v, _ := b[name].(string); return v }
	for _, m := range messages {
		h.Write([]byte(m.Role))
		for _, b := range m.Content {
			kind := field(b, "type")
			h.Write([]byte(kind))
			switch kind {
			case "text":
				s := field(b, "text")
				r := []rune(s)
				pre, suf := r, r
				if len(r) > 96 {
					pre, suf = r[:96], r[len(r)-96:]
				}
				h.Write([]byte(fmt.Sprintf("%d|%s|%s", len(s), string(pre), string(suf))))
			case "tool_use":
				h.Write([]byte(field(b, "id")))
			case "tool_result":
				err, _ := b["is_error"].(bool)
				h.Write([]byte(fmt.Sprintf("%s|%t", field(b, "tool_use_id"), err)))
			case "thinking", "redacted_thinking":
				h.Write([]byte(field(b, "signature") + field(b, "data")))
			}
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestResearchReplay(t *testing.T) {
	if os.Getenv("TOKENDEFRAG_RESEARCH") != "1" {
		t.Skip("research-only replay")
	}
	table, err := pricing.LoadFile("../../prices.yaml")
	if err != nil {
		t.Fatal("price table")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal("home")
	}
	since := time.Now().Add(-30 * 24 * time.Hour)
	files, err := transcript.Discover(filepath.Join(home, ".claude", "projects"), &since, "")
	if err != nil {
		t.Fatal("discover")
	}
	states := map[string]*rules.Session{}
	seen := map[string]bool{}
	rows := map[string]any{}
	sequence := 0
	_, problems, err := transcript.ReadAll(files, func(file transcript.File, call transcript.Call) error {
		if seen[call.ID] {
			return nil
		}
		seen[call.ID] = true
		stateKey := file.ID + ":" + pseudonym(call.Messages[0].Role+canonicalCallPrefix(call.Messages[0]))
		state := states[stateKey]
		if state == nil {
			state = &rules.Session{FloorTokens: call.Usage.PromptTokens()}
			states[stateKey] = state
		}
		before, priced := table.Price(call.Model, call.Usage)
		read, write := 0.1, 1.25
		m, priceID, found := table.Lookup(call.Model)
		if found {
			read = m.CacheRead / m.Input
			if call.Usage.Cache1h > 0 || call.Usage.Cache5m == 0 {
				write = table.CacheWrite.OneHour
			} else {
				write = table.CacheWrite.FiveMinute
			}
		}
		prev := state.PreviousPrompt
		var oldBoundary int
		var oldDropped int64
		match := false
		if len(state.Prunes) > 0 {
			p := state.Prunes[len(state.Prunes)-1]
			oldBoundary, oldDropped = p.Boundary, p.DroppedTokens
			match = p.Boundary < len(call.Messages) && diagnosticFingerprint(call.Messages[:p.Boundary]) == p.PrefixHash
		}
		plan := rules.ApplyRequest(state, rules.Request{Messages: call.Messages, ContextTokens: prev, At: call.At, CacheTTL: cacheTTL(priceID, call.Usage, false), WriteMultiplier: write, ReadMultiplier: read}, rules.DefaultConfig())
		afterUsage := counterfactual(call.Usage, plan, state.FloorTokens)
		after, afterPriced := table.Price(call.Model, afterUsage)
		if !priced || !afterPriced {
			before, after = pricing.Costs{}, pricing.Costs{}
		}
		var boundary int
		var dropped int64
		if len(state.Prunes) > 0 {
			p := state.Prunes[len(state.Prunes)-1]
			boundary, dropped = p.Boundary, p.DroppedTokens
		}
		sequence++
		rows[pseudonym(call.ID)] = map[string]any{"file": pseudonym(file.Path), "state": pseudonym(stateKey), "sequence": sequence, "base": call.Usage, "cf": afterUsage, "base_cost": before.Total(), "cf_cost": after.Total(), "priced": priced && afterPriced, "floor": state.FloorTokens, "previous_prompt": prev, "new_prune": plan.NewPrune, "history_edit": plan.HistoryEdit, "replay_saved": plan.ReplaySaved, "saved_tokens": plan.SavedTokens, "fresh_saved": plan.FreshSaved, "prior_boundary": oldBoundary, "prior_dropped": oldDropped, "current_boundary": boundary, "current_dropped": dropped, "stored_prune_matches": match, "messages": len(call.Messages)}
		state.PreviousPrompt = afterUsage.PromptTokens()
		state.LastRequest = call.At
		return nil
	})
	if err != nil {
		t.Fatal("read")
	}
	out, err := os.Create("../../.research/tokendefrag-parity-diagnostic.json")
	if err != nil {
		t.Fatal("output")
	}
	defer out.Close()
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	if enc.Encode(map[string]any{"files": len(files), "calls": len(rows), "states": len(states), "problems": problems, "rows": rows}) != nil {
		t.Fatal("encode")
	}
}
