package eval

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/shadow"
)

func prices(t *testing.T) *pricing.Table {
	t.Helper()
	table, err := pricing.LoadFile("../../prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return table
}

func TestMockEvalRunsBothVariantsAndRewritesOnlyTheTreatment(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the task suite against the mock model")
	}
	tasks, err := LoadTasks("../../eval/tasks", []string{"quick-fix", "noisy-build", "json-report"})
	if err != nil {
		t.Fatal(err)
	}
	api, err := StartMockAPI()
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	out := t.TempDir()
	table := prices(t)
	results, err := Execute(context.Background(), Options{Tasks: tasks, Agent: ScriptedAgent{}, Upstream: api.URL,
		Prices: table, Attempts: 1, Out: out, Mock: api})
	if err != nil {
		t.Fatal(err)
	}
	if len(results.Runs) != 6 {
		t.Fatalf("expected 6 runs, got %d", len(results.Runs))
	}
	costs := map[string]map[string]Run{}
	var totalObserved float64
	for _, run := range results.Runs {
		if !run.Passed || run.Error != "" {
			t.Fatalf("%s/%s failed: %s", run.Task, run.Variant, run.Error)
		}
		if run.Seconds <= 0 {
			t.Errorf("%s/%s has no elapsed time: %v", run.Task, run.Variant, run.Seconds)
		}
		if run.Variant == Baseline && run.Rewritten != 0 {
			t.Fatalf("baseline %s was rewritten", run.Task)
		}
		ledger := filepath.Join(out, "runs", run.Task, run.Variant+"-1", "home", "stats", "ledger.jsonl")
		observed := priceLedgerUsage(t, table, ledger)
		if math.Abs(run.CostUSD-observed) > 1e-9 {
			t.Errorf("%s/%s cost = %.6f, want observed cost %.6f", run.Task, run.Variant, run.CostUSD, observed)
		}
		totalObserved += observed
		if costs[run.Task] == nil {
			costs[run.Task] = map[string]Run{}
		}
		costs[run.Task][run.Variant] = run
	}
	if math.Abs(results.Spent-totalObserved) > 1e-9 {
		t.Errorf("budget spent = %.6f, want observed cost %.6f", results.Spent, totalObserved)
	}
	for _, task := range []string{"noisy-build", "json-report"} {
		base, td := costs[task][Baseline], costs[task][TokenDefrag]
		if td.Rewritten == 0 || td.CostUSD >= base.CostUSD {
			t.Fatalf("%s: treatment should be rewritten and cheaper: %+v vs %+v", task, td, base)
		}
	}
	quick := costs["quick-fix"]
	if quick[TokenDefrag].Rewritten != 0 || quick[TokenDefrag].CostUSD != quick[Baseline].CostUSD {
		t.Fatalf("a short session must be left alone: %+v vs %+v", quick[TokenDefrag], quick[Baseline])
	}
	matches, _ := filepath.Glob(filepath.Join(out, "runs", "noisy-build", "tokendefrag-1", "home", "condensed", "*.txt"))
	if len(matches) == 0 {
		t.Fatal("trimmed build output was not stored for recovery")
	}
	var report strings.Builder
	if err := WriteMarkdown(&report, results, true); err != nil || !strings.Contains(report.String(), "| **All** |") {
		t.Fatalf("report: %v\n%s", err, report.String())
	}
}

func priceLedgerUsage(t *testing.T, table *pricing.Table, path string) float64 {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	var total float64
	for {
		var record shadow.Record
		if err := decoder.Decode(&record); err == io.EOF {
			return total
		} else if err != nil {
			t.Fatal(err)
		}
		if record.Usage == nil {
			continue
		}
		cost, known := table.Price(record.Model, *record.Usage)
		if !known {
			t.Fatalf("no price for model %q", record.Model)
		}
		total += cost.Total()
	}
}

