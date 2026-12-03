package opencode

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fixtureDB writes a minimal synthetic OpenCode database. Only the columns the
// reader uses exist, plus a credential table that must never be read.
func fixtureDB(t *testing.T, build func(add func(session, kind string, data any))) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{
		`CREATE TABLE session_v2 (id text PRIMARY KEY, directory text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL)`,
		`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`,
		`CREATE TABLE credential (id text PRIMARY KEY, value text NOT NULL)`,
		`INSERT INTO credential VALUES ('c1', 'sk-synthetic-secret')`,
		`INSERT INTO session_v2 VALUES ('ses_synthetic', '/synthetic/secret-project', 1790000000000, 1790000000000)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	seq := 0
	build(func(session, kind string, data any) {
		seq++
		raw, _ := json.Marshal(data)
		if _, err := db.Exec(`INSERT INTO session_message VALUES (?, ?, ?, ?, ?, ?, ?)`,
			fmt.Sprintf("msg_%04d", seq), session, kind, seq, 1790000000000+int64(seq)*1000, 0, string(raw)); err != nil {
			t.Fatal(err)
		}
	})
	return path
}

func TestReadDatabasePathContainingHash(t *testing.T) {
	path := fixtureDB(t, func(add func(string, string, any)) {
		add("ses_synthetic", "user", map[string]any{"text": "request"})
		add("ses_synthetic", "assistant", assistant("m", 0, 1, 1, 0, 0))
	})
	dir := filepath.Join(t.TempDir(), "project#one")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "opencode.db")
	if err := os.Rename(path, dest); err != nil {
		t.Fatal(err)
	}
	files, err := Discover(dest, nil, "")
	if err != nil || len(files) != 1 {
		t.Fatalf("discover files %#v err %v", files, err)
	}
	calls, err := Read(files[0])
	if err != nil || len(calls) != 1 || calls[0].Root != "ses_synthetic" {
		t.Fatalf("calls %#v err %v", calls, err)
	}
}

func assistant(model string, cost float64, input, output, read, write int64, content ...any) map[string]any {
	return map[string]any{
		"model":   map[string]any{"id": model, "providerID": "amazon-bedrock"},
		"content": content, "cost": cost, "finish": "tool-calls",
		"tokens": map[string]any{"input": input, "output": output, "reasoning": 0, "cache": map[string]any{"read": read, "write": write}},
	}
}

func TestReadRebuildsRequestsAndToolResults(t *testing.T) {
	path := fixtureDB(t, func(add func(string, string, any)) {
		add("ses_synthetic", "user", map[string]any{"text": "synthetic request"})
		add("ses_synthetic", "assistant", assistant("global.anthropic.claude-opus-5-5", 0.01, 5, 100, 0, 2000,
			map[string]any{"type": "reasoning", "text": "synthetic reasoning"},
			map[string]any{"type": "tool", "id": "call_1", "name": "read", "state": map[string]any{
				"status": "completed", "input": map[string]any{"filePath": "/synthetic/a.go"},
				"content": []any{map[string]any{"type": "text", "text": "synthetic file body"}}}}))
		add("ses_synthetic", "synthetic", map[string]any{"text": "injected note"})
		add("ses_synthetic", "assistant", assistant("global.anthropic.claude-opus-5-5", 0.02, 3, 50, 2000, 300,
			map[string]any{"type": "tool", "id": "call_2", "name": "bash", "state": map[string]any{
				"status": "error", "input": map[string]any{"command": "false"}, "error": "synthetic failure"}}))
		add("ses_synthetic", "compaction", map[string]any{"status": "completed", "summary": "synthetic summary", "recent": "recent turns"})
		add("ses_synthetic", "user", map[string]any{"text": "after compaction"})
		add("ses_synthetic", "assistant", assistant("global.anthropic.claude-opus-5-5", 0.03, 2, 10, 500, 100,
			map[string]any{"type": "text", "text": "done"}))
	})
	files, err := Discover(path, nil, "")
	if err != nil || len(files) != 1 {
		t.Fatalf("discover: %v %d", err, len(files))
	}
	if files[0].Project == "/synthetic/secret-project" || files[0].Agent != Agent {
		t.Fatalf("project not pseudonymous or agent missing: %#v", files[0])
	}
	if filtered, _ := Discover(path, nil, "no-such-project"); len(filtered) != 0 {
		t.Fatal("project filter ignored")
	}
	calls, err := Read(files[0])
	if err != nil || len(calls) != 3 {
		t.Fatalf("read: %v, %d calls", err, len(calls))
	}
	first := calls[0]
	if len(first.Messages) != 1 || first.Usage.Cache5m != 2000 || first.Usage.Input != 5 || first.RecordedCost != 0.01 || first.Provider != "amazon-bedrock" {
		t.Fatalf("first call: %#v", first)
	}
	second := calls[1].Messages
	if len(second) != 3 || second[1].Content[0]["type"] != "thinking" || second[1].Content[1]["name"] != "read" {
		t.Fatalf("second request shape: %#v", second)
	}
	results := second[2].Content
	if results[0]["type"] != "tool_result" || results[0]["content"] != "synthetic file body" {
		t.Fatalf("tool result not rebuilt: %#v", results)
	}
	if text, _ := results[1]["text"].(string); text != "<system-reminder>injected note</system-reminder>" {
		t.Fatalf("synthetic note must be a reminder, got %#v", results[1])
	}
	third := calls[2].Messages
	if len(third) != 1 || third[0].Content[0]["text"] != "synthetic summary\n\nrecent turns" || third[0].Content[1]["text"] != "after compaction" {
		t.Fatalf("compaction did not reset history: %#v", third)
	}
}

func TestErrorToolResultCarriesMessage(t *testing.T) {
	path := fixtureDB(t, func(add func(string, string, any)) {
		add("ses_synthetic", "user", map[string]any{"text": "go"})
		add("ses_synthetic", "assistant", assistant("m", 0, 1, 1, 0, 10,
			map[string]any{"type": "tool", "id": "call_e", "name": "bash", "state": map[string]any{"status": "error", "input": map[string]any{}, "error": "boom"}}))
		add("ses_synthetic", "user", map[string]any{"text": "next"})
		add("ses_synthetic", "assistant", assistant("m", 0, 1, 1, 10, 10, map[string]any{"type": "text", "text": "ok"}))
	})
	files, _ := Discover(path, nil, "")
	calls, err := Read(files[0])
	if err != nil || len(calls) != 2 {
		t.Fatal(err)
	}
	result := calls[1].Messages[2].Content[0]
	if result["is_error"] != true || result["content"] != "boom" {
		t.Fatalf("error result: %#v", result)
	}
}

func TestInferRatesRecoversLinearPrices(t *testing.T) {
	price := func(input, output, read, write int64) float64 {
		return (float64(input)*3 + float64(output)*15 + float64(read)*0.3 + float64(write)*3.75) / 1e6
	}
	tiered := func(input, output, read, write int64) float64 {
		base := price(input, output, read, write)
		if read > 150000 {
			return base * 2
		}
		return base
	}
	path := fixtureDB(t, func(add func(string, string, any)) {
		for i := int64(1); i <= 40; i++ {
			input, output, read, write := 10*i, 100+(i*37)%91, 5000*i*i, 300+(i*53)%97*40
			add("ses_synthetic", "assistant", assistant("synthetic-linear", price(input, output, read, write), input, output, read, write))
			add("ses_synthetic", "assistant", assistant("synthetic-tiered", tiered(input, output, read, write), input, output, read, write))
			add("ses_synthetic", "assistant", assistant("synthetic-nowrite", price(input, output, read, 0), input, output, read, 0))
		}
		for i := int64(1); i <= 5; i++ {
			add("ses_synthetic", "assistant", assistant("synthetic-rare", price(i, i, i, i), i, i, i, i))
		}
	})
	rates, err := InferRates(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]InferredRate{}
	for _, rate := range rates {
		found[rate.Model] = rate
	}
	linear, ok := found["synthetic-linear"]
	if !ok || math.Abs(linear.Price.Input-3) > 1e-4 || math.Abs(linear.Price.Output-15) > 1e-4 ||
		math.Abs(linear.Price.CacheRead-0.3) > 1e-4 || math.Abs(*linear.Price.CacheWrite-3.75) > 1e-4 {
		t.Fatalf("linear prices not recovered: %#v", linear)
	}
	if _, ok := found["synthetic-tiered"]; ok {
		t.Fatal("tiered prices must not fit one linear price")
	}
	if _, ok := found["synthetic-rare"]; ok {
		t.Fatal("too few calls must stay unpriced")
	}
	if noWrite := found["synthetic-nowrite"]; *noWrite.Price.CacheWrite != noWrite.Price.Input {
		t.Fatalf("models without cache writes charge input for an uncached prefix: %#v", noWrite)
	}
}

func TestInferRatesSkipsMalformedJSON(t *testing.T) {
	path := fixtureDB(t, func(add func(string, string, any)) {
		for i := int64(1); i <= 25; i++ {
			add("ses_synthetic", "assistant", assistant("synthetic", float64(i)*3/1e6, i, 0, 0, 0))
		}
	})
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO session_message VALUES ('bad', 'ses_synthetic', 'assistant', 100, 1790000001000, 0, '{')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	rates, err := InferRates(path, nil)
	if err != nil || len(rates) != 1 || rates[0].Model != "synthetic" || rates[0].Calls != 25 || math.Abs(rates[0].Price.Input-3) > 1e-6 {
		t.Fatalf("valid rows must still infer prices: rates=%+v err=%v", rates, err)
	}
}

func TestDiscoverHonoursSince(t *testing.T) {
	path := fixtureDB(t, func(func(string, string, any)) {})
	later := time.UnixMilli(1790000000001)
	if files, _ := Discover(path, &later, ""); len(files) != 0 {
		t.Fatal("since filter ignored")
	}
}
