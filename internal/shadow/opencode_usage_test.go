package shadow

import (
	"bytes"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/opencode"
	"github.com/yuseferi/token-defrag/internal/pricing"
)

var joinStart = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

// row is one synthetic session_message row in session ses_a.
type row struct {
	kind   string
	at     time.Duration
	tokens string
	model  string
	// done, when set, is how long after at the call completed.
	done time.Duration
}

// plan is one synthetic OpenCode ledger record for session ses_a.
type plan struct {
	at    time.Duration
	saved int64
	model string
}

func joinFixture(t *testing.T, rows []row, plans []plan) Stats {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "opencode.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for i, r := range rows {
		data := `{"summary":"synthetic"}`
		if r.kind == "assistant" {
			model := r.model
			if model == "" {
				model = "claude-test"
			}
			completed := ""
			if r.done > 0 {
				completed = fmt.Sprintf(`,"time":{"completed":%d}`, joinStart.Add(r.at+r.done).UnixMilli())
			}
			data = fmt.Sprintf(`{"model":{"providerID":"test","id":%q},"tokens":%s%s}`, model, r.tokens, completed)
		}
		if _, err := db.Exec(`INSERT INTO session_message VALUES (?, 'ses_a', ?, ?, ?, 0, ?)`,
			fmt.Sprint("m", i), r.kind, i, joinStart.Add(r.at).UnixMilli(), data); err != nil {
			t.Fatal(err)
		}
	}
	var ledger strings.Builder
	for _, p := range plans {
		model := p.model
		if model == "" {
			model = "claude-test"
		}
		fmt.Fprintf(&ledger, `{"agent":"opencode","session":"x","thread":%q,"model":%q,"t":%q,"live":true,"approx_tokens_saved":%d}`+"\n",
			opencode.SessionKey("ses_a"), model, joinStart.Add(p.at).Format(time.RFC3339Nano), p.saved)
	}
	path := filepath.Join(dir, "ledger.jsonl")
	if err := os.WriteFile(path, []byte(ledger.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	stats, err := ReadStats(path, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err := AttachOpenCodeUsage(&stats, dbPath, testPrices(t)); err != nil {
		t.Fatal(err)
	}
	return stats
}

const (
	warmCall = `{"input":10,"output":20,"cache":{"read":0,"write":1000}}`
	nextCall = `{"input":5,"output":50,"cache":{"read":1000,"write":200}}`
)

func TestAttachOpenCodeUsageJoinsRewritesToRecordedCalls(t *testing.T) {
	stats := joinFixture(t, []row{
		{"assistant", 0, warmCall, "", 0},
		// An aborted call records no usage and is ignored.
		{"assistant", 10 * time.Second, `{"input":0,"output":0,"cache":{"read":0,"write":0}}`, "", 0},
		// The rewritten call, created just after the plugin planned it.
		{"assistant", 30 * time.Second, nextCall, "", 0},
	}, []plan{{30*time.Second - 3*time.Millisecond, 500, ""}})
	agent := stats.Agents["opencode"]
	usage := agent.LiveUsage
	if usage == nil || usage.Requests != 1 {
		t.Fatalf("expected one matched rewrite: %+v", usage)
	}
	if usage.Observed.CacheRead != 1000 || usage.Observed.Cache5m != 200 || usage.Observed.Input != 5 {
		t.Fatalf("observed usage must be OpenCode's record: %+v", usage.Observed)
	}
	// Original prompt 1205+500 = 1705; the previous call's 1010 tokens were warm.
	if b := usage.Baseline; b.Input != 5 || b.CacheRead != 1005 || b.Cache5m != 695 || b.Output != 50 {
		t.Fatalf("incorrect estimated original: %+v", b)
	}
	if agent.LivePriced != 1 || math.Abs(agent.LiveBilledUSD-0.001815) > 1e-9 || math.Abs(agent.LiveBaselineUSD-0.00367275) > 1e-9 {
		t.Fatalf("incorrect prices: %+v", agent)
	}
	var text bytes.Buffer
	if err := WriteText(&text, stats); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"provider-reported tokens from OpenCode's database for 1 of 1 rewrites", "List-price comparison (1 priced rewrites)", "1000 / 1005"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("missing %q in stats:\n%s", want, text.String())
		}
	}
	if strings.Contains(text.String(), "Usage is not visible") {
		t.Errorf("matched usage must replace the not-visible note:\n%s", text.String())
	}
}

func TestAttachOpenCodeUsageCreditsTheLatestPlanBeforeACall(t *testing.T) {
	// The first plan's request failed before OpenCode recorded usage; the
	// retry, planned 1.5 s later, is the call that was sent.
	stats := joinFixture(t, []row{
		{"assistant", 0, warmCall, "", 0},
		{"assistant", 31*time.Second + 500*time.Millisecond, nextCall, "", 0},
	}, []plan{{30 * time.Second, 999, ""}, {31*time.Second + 497*time.Millisecond, 500, ""}})
	usage := stats.Agents["opencode"].LiveUsage
	if usage == nil || usage.Requests != 1 || usage.Baseline.PromptTokens() != 1705 {
		t.Fatalf("the retry's 500 removed tokens must be credited: %+v", usage)
	}
}

func TestAttachOpenCodeUsageNeverCreditsAPlanMadeAfterTheCallCompleted(t *testing.T) {
	// A quick call completes 100 ms after it starts and the next turn is
	// planned 50 ms later, inside the early window of the first call.
	stats := joinFixture(t, []row{
		{"assistant", 0, warmCall, "", 100 * time.Millisecond},
		{"assistant", 153 * time.Millisecond, nextCall, "", 0},
	}, []plan{{150 * time.Millisecond, 500, ""}})
	usage := stats.Agents["opencode"].LiveUsage
	if usage == nil || usage.Requests != 1 || usage.Observed.CacheRead != 1000 {
		t.Fatalf("the plan must match the second call, not the completed first one: %+v", usage)
	}
}

