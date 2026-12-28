package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/yuseferi/token-defrag/internal/eval"
	"github.com/yuseferi/token-defrag/internal/proxy"
)

func runEval(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || (args[0] != "run" && args[0] != "report") {
		return fmt.Errorf("usage: tokendefrag eval run|report [flags]")
	}
	flags := flag.NewFlagSet("eval "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	tasksDir := flags.String("tasks", "eval/tasks", "task directory")
	only := flags.String("task", "", "comma-separated task names (default all)")
	attempts := flags.Int("attempts", 2, "attempts per task and variant")
	budget := flags.Float64("budget", 0, "stop once this many USD have been billed (required for real runs)")
	out := flags.String("out", "eval-results", "output directory")
	mock := flags.Bool("mock", false, "run offline against the mock model API")
	agentName := flags.String("agent", "", "claude, or scripted (the default with --mock)")
	model := flags.String("model", "claude-sonnet-5-5", "model for Claude Code")
	claude := flags.String("claude", "claude", "Claude Code executable")
	upstream := flags.String("upstream", proxy.DefaultUpstream, "model API base URL")
	yes := flags.Bool("yes", false, "confirm that a real run spends API credit")
	simulate := flags.String("simulate-as", "", "use this model's prices for planning and simulated cost (local backends, flat-rate plans)")
	threshold := flags.Int64("threshold", 0, "context size that also triggers a warm-cache summary (default 0: only after the cache expires)")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if args[0] == "report" {
		data, err := os.ReadFile(filepath.Join(*out, "results.json"))
		if err != nil {
			return fmt.Errorf("no results in %s", *out)
		}
		var results eval.Results
		if err := json.Unmarshal(data, &results); err != nil {
			return err
		}
		return eval.WriteMarkdown(stdout, results, results.Agent == "scripted" && results.Simulated == "")
	}
	var names []string
	if *only != "" {
		names = strings.Split(*only, ",")
	}
	tasks, err := eval.LoadTasks(*tasksDir, names)
	if err != nil {
		return err
	}
	table, err := loadPrices("")
	if err != nil {
		return err
	}
	options := eval.Options{Tasks: tasks, Prices: table, Attempts: *attempts, BudgetUSD: *budget, Out: *out, Log: stdout, Threshold: *threshold}
	if *mock {
		api, err := eval.StartMockAPI()
		if err != nil {
			return err
		}
		defer api.Close()
		options.Mock, options.Upstream, options.Agent = api, api.URL, eval.ScriptedAgent{}
		if *agentName == "claude" {
			// Real Claude Code against the mock model: checks the agent wiring for free.
			options.Agent = eval.ClaudeAgent{Binary: *claude, APIKey: "sk-mock", Model: *model}
		}
	} else if *simulate != "" {
		// A local backend (for example Ollama) or a flat-rate plan (for
		// example OpenCode Go) uses simulated pricing for planning and reporting.
		// A gateway token comes from TOKENDEFRAG_EVAL_AUTH_TOKEN.
		options.Upstream, options.SimulateAs = *upstream, *simulate
		options.Agent = eval.ClaudeAgent{Binary: *claude, APIKey: "local", AuthToken: os.Getenv("TOKENDEFRAG_EVAL_AUTH_TOKEN"), Model: *model}
	} else {
		key := os.Getenv("TOKENDEFRAG_EVAL_API_KEY")
		switch {
		case key == "":
			return fmt.Errorf("set TOKENDEFRAG_EVAL_API_KEY to the API key the eval may spend; saved logins are never used")
		case *budget <= 0:
			return fmt.Errorf("--budget is required for a real run, for example --budget 5")
		case !*yes:
			return fmt.Errorf("this runs %d tasks x 2 variants x %d attempts against %s and spends up to $%.2f; add --yes to confirm",
				len(tasks), *attempts, *upstream, *budget)
		}
		options.Upstream = *upstream
		options.Agent = eval.ClaudeAgent{Binary: *claude, APIKey: key, Model: *model}
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	results, err := eval.Execute(ctx, options)
	if err != nil {
		return err
	}
	data, _ := json.MarshalIndent(results, "", "  ")
	if err := os.WriteFile(filepath.Join(*out, "results.json"), append(data, '\n'), 0o644); err != nil {
		return err
	}
	report, err := os.Create(filepath.Join(*out, "REPORT.md"))
	if err != nil {
		return err
	}
	defer report.Close()
	if err := eval.WriteMarkdown(report, results, *mock); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\nWrote %s and %s\n", filepath.Join(*out, "REPORT.md"), filepath.Join(*out, "results.json"))
	return eval.WriteMarkdown(stdout, results, *mock)
}
