package shadow

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStatsExplainsRewritesWithoutMixingUsageScopes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	data := `{"agent":"claude","session":"s","t":"2026-11-30T10:00:00Z","new_prune":true,"approx_tokens_saved":90}
{"agent":"claude","session":"s","t":"2026-11-30T10:01:00Z","live":true,"new_prune":true,"rules":{"old_turn_summary":100},"approx_tokens_saved":100,"priced":true,"before_usd":0.02,"after_usd":0.03,"usage":{"input":7,"cache_read":10,"cache_write_5m":20,"cache_write_1h":5,"output":2},"baseline":{"input":7,"cache_read":120,"cache_write_5m":15,"output":2}}
{"agent":"claude","session":"s","t":"2026-11-30T10:02:00Z","live":true,"rules":{"old_turn_summary":100},"approx_tokens_saved":100}
{"agent":"claude","session":"s","t":"2026-11-30T10:03:00Z","skipped":{"history_edit_before_thinking":1},"error":"upstream_stream","usage":{"cache_read":99999}}
{"agent":"opencode","session":"s","t":"2026-11-30T10:04:00Z","live":true,"approx_tokens_saved":50}
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	stats, err := ReadStats(path, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	claude := stats.Agents["claude"]
	if claude.Prunes != 2 || claude.LiveSummaries != 1 || claude.SummaryReplays != 1 || claude.LiveTokensSaved != 200 {
		t.Fatalf("incorrect rewrite counts: %+v", claude)
	}
	if u := claude.LiveUsage; u == nil || u.Requests != 1 || u.Observed.CacheRead != 10 || u.Baseline.CacheRead != 120 || u.Observed.Cache1h != 5 {
		t.Fatalf("incorrect matched usage: %+v", u)
	}
	if claude.Skipped["history_edit_before_thinking"] != 1 || claude.ErrorCodes["upstream_stream"] != 1 || stats.Agents["opencode"].LiveUsage != nil {
		t.Fatalf("incorrect diagnostics or unobserved usage: %+v", claude)
	}
	encoded, err := json.Marshal(claude)
	if err != nil || !bytes.Contains(encoded, []byte(`"live_billed_usd":0.03`)) {
		t.Fatalf("legacy JSON field missing: %s (%v)", encoded, err)
	}
	var text bytes.Buffer
	if err := WriteText(&text, stats); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"List-price comparison (1 priced rewrites)", "Usage at list prices", "1 / 1", "25 / 15", "history protected by signed thinking", "Error: upstream stream"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("missing %q in stats:\n%s", want, text.String())
		}
	}
}

func TestWriteTextShowsRejectedRewrites(t *testing.T) {
	for _, live := range []int{0, 1} {
		stats := Stats{Agents: map[string]*AgentStats{
			"claude": {Requests: 2, LiveRequests: live, Rejected: 2},
		}}
		var text bytes.Buffer
		if err := WriteText(&text, stats); err != nil {
			t.Fatal(err)
		}
		const label = "Rejected rewrites (original sent instead)"
		if strings.Count(text.String(), label) != 1 {
			t.Fatalf("live=%d: rejected row missing or duplicated: %s", live, text.String())
		}
		for _, line := range strings.Split(text.String(), "\n") {
			if strings.Contains(line, label) && strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), label)) != "2" {
				t.Errorf("live=%d: incorrect rejected count: %q", live, line)
			}
		}
	}
}
