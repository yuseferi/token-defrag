package shadow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/opencode"
	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/transcript"
)

func TestCacheBreakpointDoesNotSplitConversation(t *testing.T) {
	plain := transcript.Message{Role: "user", Content: []transcript.Block{{"type": "text", "text": "first task"}}}
	marked := transcript.Message{Role: "user", Content: []transcript.Block{{"type": "text", "text": "first task", "cache_control": map[string]any{"type": "ephemeral"}}}}
	if fingerprint(plain) != fingerprint(marked) || marked.Content[0]["cache_control"] == nil {
		t.Fatal("cache marker changed identity or was removed from the request")
	}
	marked.Content[0]["text"] = "different task"
	if fingerprint(plain) == fingerprint(marked) {
		t.Fatal("different prompts shared a conversation")
	}
}

func testPrices(t *testing.T) *pricing.Table {
	t.Helper()
	table, err := pricing.Load(strings.NewReader(`version: 1
provider: anthropic
as_of: "2026-11-26"
currency: USD
cache_write: {five_minute_multiplier: 1.25, one_hour_multiplier: 2.0}
models:
  claude-test: {input: 3, output: 15, cache_read: 0.30}
`))
	if err != nil {
		t.Fatal(err)
	}
	return table
}

func TestPlanAndCompleteRecordsNumbersOnly(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	engine := New(testPrices(t), rules.DefaultConfig())
	var output strings.Builder
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&output, "synthetic secret line %04d\n", i)
	}
	messages := []transcript.Message{
		{Role: "user", Content: []transcript.Block{{"type": "text", "text": "synthetic private prompt"}}},
		{Role: "assistant", Content: []transcript.Block{{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "x"}}}},
		{Role: "user", Content: []transcript.Block{{"type": "tool_result", "tool_use_id": "t1", "content": output.String()}}},
	}
	pending := engine.Plan("claude", "s1", "claude-test", messages, false)
	pending.Complete(&pricing.Usage{Input: 3, Output: 100, Cache5m: 20000, CacheRead: 1000}, time.Now())
	data, err := os.ReadFile(engine.LedgerPath())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("synthetic")) {
		t.Fatal("ledger contains content")
	}
	var record Record
	if err := json.Unmarshal(bytes.TrimSpace(data), &record); err != nil {
		t.Fatal(err)
	}
	if record.Rules[rules.LargeOutputs] <= 0 || !record.Priced || record.AfterUSD >= record.BeforeUSD {
		t.Fatalf("fresh trim not measured: %#v", record)
	}
}

func TestPlanFailsOpenOnOddShapes(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	engine := New(testPrices(t), rules.DefaultConfig())
	pending := engine.Plan("claude", "", "claude-test", []transcript.Message{{Role: "assistant"}}, false)
	pending.Complete(nil, time.Now())
	if pending.record.Error == "" {
		t.Fatal("expected a recorded shape error")
	}
	var nilPending *Pending
	nilPending.Complete(nil, time.Now())
}

func TestLivePlansWaitForThePreviousRequestOutcome(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	engine := NewLive(testPrices(t), rules.DefaultConfig())
	request := PlanRequest{
		Agent: "claude", Hint: "session", Model: "claude-test", Live: true,
		Messages: []transcript.Message{
			{Role: "user", Content: []transcript.Block{{"type": "text", "text": "build"}}},
			{Role: "assistant", Content: []transcript.Block{{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "build"}}}},
			{Role: "user", Content: []transcript.Block{{"type": "tool_result", "tool_use_id": "t1", "content": strings.Repeat("synthetic build detail\n", 3000)}}},
		},
	}
	first := engine.PlanRequest(request)
	t.Cleanup(func() {
		if first.locked {
			first.Abandon()
			first.Complete(nil, time.Now())
		}
	})
	if _, rewritten := first.Rewritten(); !rewritten {
		t.Fatal("fixture did not rewrite")
	}

	next := make(chan *Pending, 1)
	go func() { next <- engine.PlanRequest(request) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		engine.mu.Lock()
		active := first.conv.active
		engine.mu.Unlock()
		if active == 2 {
			break
		}
		select {
		case pending := <-next:
			pending.Complete(nil, time.Now())
			t.Fatal("second request planned before the first request resolved")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("second request did not reach the conversation")
		}
		runtime.Gosched()
	}

	first.Rejected()
	first.Complete(&pricing.Usage{Input: 100}, time.Now())
	select {
	case second := <-next:
		_, rewritten := second.Rewritten()
		second.Complete(nil, time.Now())
		if rewritten {
			t.Fatal("second request tried the rejected rewrite")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second request did not proceed after rejection")
	}
}