func TestRealRunsNeedABudget(t *testing.T) {
	_, err := Execute(context.Background(), Options{Agent: ClaudeAgent{}, Upstream: "https://api.example.invalid"})
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("expected a budget error, got %v", err)
	}
}

func TestUnpricedBackendCanRewriteWithSimulatedRates(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a task against the mock API")
	}
	// The mock wire model is deliberately absent from this table.
	table, err := pricing.Load(strings.NewReader(`version: 1
provider: anthropic
as_of: "2026-11-29"
currency: USD
cache_write: {five_minute_multiplier: 1.25, one_hour_multiplier: 2}
models: {simulated: {input: 3, output: 15, cache_read: 0.30}}
`))
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := LoadTasks("../../eval/tasks", []string{"noisy-build"})
	if err != nil {
		t.Fatal(err)
	}
	api, err := StartMockAPI()
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	options := Options{Tasks: tasks, Mock: api, Agent: ScriptedAgent{}, Upstream: api.URL, Prices: table,
		Out: t.TempDir(), Attempts: 1, SimulateAs: "missing"}
	if _, err := Execute(context.Background(), options); err == nil {
		t.Fatal("unknown simulation price must fail before running tasks")
	}
	options.SimulateAs = "simulated"
	results, err := Execute(context.Background(), options)
	if err != nil || len(results.Runs) != 2 {
		t.Fatalf("pair did not complete: %v, %d runs", err, len(results.Runs))
	}
	base, live := results.Runs[0], results.Runs[1]
	if !base.Passed || !live.Passed || base.Rewritten != 0 || live.Rewritten == 0 || live.CostUSD <= 0 || results.Spent != 0 {
		t.Fatalf("expected simulated rewrites but no real priced spend: %+v", results)
	}
}

func TestBudgetStopsTheRun(t *testing.T) {
	tasks, err := LoadTasks("../../eval/tasks", []string{"quick-fix"})
	if err != nil {
		t.Fatal(err)
	}
	api, err := StartMockAPI()
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	results, err := Execute(context.Background(), Options{Tasks: tasks, Agent: ScriptedAgent{}, Upstream: api.URL,
		Prices: prices(t), Attempts: 3, BudgetUSD: 0.0001, Out: t.TempDir(), Mock: api})
	if err != nil {
		t.Fatal(err)
	}
	if results.Stopped == "" || len(results.Runs) >= 6 {
		t.Fatalf("budget did not stop the run: %d runs, stopped=%q", len(results.Runs), results.Stopped)
	}
}

func TestCleanEnvDropsOtherCredentials(t *testing.T) {
	for _, name := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_USE_BEDROCK", "TOKENDEFRAG_EVAL_API_KEY", "AWS_BEARER_TOKEN_BEDROCK", "AWS_SECRET_ACCESS_KEY", "GITHUB_TOKEN", "GH_TOKEN", "OPENAI_API_KEY", "XDG_SECRET"} {
		t.Setenv(name, "secret")
	}
	for _, name := range []string{"PATH", "HOME", "GOCACHE", "LC_TIME", "XDG_CONFIG_HOME", "NODE_EXTRA_CA_CERTS", "https_proxy"} {
		t.Setenv(name, "allowed")
	}
	got := make(map[string]string)
	for _, entry := range cleanEnv() {
		name, value, _ := strings.Cut(entry, "=")
		got[name] = value
	}
	for _, name := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_USE_BEDROCK", "TOKENDEFRAG_EVAL_API_KEY", "AWS_BEARER_TOKEN_BEDROCK", "AWS_SECRET_ACCESS_KEY", "GITHUB_TOKEN", "GH_TOKEN", "OPENAI_API_KEY", "XDG_SECRET"} {
		if _, ok := got[name]; ok {
			t.Errorf("leaked %s", name)
		}
	}
	for _, name := range []string{"PATH", "HOME", "GOCACHE", "LC_TIME", "XDG_CONFIG_HOME", "NODE_EXTRA_CA_CERTS", "https_proxy"} {
		if got[name] != "allowed" {
			t.Errorf("missing or changed %s", name)
		}
	}
}

