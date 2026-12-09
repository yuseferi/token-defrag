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
)

func TestAttachOpenCodeUsageJoinsRewritesToRecordedCalls(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "opencode.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	steps := []struct {
		seq    int
		at     time.Time
		tokens string
	}{
		// An unrewritten call warms the cache.
		{1, start, `{"input":10,"output":20,"cache":{"read":0,"write":1000}}`},
		// An aborted call records no usage and is ignored.
		{2, start.Add(10 * time.Second), `{"input":0,"output":0,"cache":{"read":0,"write":0}}`},
		// The rewritten call, created just after the plugin planned it.
		{3, start.Add(30 * time.Second), `{"input":5,"output":50,"cache":{"read":1000,"write":200}}`},
	}
	statements := []string{`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`,
		fmt.Sprintf(`INSERT INTO session_message VALUES ('u1', 'ses_a', 'user', 0, %d, 0, '{"text":"synthetic"}')`, start.Add(-time.Second).UnixMilli())}
	for _, step := range steps {
		statements = append(statements, fmt.Sprintf(`INSERT INTO session_message VALUES ('a%d', 'ses_a', 'assistant', %d, %d, 0, '{"model":{"providerID":"test","id":"claude-test"},"tokens":%s}')`,
			step.seq, step.seq, step.at.UnixMilli(), step.tokens))
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	planned := start.Add(30*time.Second - 3*time.Millisecond).Format(time.RFC3339Nano)
	ledger := filepath.Join(dir, "ledger.jsonl")
	data := fmt.Sprintf(`{"agent":"opencode","session":"x","thread":%q,"t":%q,"live":true,"rules":{"large_output_trim":500},"approx_tokens_saved":500}
{"agent":"opencode","session":"y","thread":%q,"t":%q,"live":true,"approx_tokens_saved":70}
{"agent":"opencode","session":"z","t":%q,"live":true,"approx_tokens_saved":30}
`, opencode.SessionKey("ses_a"), planned, opencode.SessionKey("ses_without_calls"), planned, planned)
	if err := os.WriteFile(ledger, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	stats, err := ReadStats(ledger, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err := AttachOpenCodeUsage(&stats, dbPath, testPrices(t)); err != nil {
		t.Fatal(err)
	}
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
	for _, want := range []string{"provider-reported tokens from OpenCode's database for 1 of 3 rewrites", "List-price comparison (1 priced rewrites)", "1000 / 1005"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("missing %q in stats:\n%s", want, text.String())
		}
	}
	if strings.Contains(text.String(), "Usage is not visible") {
		t.Errorf("matched usage must replace the not-visible note:\n%s", text.String())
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
	// No database is opened when nothing can be joined.
	if err := AttachOpenCodeUsage(&stats, filepath.Join(t.TempDir(), "missing.db"), testPrices(t)); err != nil {
		t.Fatal(err)
	}
	if stats.Agents["opencode"].LiveUsage != nil {
		t.Fatalf("legacy records must stay unmatched")
	}
}