func hookMessages(turns int) []map[string]any {
	messages := []map[string]any{{"role": "user", "content": []any{map[string]any{"type": "text", "text": "Build the synthetic importer"}}}}
	for i := 0; i < turns; i++ {
		if i > 0 && i%5 == 0 {
			messages = append(messages,
				map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "step done"}}},
				map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "Next synthetic case"}}})
		}
		id := fmt.Sprintf("call_%d", i)
		messages = append(messages,
			map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool-call", "id": id, "name": "bash", "input": map[string]any{"command": "run"}}}},
			map[string]any{"role": "tool", "content": []any{map[string]any{"type": "tool-result", "id": id, "name": "bash",
				"result": map[string]any{"type": "text", "value": strings.Repeat(fmt.Sprintf("synthetic output %d detail\n", i), 220)}}}})
	}
	messages = append(messages, map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "done"}}},
		map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "Document the result"}}})
	return messages
}

func TestLiveHookExactDuplicate(t *testing.T) {
	for _, op := range []string{"live_context", "pi_live_context"} {
		t.Run(op, func(t *testing.T) {
			t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
			t.Setenv("TOKENDEFRAG_PI_MODE", ModeLive)
			if err := WriteMode(ModeLive); err != nil {
				t.Fatal(err)
			}
			engine := NewLive(testPrices(t), rules.DefaultConfig())
			pair := func(id string) string {
				return fmt.Sprintf(`{"role":"assistant","content":[{"type":"tool-call","id":%[1]q,"name":"read","input":{"filePath":"fixture.go"}}]},`+
					`{"role":"tool","content":[{"type":"tool-result","id":%[1]q,"name":"read","result":{"type":"text","value":%[2]q}}]}`, id, strings.Repeat("unchanged source text ", 100))
			}
			request := fmt.Sprintf(`{"id":1,"op":%q,"session":"demo","model":{"providerID":"anthropic","id":"claude-test"},"messages":[`+
				`{"role":"user","content":[{"type":"text","text":"read twice"}]},%s,%s]}`, op, pair("first"), pair("second"))
			var out bytes.Buffer
			if err := engine.ServeStdio(strings.NewReader(request+"\n"+`{"id":1,"op":"applied","applied":true}`+"\n"), &out); err != nil {
				t.Fatal(err)
			}
			var reply stdioResponse
			if err := json.NewDecoder(&out).Decode(&reply); err != nil {
				t.Fatal(err)
			}
			if !reply.OK || len(reply.Edits) != 1 || reply.Edits[0].ToolID != "second" || !strings.Contains(reply.Edits[0].Text, "first") {
				t.Fatalf("unexpected edits: %+v", reply)
			}
		})
	}
}

func TestStdioPlansOpenCodeRequestsAndPrunesLongOnes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	cfg := rules.DefaultConfig()
	cfg.ThresholdTokens = 200000
	engine := New(testPrices(t), cfg)
	var input bytes.Buffer
	encode := func(id int, messages []map[string]any) {
		line, _ := json.Marshal(map[string]any{"id": id, "op": "context", "session": "ses_1",
			"model": map[string]any{"providerID": "amazon-bedrock", "id": "global.anthropic.claude-test"}, "messages": messages})
		input.Write(append(line, '\n'))
	}
	input.WriteString(`{"id":0,"op":"ping"}` + "\n")
	encode(1, hookMessages(4))
	encode(2, hookMessages(180))
	input.WriteString("not json\n")
	var output bytes.Buffer
	if err := engine.ServeStdio(&input, &output); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 responses, got %q", output.String())
	}
	var long stdioResponse
	_ = json.Unmarshal([]byte(lines[2]), &long)
	if !long.OK || !long.NewPrune || long.Saved <= 0 {
		t.Fatalf("long OpenCode context should prune in shadow: %s", lines[2])
	}
	stats, err := ReadStats(filepath.Join(home, "stats", "ledger.jsonl"), time.Time{})
	if err != nil || stats.Agents["opencode"] == nil || stats.Agents["opencode"].Requests != 2 || stats.Agents["opencode"].Prunes != 1 {
		t.Fatalf("stats: %v %#v", err, stats.Agents["opencode"])
	}
	var text bytes.Buffer
	_ = WriteText(&text, stats)
	if !strings.Contains(text.String(), "OpenCode") || strings.Contains(text.String(), "synthetic") {
		t.Fatalf("stats text: %s", text.String())
	}
	ledger, _ := os.ReadFile(filepath.Join(home, "stats", "ledger.jsonl"))
	if want := `"thread":"` + opencode.SessionKey("ses_1") + `"`; strings.Count(string(ledger), want) != 2 || strings.Contains(string(ledger), "ses_1") {
		t.Fatalf("records must carry only the session pseudonym: %s", ledger)
	}
}

func TestOffModeSkipsPlanning(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	if err := WriteMode(ModeOff); err != nil {
		t.Fatal(err)
	}
	engine := New(testPrices(t), rules.DefaultConfig())
	line, _ := json.Marshal(map[string]any{"id": 1, "op": "context", "session": "s", "messages": hookMessages(2)})
	var output bytes.Buffer
	_ = engine.ServeStdio(bytes.NewReader(append(line, '\n')), &output)
	if !strings.Contains(output.String(), `"mode":"off"`) {
		t.Fatalf("got %s", output.String())
	}
	if _, err := os.Stat(engine.LedgerPath()); !os.IsNotExist(err) {
		t.Fatal("off mode recorded a request")
	}
}

