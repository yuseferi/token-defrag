package estimate

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/transcript"
)

func TestSyntheticFixtureGolden(t *testing.T) {
	root, err := filepath.Abs("../../testdata/projects")
	if err != nil {
		t.Fatal(err)
	}
	result, err := Run(Options{Root: root, Provider: "anthropic", Prices: testPricesForFixture(t), Rules: rules.DefaultConfig()})
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Files != 1 || result.Summary.Calls != 3 {
		t.Fatalf("unexpected fixture coverage: %#v", result.Summary)
	}
	if math.Abs(result.Summary.Before.Total()-.175) > 1e-12 {
		t.Fatalf("baseline = %.12f, want .175", result.Summary.Before.Total())
	}
	if math.Abs(result.Summary.SavingsUSD-.0229944) > 1e-9 {
		t.Fatalf("saving = %.12f, want .0229944", result.Summary.SavingsUSD)
	}
	if result.Rules[rules.LargeOutputs].Firings != 1 {
		t.Fatalf("expected one large output trim: %#v", result.Rules)
	}
}

func TestLongSessionPruneAndReplayScenario(t *testing.T) {
	state := &rules.Session{FloorTokens: 10000, PreviousPrompt: 260000}
	messages := []transcript.Message{{Role: "user", Content: []transcript.Block{{"type": "text", "text": "synthetic long session"}}}}
	for i := 0; i < 60; i++ {
		if i > 0 && i%5 == 0 {
			messages = append(messages, transcript.Message{Role: "user", Content: []transcript.Block{{"type": "text", "text": "next synthetic prompt"}}})
		}
		id := fmt.Sprintf("call-%d", i)
		messages = append(messages,
			transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": "thinking", "thinking": "private", "signature": "signed"}, {"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": "run fixture"}}}},
			transcript.Message{Role: "user", Content: []transcript.Block{{"type": "tool_result", "tool_use_id": id, "content": strings.Repeat("synthetic compiler output with detail\n", 180)}}})
	}
	messages = append(messages, transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": "text", "text": "done"}}}, transcript.Message{Role: "user", Content: []transcript.Block{{"type": "text", "text": "next prompt"}}})
	plan := rules.ApplyRequest(state, rules.Request{Messages: messages, ContextTokens: 260000, CacheTTL: time.Hour, Enforced: true, ReadMultiplier: .05, WriteMultiplier: 2}, rules.DefaultConfig())
	if !plan.NewPrune || !plan.DropThinking {
		t.Fatal("prune must work on enforcing accounts")
	}
	base := pricing.Usage{Input: 2, Cache1h: 3000, CacheRead: 257000, Output: 500}
	cf := counterfactual(base, plan, 20000)
	if cf.CacheRead != 20000 {
		t.Fatalf("floor not cached: %#v", cf)
	}
	if cf.Cache1h != 260002-plan.SavedTokens-2-20000 {
		t.Fatalf("wrong prune write: %#v saved %d", cf, plan.SavedTokens)
	}
	later := rules.ApplyRequest(state, rules.Request{Messages: messages, ContextTokens: 130000, CacheTTL: time.Hour, Enforced: true}, rules.DefaultConfig())
	if later.NewPrune || later.ReplaySaved == 0 {
		t.Fatal("stored prune must replay below trigger")
	}
}

func testPricesForFixture(t testing.TB) *pricing.Table {
	t.Helper()
	table, err := pricing.LoadFile("../../internal/cli/prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return table
}
