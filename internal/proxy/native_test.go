package proxy

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/shadow"
)

func nativeFixture(t *testing.T) (string, func(nativeEvent, string) string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	t.Setenv("TOKENDEFRAG_CLAUDE_PROXY", "")
	prices := testPrices(t)
	return home, func(event nativeEvent, body string) string {
		header, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		cfg := rules.DefaultConfig()
		cfg.ThresholdTokens = 200000
		Native(shadow.NewLive(prices, cfg), strings.NewReader(string(header)+"\n"+body), &out)
		return out.String()
	}
}

func TestNativeReceiptAndFallback(t *testing.T) {
	for _, reject := range []bool{true, false} {
		home, run := nativeFixture(t)
		event := nativeEvent{Session: "session-1", Live: true, Window: 200000}
		body := liveBody(t)
		receipt, replacement, ok := strings.Cut(run(event, body), "\n")
		if !ok || !json.Valid([]byte(replacement)) || !strings.Contains(replacement, "TokenDefrag") || !strings.Contains(replacement, "synthetic system") {
			t.Fatal("missing validated replacement")
		}
		if files, _ := filepath.Glob(filepath.Join(home, "condensed", "*.txt")); len(files) != 1 {
			t.Fatal("original not stored before send")
		}
		event.Receipt = "wrong"
		if run(event, body) != "" {
			t.Fatal("accepted mismatched receipt")
		}
		for _, dir := range []string{"state", "stats"} {
			if _, err := os.Stat(filepath.Join(home, dir)); !os.IsNotExist(err) {
				t.Fatal("published speculative edit")
			}
		}
		event.Receipt = receipt
		event.Rejected = reject
		event.Usage = &pricing.Usage{Input: 100, CacheRead: 300, Output: 10}
		if run(event, body) != "ok" {
			t.Fatal("could not finalize step")
		}
		if run(event, body) != "" {
			t.Fatal("stale completion recorded twice")
		}
		stats, err := shadow.ReadStats(filepath.Join(home, "stats", "ledger.jsonl"), time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		a := stats.Agents["claude"]
		if a == nil || a.Requests != 1 || a.NativeRequests != 1 || (a.Rejected == 1) != reject || (a.LiveRequests == 1) == reject {
			t.Fatalf("incorrect request accounting: %+v", a)
		}
		event.Receipt = ""
		event.Rejected = false
		_, again, _ := strings.Cut(run(event, body), "\n")
		if reject && again != "" || !reject && again != replacement {
			t.Fatal("incorrect replay or backoff")
		}
	}
}

func TestNativePreservesUnknownMessageMetadata(t *testing.T) {
	_, run := nativeFixture(t)
	const metadata = `"extra":{"n":9007199254740993,"opaque":"keep me"},`
	body := strings.Replace(liveBody(t), `{"content":[{"content":`, `{`+metadata+`"content":[{"content":`, 1)
	_, edit, ok := strings.Cut(run(nativeEvent{Session: "one", Live: true}, body), "\n")
	if !ok || !strings.Contains(edit, metadata) || !strings.Contains(edit, "TokenDefrag") {
		t.Fatal("tool-result edit lost host metadata")
	}
}

func TestNativePassThrough(t *testing.T) {
	home, run := nativeFixture(t)
	e := nativeEvent{Session: "session-2"}
	body := liveBody(t)
	if receipt, edit, ok := strings.Cut(run(e, body), "\n"); !ok || receipt == "" || edit != "" {
		t.Fatal("shadow changed output")
	}
	e.Live = true
	for _, bad := range []string{`{}`, `{"messages":[],"messages":[]}`, strings.Repeat(" ", maxNativeBytes) + body, strings.Replace(body, `"tool_use_id":"t1"`, `"tool_use_id":"other"`, 1), strings.Replace(body, "claude-test", "unknown", 1)} {
		if _, edit, _ := strings.Cut(run(e, bad), "\n"); edit != "" {
			t.Fatal("invalid request was changed")
		}
	}
	if files, _ := os.ReadDir(home); len(files) > 0 {
		t.Fatal("unexpected writes")
	}
	t.Setenv("TOKENDEFRAG_CLAUDE_PROXY", "1")
	if run(e, body) != "" {
		t.Fatal("double processing")
	}
	t.Setenv("TOKENDEFRAG_CLAUDE_PROXY", "")
	if err := shadow.WriteMode(shadow.ModeOff); err != nil {
		t.Fatal(err)
	}
	if run(e, body) != "" {
		t.Fatal("off did not bypass mod")
	}
}

func TestNativeHistoryAcrossProcesses(t *testing.T) {
	home, run := nativeFixture(t)
	e := nativeEvent{Session: "session-3", Live: true, Window: 200000}
	msgs := []map[string]string{{"role": "user", "content": "remember original task"}}
	var summary string
	for i := 0; i < 22; i++ {
		data, _ := json.Marshal(map[string]any{"model": "claude-test", "messages": msgs})
		receipt, edit, ok := strings.Cut(run(e, string(data)), "\n")
		if !ok {
			t.Fatal("missing plan")
		}
		if edit != "" {
			if !strings.Contains(edit, "remember original task") || !strings.Contains(edit, "history/") || !strings.Contains(edit, "recent prompt") || !json.Valid([]byte(edit)) {
				t.Fatal("history or recovery pointer lost")
			}
			summary = edit
		}
		e.Receipt = receipt
		e.Usage = &pricing.Usage{Input: 1000 + int64(i)*7500}
		if run(e, string(data)) != "ok" {
			t.Fatalf("step %d not committed", i)
		}
		e.Receipt = ""
		msgs = append(msgs, map[string]string{"role": "assistant", "content": strings.Repeat("synthetic response. ", 1500)}, map[string]string{"role": "user", "content": "recent prompt"})
	}
	if history, _ := filepath.Glob(filepath.Join(home, "history", "*.jsonl")); len(history) == 0 || summary == "" {
		t.Fatal("no native compaction")
	}
}