func TestRunOneRecordsElapsedTimeOnEarlyError(t *testing.T) {
	run := runOne(context.Background(), Options{Out: t.TempDir()}, Task{Name: "../unsafe"}, Baseline, 1, nil, nil)
	if run.Error != "unsafe task name" || run.Seconds <= 0 {
		t.Fatalf("expected a timed error, got %+v", run)
	}
}

func TestCacheMeterPricesSharedPrefixAsReads(t *testing.T) {
	meter := &CacheMeter{Prices: prices(t), Model: "claude-sonnet-5-5"}
	first := `{"system":"s","messages":[{"role":"user","content":"start"}]}`
	second := `{"system":"s","messages":[{"role":"user","content":"start"},{"role":"assistant","content":"ok"},{"role":"user","content":"next"}]}`
	meter.Record([]byte(first), &pricing.Usage{Input: 1000, Output: 10})
	meter.Record([]byte(second), &pricing.Usage{Input: 2000, Output: 10})
	run := meter.totals()
	if run.Requests != 2 || run.Prompt != 3000 || run.CacheRead <= 0 || run.CacheRead >= 2000 {
		t.Fatalf("unexpected meter totals: %+v", run)
	}
}

func TestUnsafeTaskNamesAreRejected(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "bad")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "task.yaml"), []byte("name: ../escape\nprompts: [x]\ncheck: \"true\"\n"), 0o644)
	if _, err := LoadTasks(root, nil); err == nil {
		t.Fatal("a task name with ../ was accepted")
	}
}

func TestTaskCommandsGetNoCredentials(t *testing.T) {
	t.Setenv("TOKENDEFRAG_EVAL_API_KEY", "sk-should-not-leak")
	t.Setenv("ANTHROPIC_API_KEY", "sk-also-not")
	output, failed := runShell(context.Background(), Task{Dir: t.TempDir()}, t.TempDir(), "env")
	if failed || strings.Contains(output, "sk-should-not-leak") || strings.Contains(output, "sk-also-not") {
		t.Fatalf("task environment leaked a credential:\n%s", output)
	}
}

func TestProviderRefusalsAreRecognised(t *testing.T) {
	limit := []byte(`{"type":"result","is_error":true,"api_error_status":429,"result":"API Error: Request rejected (429) · usage limit reached"}`)
	var refused *ProviderError
	if err := providerError(limit); !errors.As(err, &refused) || refused.Status != 429 || !strings.Contains(refused.Message, "usage limit") {
		t.Fatalf("429 not recognised: %v", err)
	}
	for _, ok := range []string{`{"api_error_status":null}`, `{"api_error_status":500}`, `{"subtype":"success"}`} {
		if err := providerError([]byte(ok)); err != nil {
			t.Fatalf("%s is not a refusal: %v", ok, err)
		}
	}
}

func TestRefusedRunStopsTheEvalAndIsNotScored(t *testing.T) {
	tasks, err := LoadTasks("../../eval/tasks", []string{"quick-fix"})
	if err != nil {
		t.Fatal(err)
	}
	out := Options{Tasks: tasks, Agent: refusingAgent{}, Upstream: "http://127.0.0.1:1", Prices: prices(t), Attempts: 2, Out: t.TempDir(), SimulateAs: "claude-sonnet-5-5"}
	results, err := Execute(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	if len(results.Runs) != 0 || !strings.Contains(results.Stopped, "refused requests") {
		t.Fatalf("a refusal must stop the eval without scoring: %d runs, stopped=%q", len(results.Runs), results.Stopped)
	}
}

type refusingAgent struct{}

func (refusingAgent) Name() string { return "refusing" }
func (refusingAgent) Run(context.Context, Task, string, string, io.Writer) error {
	return &ProviderError{Status: 429, Message: "usage limit reached"}
}
