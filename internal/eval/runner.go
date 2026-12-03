package eval

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/proxy"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/shadow"
)

// Variants of every task.
const (
	Baseline    = "baseline"
	TokenDefrag = "tokendefrag"
)

// Options configure a run.
type Options struct {
	Tasks    []Task
	Agent    Agent
	Upstream string
	Prices   *pricing.Table
	Attempts int
	// BudgetUSD stops the whole run once this much has been billed. Zero
	// means no limit, which is only allowed against the mock API.
	BudgetUSD float64
	Out       string
	Log       io.Writer
	// Mock is the offline API to script per task, when running offline.
	Mock *MockAPI
	// SimulateAs selects the price model for rewrite decisions and the
	// simulated cache meter. A hosted upstream may still consume allowance.
	SimulateAs string
	// Threshold overrides the context size that triggers an old-turn summary,
	// for models whose context window is smaller than the default 200k.
	Threshold int64
}

// Run is one task attempt in one variant.
type Run struct {
	Task      string  `json:"task"`
	Variant   string  `json:"variant"`
	Attempt   int     `json:"attempt"`
	Passed    bool    `json:"passed"`
	CostUSD   float64 `json:"cost_usd"`
	Requests  int     `json:"requests"`
	Prompt    int64   `json:"prompt_tokens"`
	CacheRead int64   `json:"cache_read_tokens"`
	Output    int64   `json:"output_tokens"`
	Rewritten int     `json:"rewritten_requests"`
	Fallbacks int     `json:"fallbacks"`
	Error     string  `json:"error,omitempty"`
	Seconds   float64 `json:"seconds"`
	// Refused is set when the model API refused requests (usage limit, spent
	// budget, bad credentials). The run is kept for the record but never scored.
	Refused bool `json:"refused,omitempty"`
}

// Results is everything a run produced.
type Results struct {
	Schema  string    `json:"schema"`
	Agent   string    `json:"agent"`
	Started time.Time `json:"started"`
	Budget  float64   `json:"budget_usd"`
	// Simulated names the model whose prices and prompt caching were
	// simulated over the real requests, when the backend was local.
	Simulated string  `json:"simulated_as,omitempty"`
	Threshold int64   `json:"threshold_tokens,omitempty"`
	Model     string  `json:"model,omitempty"`
	Spent     float64 `json:"spent_usd"`
	Stopped   string  `json:"stopped,omitempty"`
	Runs      []Run   `json:"runs"`
	Attempts  int     `json:"attempts"`
}

// Execute runs every task, alternating variants attempt by attempt so drift
// in the provider affects both alike.
func Execute(ctx context.Context, options Options) (Results, error) {
	if options.SimulateAs != "" {
		if price, _, ok := options.Prices.Lookup(options.SimulateAs); !ok || price.Input <= 0 {
			return Results{}, fmt.Errorf("no input price for simulated model %q", options.SimulateAs)
		}
	}
	if options.BudgetUSD <= 0 && options.Mock == nil && options.SimulateAs == "" {
		return Results{}, fmt.Errorf("a budget is required for runs against a real model API")
	}
	if options.Attempts <= 0 {
		options.Attempts = 2
	}
	if options.Log == nil {
		options.Log = io.Discard
	}
	results := Results{Schema: "tokendefrag.eval.v1", Agent: options.Agent.Name(), Started: time.Now().UTC(),
		Budget: options.BudgetUSD, Attempts: options.Attempts, Simulated: options.SimulateAs, Threshold: options.Threshold}
	if agent, ok := options.Agent.(ClaudeAgent); ok {
		results.Model = agent.Model
	}
	var mu sync.Mutex
	spent := 0.0
	unpriced, denied := false, false
	// allow reserves a request's worst case before it is sent: its whole
	// prompt as a cache write plus its full max_tokens of output. A request
	// whose usage cannot be priced stops the run, since the budget could no
	// longer be enforced.
	allow := func(body []byte) bool {
		mu.Lock()
		defer mu.Unlock()
		if options.BudgetUSD <= 0 {
			return true
		}
		if unpriced || spent+worstCase(options.Prices, body) > options.BudgetUSD {
			denied = true
			return false
		}
		return true
	}
	exhausted := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return options.BudgetUSD > 0 && (unpriced || denied || spent >= options.BudgetUSD)
	}
	for _, task := range options.Tasks {
		for attempt := 1; attempt <= options.Attempts; attempt++ {
			for _, variant := range []string{Baseline, TokenDefrag} {
				if exhausted() {
					results.Stopped = "budget reached"
					results.Spent = spent
					return results, nil
				}
				run := runOne(ctx, options, task, variant, attempt, allow, func(record shadow.Record) {
					mu.Lock()
					defer mu.Unlock()
					if record.Usage == nil {
						return
					}
					if !record.Priced {
						unpriced = true
						return
					}
					spent += observedCost(record)
				})
				fmt.Fprintf(options.Log, "%-18s %-12s #%d  passed=%-5t cost=$%.4f requests=%d rewritten=%d\n",
					task.Name, variant, attempt, run.Passed, run.CostUSD, run.Requests, run.Rewritten)
				if run.Refused {
					// Everything after a refusal would fail the same way and
					// look like a result, so stop and drop the unscored run.
					results.Stopped = "the model API refused requests: " + run.Error
					results.Spent = spent
					return results, nil
				}
				results.Runs = append(results.Runs, run)
			}
		}
	}
	results.Spent = spent
	return results, nil
}