func TestAttachOpenCodeUsageLeavesAFailedRequestsPlanWithItsCall(t *testing.T) {
	// The rewritten request failed with no usage; the retry 1.5 s later was
	// not rewritten, so nothing may be credited to it.
	stats := joinFixture(t, []row{
		{"assistant", 0, warmCall, "", 0},
		{"assistant", 30*time.Second + 3*time.Millisecond, `{"input":0,"output":0,"cache":{"read":0,"write":0}}`, "", 0},
		{"assistant", 31*time.Second + 500*time.Millisecond, nextCall, "", 0},
	}, []plan{{30 * time.Second, 999, ""}})
	if usage := stats.Agents["opencode"].LiveUsage; usage != nil {
		t.Fatalf("the failed request's plan must not reach the retry: %+v", usage)
	}
}

func TestAttachOpenCodeUsagePrefersTheLatestPlanOfTheCallsModel(t *testing.T) {
	stats := joinFixture(t, []row{{"assistant", 0, warmCall, "", 0}, {"assistant", 30 * time.Second, nextCall, "", 0}},
		[]plan{{30*time.Second - 3*time.Millisecond, 500, ""}, {30*time.Second + 100*time.Millisecond, 70, "claude-other"}})
	usage := stats.Agents["opencode"].LiveUsage
	if usage == nil || usage.Requests != 1 || usage.Baseline.PromptTokens() != 1705 {
		t.Fatalf("a later plan of another model must not hide the call's own plan: %+v", usage)
	}
}

func TestAttachOpenCodeUsageMatchWindowAndModel(t *testing.T) {
	for _, tc := range []struct {
		name  string
		plan  plan
		match bool
	}{
		{"call recorded up to 250 ms before the plan", plan{30*time.Second + 250*time.Millisecond, 500, ""}, true},
		{"call recorded over 250 ms before the plan", plan{30*time.Second + 300*time.Millisecond, 500, ""}, false},
		{"call recorded 2 s after the plan", plan{28 * time.Second, 500, ""}, true},
		{"call recorded over 2 s after the plan", plan{27*time.Second + 900*time.Millisecond, 500, ""}, false},
		{"plan for another model", plan{30 * time.Second, 500, "claude-other"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stats := joinFixture(t, []row{{"assistant", 0, warmCall, "", 0}, {"assistant", 30 * time.Second, nextCall, "", 0}}, []plan{tc.plan})
			if matched := stats.Agents["opencode"].LiveUsage != nil; matched != tc.match {
				t.Fatalf("matched = %v, want %v", matched, tc.match)
			}
		})
	}
}

func TestAttachOpenCodeUsageStartsColdAfterCompaction(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows []row
	}{
		{"compaction", []row{{"assistant", 0, warmCall, "", 0}, {"compaction", 20 * time.Second, "", "", 0}, {"assistant", 30 * time.Second, nextCall, "", 0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			last := tc.rows[len(tc.rows)-1].at
			stats := joinFixture(t, tc.rows, []plan{{last - 3*time.Millisecond, 500, ""}})
			usage := stats.Agents["opencode"].LiveUsage
			// Cold: the whole fresh original prompt, 1705-5, is a cache write.
			if usage == nil || usage.Baseline.Cache5m != 1700 || usage.Baseline.CacheRead != 0 {
				t.Fatalf("expected a cold estimated original: %+v", usage)
			}
		})
	}
}

func TestJoinThreadStartsColdOnlyAfterAnHourIdle(t *testing.T) {
	warm := pricing.Usage{Input: 10, Output: 20, Cache5m: 1000}
	next := pricing.Usage{Input: 5, Output: 50, CacheRead: 1000, Cache5m: 200}
	for _, tc := range []struct {
		gap         time.Duration
		cacheWrite  int64
		description string
	}{
		{59 * time.Minute, 695, "warm within the hour"},
		{time.Hour + time.Second, 1700, "cold after an hour idle"},
	} {
		// The previous call is in the walk, so only the idle check decides.
		steps := []opencode.Step{{At: joinStart, Model: "claude-test", Usage: warm}, {At: joinStart.Add(tc.gap), Model: "claude-test", Usage: next}}
		records := []Record{{Time: joinStart.Add(tc.gap - 3*time.Millisecond), Model: "claude-test", Saved: 500}}
		agent := &AgentStats{}
		joinThread(agent, records, steps, testPrices(t))
		if agent.LiveUsage == nil || agent.LiveUsage.Baseline.Cache5m != tc.cacheWrite {
			t.Fatalf("%s: %+v", tc.description, agent.LiveUsage)
		}
	}
}

func TestAttachOpenCodeUsageWithoutThreadsLeavesStatsUnchanged(t *testing.T) {
	ledger := filepath.Join(t.TempDir(), "ledger.jsonl")
	if err := os.WriteFile(ledger, []byte(`{"agent":"opencode","session":"s","t":"2026-12-09T10:00:00Z","live":true,"approx_tokens_saved":50}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stats, err := ReadStats(ledger, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.OpenCodeRewrites() != 0 {
		t.Fatalf("legacy records cannot be joined")
	}
	// No database is opened when nothing can be joined.
	if err := AttachOpenCodeUsage(&stats, filepath.Join(t.TempDir(), "missing.db"), testPrices(t)); err != nil {
		t.Fatal(err)
	}
	if stats.Agents["opencode"].LiveUsage != nil {
		t.Fatalf("legacy records must stay unmatched")
	}
}
