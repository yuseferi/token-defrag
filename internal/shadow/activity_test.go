package shadow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIncrementalIndex(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "stats")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ledger.jsonl")
	var idx ActivityIndex
	appendLine := func(s string) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err = f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	check := func(n int) {
		t.Helper()
		a, err := idx.Snapshot(home, time.Time{})
		if err != nil || len(a.Recent) != n {
			t.Fatal(a, err)
		}
		data, _ := json.Marshal(a)
		if strings.Contains(string(data), "private") {
			t.Fatal("leaked content")
		}
	}
	const line = `{"v":1,"agent":"opencode","t":"2025-12-03T18:02:00Z","rules":{"private":123},"session":"private","live":true,"approx_tokens_saved":34}`
	appendLine("bad\n" + line)
	check(0)
	appendLine("\n")
	check(1)
	check(1)
	appendLine(line + "\n")
	check(2)
	if err := os.WriteFile(path, []byte(strings.Repeat(line+"\n", 3)), 0600); err != nil {
		t.Fatal(err)
	}
	check(3)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(0)
}

func TestHookStatsSkipIncompleteAndOversizedRecords(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "stats")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bad := `{"v":1,"t":"2025-01-01T00:00:00Z","live":true,"estimated_before":9000}` + "\n" + strings.Repeat("x", 70000) + "\n"
	if err := os.WriteFile(filepath.Join(dir, hookLedger), []byte(bad), 0600); err != nil {
		t.Fatal(err)
	}
	RecordHook(home, HookEvent{Time: time.Now().UTC(), Live: true, Before: 1000, After: 400})
	stats, err := ReadStats(filepath.Join(dir, "ledger.jsonl"), time.Time{})
	if err != nil || stats.ClaudeHook == nil || stats.ClaudeHook.Live.Tokens != 600 || stats.ClaudeHook.Live.Outputs != 1 {
		t.Fatal(stats.ClaudeHook, err)
	}
	var index ActivityIndex
	a, err := index.Snapshot(home, time.Time{})
	if err != nil || len(a.Recent) != 1 || a.Recent[0].Tokens != 600 {
		t.Fatal(a, err)
	}
}

func TestLateCompletionKeepsNewestEvents(t *testing.T) {
	home := t.TempDir()
	now := time.Now().Add(-time.Minute)
	for i := range 50 {
		RecordHook(home, HookEvent{Time: now.Add(-time.Duration(i) * time.Minute)})
	}
	RecordHook(home, HookEvent{Time: now.Add(-24 * time.Hour)})
	var index ActivityIndex
	a, err := index.Snapshot(home, time.Time{})
	if err != nil || len(a.Recent) != 50 || !a.Recent[0].Time.Equal(now) || !a.Recent[49].Time.Equal(now.Add(-49*time.Minute)) {
		t.Fatal("late completion displaced a newer event", err)
	}
}

func BenchmarkActivity(b *testing.B) {
	home := b.TempDir()
	dir := filepath.Join(home, "stats")
	if err := os.Mkdir(dir, 0700); err != nil {
		b.Fatal(err)
	}
	var rows strings.Builder
	for i := range 20000 {
		data, err := json.Marshal(Record{Time: time.Now().Add(-time.Duration(i) * time.Minute), Version: 1, Agent: "opencode", Live: true, Saved: 490})
		if err != nil {
			b.Fatal(err)
		}
		rows.Write(data)
		rows.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "ledger.jsonl"), []byte(rows.String()), 0600); err != nil {
		b.Fatal(err)
	}
	var index ActivityIndex
	if _, err := index.Snapshot(home, time.Time{}); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := index.Snapshot(home, time.Time{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHookMetric(b *testing.B) {
	home := b.TempDir()
	for b.Loop() {
		RecordHook(home, HookEvent{Time: time.Now().UTC(), Live: true, Before: 5000, After: 150})
	}
}