func TestConversationStateIsBounded(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	engine := New(testPrices(t), rules.DefaultConfig())
	for i := 0; i < maxConversations*2; i++ {
		messages := []transcript.Message{{Role: "user", Content: []transcript.Block{{"type": "text", "text": fmt.Sprintf("prompt %d", i)}}}}
		engine.Plan("claude", "", "claude-test", messages, false)
	}
	if got := engine.Conversations(); got > maxConversations {
		t.Fatalf("%d conversations kept, cap is %d", got, maxConversations)
	}
}

func TestStdioSkipsOversizedLinesAndContinues(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	engine := New(testPrices(t), rules.DefaultConfig())
	previous := maxStdioLine
	maxStdioLine = 64
	t.Cleanup(func() { maxStdioLine = previous })
	input := `{"id":1,"op":"context","messages":"` + strings.Repeat("x", 200) + `"}` + "\n" + `{"id":2,"op":"ping"}` + "\n"
	var output bytes.Buffer
	if err := engine.ServeStdio(strings.NewReader(input), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "request_too_large") || !strings.Contains(output.String(), `"id":2`) {
		t.Fatalf("got %s", output.String())
	}
}

func TestBaselineAnchorFollowsCacheEvidence(t *testing.T) {
	now := time.Now()
	warm := pricing.Usage{Input: 2, Cache5m: 500, CacheRead: 100_000}
	expired := pricing.Usage{Input: 2, Cache5m: 104_842}
	const previous = 120_000
	cases := []struct {
		name            string
		billed          pricing.Usage
		last            time.Time
		lastModel, next string
		edited          bool
		anchor          int64
		cold            bool
	}{
		{"first request", warm, time.Time{}, "", "sonnet", false, 0, true},
		{"idle over an hour", warm, now.Add(-2 * time.Hour), "sonnet", "sonnet", false, 0, true},
		{"warm, same model", warm, now.Add(-time.Minute), "sonnet", "sonnet", false, previous, false},
		{"model switch, nothing read", expired, now.Add(-time.Minute), "sonnet", "opus", false, 0, true},
		// A -> B -> A within the TTL: the reported read shows A's prefix was warm.
		{"model switch, prefix read", warm, now.Add(-time.Minute), "sonnet", "opus", false, 100_002, false},
		{"provider read nothing", expired, now.Add(-10 * time.Minute), "sonnet", "sonnet", false, 0, true},
		// A new prune moves the cached prefix, so zero reads prove nothing.
		{"nothing read after own prune", expired, now.Add(-time.Minute), "sonnet", "sonnet", true, previous, false},
		{"no cache use at all", pricing.Usage{Input: 900}, now.Add(-time.Minute), "sonnet", "sonnet", false, previous, false},
	}
	for _, c := range cases {
		anchor, cold := baselineAnchor(c.billed, c.last, now, c.lastModel, c.next, previous, c.edited)
		if anchor != c.anchor || cold != c.cold {
			t.Errorf("%s: anchor %d cold %v, want %d %v", c.name, anchor, cold, c.anchor, c.cold)
		}
	}
}

func TestBaselineAfterAModelSwitchIsAFullCacheWrite(t *testing.T) {
	// Recorded case: the conversation moved from Sonnet to Opus, so the
	// condensed request wrote its whole prompt to a new cache. The original
	// request would have done the same, plus the tokens the rewrite removed.
	billed := pricing.Usage{Input: 2, Output: 223, Cache5m: 104_842}
	saved := int64(1935)
	original := billed.PromptTokens() + saved
	anchor, cold := baselineAnchor(billed, time.Now().Add(-3*time.Minute), time.Now(), "claude-sonnet-5-5", "claude-opus-5-5", 106_777, false)
	baseline := estimateBaseline(billed, original, anchor, cold)
	if baseline.CacheRead != 0 || baseline.Cache5m != billed.Cache5m+saved {
		t.Fatalf("baseline = %+v, want a full cache write of %d", baseline, billed.Cache5m+saved)
	}
}

func TestBaselineAfterAModelSwitchKeepsTheObservedRead(t *testing.T) {
	billed := pricing.Usage{Input: 2, Output: 50, Cache5m: 3_000, CacheRead: 100_000}
	saved := int64(1_500)
	original := billed.PromptTokens() + saved
	anchor, cold := baselineAnchor(billed, time.Now().Add(-time.Minute), time.Now(), "opus", "sonnet", 50_000, false)
	baseline := estimateBaseline(billed, original, anchor, cold)
	if baseline.CacheRead != billed.CacheRead || baseline.Cache5m != billed.Cache5m+saved {
		t.Fatalf("baseline = %+v, want read %d and write %d", baseline, billed.CacheRead, billed.Cache5m+saved)
	}
}