func runOne(ctx context.Context, options Options, task Task, variant string, attempt int, allow func([]byte) bool, charge func(shadow.Record)) (run Run) {
	run = Run{Task: task.Name, Variant: variant, Attempt: attempt}
	started := time.Now()
	defer func() { run.Seconds = time.Since(started).Seconds() }()
	root, err := filepath.Abs(filepath.Join(options.Out, "runs"))
	if err != nil {
		run.Error = err.Error()
		return run
	}
	dir := filepath.Join(root, task.Name, fmt.Sprintf("%s-%d", variant, attempt))
	if !validName.MatchString(task.Name) || !strings.HasPrefix(dir, root+string(filepath.Separator)) {
		run.Error = "unsafe task name"
		return run
	}
	_ = os.RemoveAll(dir)
	// Run directories hold agent logs with prompts and replies: owner only.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		run.Error = err.Error()
		return run
	}
	_ = os.Chmod(filepath.Join(options.Out), 0o700)
	_ = os.Chmod(root, 0o700)
	workdir := filepath.Join(dir, "repo")
	home := filepath.Join(dir, "home")
	if err := copyTree(filepath.Join(task.Dir, "repo"), workdir); err != nil {
		run.Error = "copy: " + err.Error()
		return run
	}
	logFile, err := os.OpenFile(filepath.Join(dir, "agent.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		run.Error = err.Error()
		return run
	}
	defer logFile.Close()
	if task.Setup != "" {
		if output, failed := runShell(ctx, task, workdir, task.Setup); failed {
			run.Error = "setup failed"
			fmt.Fprintln(logFile, output)
			return run
		}
	}
	_ = exec.Command("git", "-C", workdir, "init", "-q").Run()
	_ = exec.Command("git", "-C", workdir, "-c", "user.name=eval", "-c", "user.email=eval@example.invalid", "add", "-A").Run()
	_ = exec.Command("git", "-C", workdir, "-c", "user.name=eval", "-c", "user.email=eval@example.invalid", "commit", "-qm", "start").Run()

	// Each run has its own TokenDefrag home: its own ledger and stored originals.
	previousHome, hadHome := os.LookupEnv("TOKENDEFRAG_HOME")
	_ = os.Setenv("TOKENDEFRAG_HOME", home)
	defer func() {
		if hadHome {
			_ = os.Setenv("TOKENDEFRAG_HOME", previousHome)
		} else {
			_ = os.Unsetenv("TOKENDEFRAG_HOME")
		}
	}()
	config := rules.DefaultConfig()
	if options.Threshold > 0 {
		config.ThresholdTokens = options.Threshold
		config.ColdTriggerTokens = min(config.ColdTriggerTokens, options.Threshold*3/4)
		config.KeepRecentTokens = min(config.KeepRecentTokens, options.Threshold/2)
	}
	var engine *shadow.Engine
	if variant == TokenDefrag {
		engine = shadow.NewLive(options.Prices, config)
	} else {
		engine = shadow.New(options.Prices, config)
	}
	engine.OnRecord(charge)
	if options.Mock != nil {
		options.Mock.Use(task)
	}
	var meter *CacheMeter
	proxyOptions := proxy.Options{Upstream: options.Upstream, Engine: engine, Live: variant == TokenDefrag, Allow: allow}
	if options.SimulateAs != "" {
		engine.SimulatePlanningAs(options.SimulateAs)
		meter = &CacheMeter{Prices: options.Prices, Model: options.SimulateAs}
		proxyOptions.Meter = meter.Record
	}
	server, err := proxy.Start(proxyOptions)
	if err != nil {
		run.Error = err.Error()
		return run
	}
	if err := options.Agent.Run(ctx, task, workdir, server.URL, logFile); err != nil {
		run.Error = err.Error()
		var refused *ProviderError
		run.Refused = errors.As(err, &refused)
	}
	_ = server.Close()
	_, failed := runShell(ctx, task, workdir, task.Check)
	run.Passed = !failed
	collect(&run, engine.LedgerPath())
	if meter != nil {
		simulated := meter.totals()
		run.CostUSD, run.Requests, run.Prompt, run.CacheRead, run.Output = simulated.CostUSD, simulated.Requests, simulated.Prompt, simulated.CacheRead, simulated.Output
	}
	return run
}

// worstCase prices a request as if its whole prompt were written to the cache
// and it produced max_tokens of output. Unknown models cost the budget in full.
func worstCase(prices *pricing.Table, body []byte) float64 {
	var request struct {
		Model     string `json:"model"`
		MaxTokens int64  `json:"max_tokens"`
	}
	if json.Unmarshal(body, &request) != nil {
		return 0
	}
	cost, ok := prices.Price(request.Model, pricing.Usage{Cache1h: int64(len(body)/3) + 1, Output: max(request.MaxTokens, 4096)})
	if !ok {
		return math.Inf(1)
	}
	return cost.Total()
}

// A live record prices the request that actually went upstream in AfterUSD.
// For every other record, AfterUSD is the hypothetical cost.
func observedCost(record shadow.Record) float64 {
	if record.Live {
		return record.AfterUSD
	}
	return record.BeforeUSD
}

func collect(run *Run, ledger string) {
	file, err := os.Open(ledger)
	if err != nil {
		return
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	for scanner.Scan() {
		var record shadow.Record
		if json.Unmarshal(scanner.Bytes(), &record) != nil || record.Usage == nil {
			continue
		}
		run.Requests++
		run.CostUSD += observedCost(record)
		run.Prompt += record.Usage.PromptTokens()
		run.CacheRead += record.Usage.CacheRead
		run.Output += record.Usage.Output
		if record.Live {
			run.Rewritten++
		}
		if record.Fallback {
			run.Fallbacks++
		}
	}
}

func copyTree(source, target string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(source, path)
		destination := filepath.Join(target, relative)
		if entry.IsDir() {
			return os.MkdirAll(destination, 0o755)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(destination, data, info.Mode().Perm())
	})
}
