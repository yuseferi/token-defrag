package eval

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/pricing"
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
	results, err := Execute(context.Background(), Options{Tasks: tasks, Agent: ScriptedAgent{}, Upstream: api.URL,
		Prices: prices(t), Attempts: 1, Out: out, Mock: api})
	if err != nil {
		t.Fatal(err)
	}
	if len(results.Runs) != 6 {
		t.Fatalf("expected 6 runs, got %d", len(results.Runs))
	}
	costs := map[string]map[string]Run{}
	for _, run := range results.Runs {
		if !run.Passed || run.Error != "" {
			t.Fatalf("%s/%s failed: %s", run.Task, run.Variant, run.Error)
		}
		if run.Variant == Baseline && run.Rewritten != 0 {
			t.Fatalf("baseline %s was rewritten", run.Task)
		}
		if costs[run.Task] == nil {
			costs[run.Task] = map[string]Run{}
		}
		costs[run.Task][run.Variant] = run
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

func TestRealRunsNeedABudget(t *testing.T) {
	_, err := Execute(context.Background(), Options{Agent: ClaudeAgent{}, Upstream: "https://api.example.invalid"})
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("expected a budget error, got %v", err)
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
	t.Setenv("ANTHROPIC_API_KEY", "sk-personal")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1")
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "token")
	for _, entry := range cleanEnv() {
		if strings.HasPrefix(entry, "ANTHROPIC_") || strings.HasPrefix(entry, "CLAUDE_") || strings.HasPrefix(entry, "AWS_BEARER_TOKEN_BEDROCK") {
			t.Fatalf("leaked %s", strings.SplitN(entry, "=", 2)[0])
		}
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
