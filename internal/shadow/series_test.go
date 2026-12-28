package shadow

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestActivityScopesAndTimeWindows(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	start := time.Date(2026, 12, 30, 22, 30, 0, 0, time.UTC)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			recordHook(home, HookEvent{Time: start.Add(time.Duration(i%2) * time.Hour), Live: i%2 == 0, Before: 500, After: 100})
		})
	}
	wg.Wait()
	recordHook(home, HookEvent{Time: start.Add(-time.Second), Live: true, Before: 9999})
	stats, hours, err := ReadActivity(home, start, false)
	if err != nil || len(hours) != 2 || len(stats.Agents) != 0 || stats.ClaudeHook == nil || stats.ClaudeHook.Live.Tokens != 8000 || stats.ClaudeHook.Shadow.Tokens != 8000 || hours[0].ClaudeHook.Live.Shorter != 20 || hours[1].ClaudeHook.Shadow.Shorter != 20 {
		t.Fatalf("unexpected hook-only activity: %+v %v", hours, err)
	}
	ledger := `{"v":1,"t":"2026-12-31T01:00:00Z","agent":"opencode","live":true,"approx_tokens_saved":35}
bad line
{"v":1,"t":"2026-12-30T23:00:00Z","agent":"claude","approx_tokens_saved":18}
{"v":1,"t":"2026-12-31T01:00:00Z","agent":"pi","live":true,"fallback":true,"approx_tokens_saved":55}
`
	if err := os.WriteFile(filepath.Join(home, "stats", "ledger.jsonl"), []byte(ledger), 0o600); err != nil {
		t.Fatal(err)
	}
	stats, days, err := ReadActivity(home, start, true)
	if err != nil || len(days) != 2 || len(stats.Agents) != 3 || days[0].ClaudeHook.Live.Tokens != 8000 || days[0].ClaudeProxy.Unapplied != 18 || days[0].ClaudeProxy.Removed != 0 || days[1].OpenCode.Removed != 35 || days[1].Pi.Removed != 0 || stats.Agents["pi"].LiveTokensSaved != 0 || stats.Agents["pi"].Rejected != 1 {
		t.Fatalf("unexpected daily activity: %+v %v", days, err)
	}
}
