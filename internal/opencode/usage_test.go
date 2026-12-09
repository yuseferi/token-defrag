package opencode

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStepsReadsOnlySelectedSessionsAndSurvivesBadRows(t *testing.T) {
	path := fixtureDB(t, func(add func(session, kind string, data any)) {
		add("ses_synthetic", "user", map[string]any{"text": "synthetic prompt"})
		add("ses_synthetic", "assistant", map[string]any{"model": map[string]any{"providerID": "test", "id": "claude-test"},
			"tokens": map[string]any{"input": 3, "output": 4, "reasoning": 1, "cache": map[string]any{"read": 100, "write": 20}}})
		// Wrong-typed values read as zero instead of failing the scan.
		add("ses_synthetic", "assistant", map[string]any{"model": map[string]any{"id": "claude-test"}, "time": map[string]any{"completed": 1790000003500},
			"tokens": map[string]any{"input": "many", "output": 7, "cache": map[string]any{"read": "x", "write": 0}}})
		add("ses_synthetic", "compaction", map[string]any{"summary": "synthetic summary"})
		add("ses_synthetic", "assistant", map[string]any{"model": map[string]any{"id": "claude-test"},
			"tokens": map[string]any{"input": 0, "output": 0, "cache": map[string]any{"read": 0, "write": 0}}})
		add("ses_synthetic", "assistant", map[string]any{"model": map[string]any{"providerID": 7, "id": "claude-test"}, "tokens": "not an object"})
		add("ses_other", "assistant", map[string]any{"model": map[string]any{"providerID": "test", "id": "claude-test"},
			"tokens": map[string]any{"input": 9, "output": 9, "cache": map[string]any{"read": 9, "write": 9}}})
	})
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO session_message VALUES ('bad', 'ses_synthetic', 'assistant', 99, 1790000099000, 0, '{')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	key := SessionKey("ses_synthetic")
	steps, err := Steps(path, time.UnixMilli(0), map[string]bool{key: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 {
		t.Fatalf("only the selected session must be read: %v", steps)
	}
	got := steps[key]
	if len(got) != 4 {
		t.Fatalf("expected two calls, a compaction, and an aborted call, got %+v", got)
	}
	if s := got[0]; s.Provider != "test" || s.Model != "claude-test" || s.Usage.Input != 3 || s.Usage.Output != 5 ||
		s.Usage.CacheRead != 100 || s.Usage.Cache5m != 20 || s.Reset || !s.Completed.IsZero() || !s.At.Equal(time.UnixMilli(1790000002000)) {
		t.Fatalf("incorrect first call: %+v", s)
	}
	if s := got[1]; !s.Completed.Equal(time.UnixMilli(1790000003500)) || s.Provider != "" || s.Usage.Input != 0 || s.Usage.Output != 7 || s.Usage.CacheRead != 0 {
		t.Fatalf("wrong-typed values must read as zero: %+v", s)
	}
	if !got[2].Reset {
		t.Fatalf("compaction must be a reset marker: %+v", got[2])
	}
	if !got[3].NoUsage() || got[3].Reset || got[0].NoUsage() {
		t.Fatalf("an aborted call must be kept without usage: %+v", got[3])
	}
	encoded, _ := json.Marshal(steps)
	for _, leaked := range []string{"ses_synthetic", "synthetic prompt", "synthetic summary", "sk-synthetic-secret"} {
		if strings.Contains(string(encoded), leaked) {
			t.Fatalf("steps leaked %q: %s", leaked, encoded)
		}
	}
}

func TestStepsReportsAMissingTableAndSkipsEmptyKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE message (id text)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Steps(path, time.Time{}, map[string]bool{"k": true}); err == nil {
		t.Fatal("a database without session_message must be an error")
	}
	if steps, err := Steps(filepath.Join(t.TempDir(), "missing.db"), time.Time{}, nil); err != nil || len(steps) != 0 {
		t.Fatalf("no keys must not open the database: %v %v", steps, err)
	}
}
