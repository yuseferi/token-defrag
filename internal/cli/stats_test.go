package cli

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/opencode"
)

// statsFixture writes a ledger under a fresh TOKENDEFRAG_HOME and a synthetic
// OpenCode database whose second call is the rewritten one.
func statsFixture(t *testing.T, withThread bool) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	at := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	dbPath := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const model = `{"providerID":"anthropic","id":"claude-sonnet-4-5"}`
	for _, statement := range []string{
		`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`,
		fmt.Sprintf(`INSERT INTO session_message VALUES ('a1', 'ses_cli', 'assistant', 1, %d, 0, '{"model":%s,"tokens":{"input":10,"output":20,"cache":{"read":0,"write":1000}}}')`, at.Add(-30*time.Second).UnixMilli(), model),
		fmt.Sprintf(`INSERT INTO session_message VALUES ('a2', 'ses_cli', 'assistant', 2, %d, 0, '{"model":%s,"tokens":{"input":5,"output":50,"cache":{"read":1000,"write":200}}}')`, at.Add(3*time.Millisecond).UnixMilli(), model),
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	thread := ""
	if withThread {
		thread = fmt.Sprintf(`"thread":%q,`, opencode.SessionKey("ses_cli"))
	}
	record := fmt.Sprintf(`{"agent":"opencode","session":"x",%s"model":"claude-sonnet-4-5","t":%q,"live":true,"approx_tokens_saved":500}`+"\n", thread, at.Format(time.RFC3339Nano))
	if err := os.MkdirAll(filepath.Join(home, "stats"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "stats", "ledger.jsonl"), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	return dbPath
}

func TestStatsPricesOpenCodeRewritesFromItsDatabase(t *testing.T) {
	db := statsFixture(t, true)
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"stats", "--since", "1d", "--opencode-db", db}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	for _, want := range []string{"provider-reported tokens from OpenCode's database for 1 of 1 rewrites", "List-price comparison (1 priced rewrites)"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("missing %q:\n%s", want, stdout.String())
		}
	}
	if stderr.Len() != 0 || strings.Contains(stdout.String(), "ses_cli") {
		t.Fatalf("unexpected stderr or leaked session ID: %q\n%s", stderr.String(), stdout.String())
	}

	stdout.Reset()
	if code := Main([]string{"stats", "--since", "1d", "--opencode-db", db, "--prices", filepath.Join(t.TempDir(), "missing.yaml")}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stderr.String(), "OpenCode usage not read") || !strings.Contains(stdout.String(), "Usage is not visible") {
		t.Fatalf("a bad price table must warn and fall back: %d %q\n%s", code, stderr.String(), stdout.String())
	}
}

func TestStatsReportsFailedPriceInference(t *testing.T) {
	db := statsFixture(t, true)
	saved := inferRates
	t.Cleanup(func() { inferRates = saved })
	inferRates = func(string, *time.Time) ([]opencode.InferredRate, error) { return nil, errors.New("synthetic failure") }
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"stats", "--since", "1d", "--opencode-db", db}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stderr.String(), "OpenCode price inference failed") ||
		!strings.Contains(stdout.String(), "List-price comparison (1 priced rewrites)") {
		t.Fatalf("listed models must stay priced and the failure must be reported: %d %q\n%s", code, stderr.String(), stdout.String())
	}
}

func TestStatsSkipsTheDatabaseWithoutJoinableRewrites(t *testing.T) {
	db := statsFixture(t, false)
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"stats", "--since", "1d", "--opencode-db", db, "--prices", filepath.Join(t.TempDir(), "missing.yaml")}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("records without a thread must not read prices or the database: %d %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Usage is not visible") {
		t.Fatalf("unexpected output:\n%s", stdout.String())
	}
}
