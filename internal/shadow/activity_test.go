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
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(0)
}
