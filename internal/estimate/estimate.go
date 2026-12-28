// Package estimate replays recorded conversations and prices conservative counterfactuals.
package estimate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yuseferi/token-defrag/internal/codex"
	"github.com/yuseferi/token-defrag/internal/opencode"
	"github.com/yuseferi/token-defrag/internal/pi"
	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/transcript"
)

// Options selects local inputs and simulation thresholds.
type Options struct {
	// Agent selects transcripts: "claude" (the default), "opencode", "codex",
	// "pi", or "all", which skips agents whose history is absent.
	Agent        string
	OpenCodeDB   string
	CodexHome    string
	PiDir        string
	Root         string
	Since        *time.Time
	SinceLabel   string
	Project      string
	Provider     string
	Enforced     bool
	ScenarioOnly bool
	// NoInferPrices disables pricing unknown OpenCode and Pi models from their
	// recorded per-call costs.
	NoInferPrices bool
	Prices        *pricing.Table
	Rules         rules.Config
}

// RuleReport describes one rule. AvoidedCost is the gross effect at the calls
// where the rule first fired. NetSavings is the rule's share of every call it
// shaped, including frozen replays and cache rebuilds; it sums to the total.
// Neither is a causal claim about later model behavior.
type RuleReport struct {
	Firings       int     `json:"firings"`
	AvoidedCost   float64 `json:"avoided_cost_usd"`
	NetSavings    float64 `json:"net_savings_usd"`
	TokensRemoved int64   `json:"approx_tokens_removed"`
}

// SessionReport contains counts and costs only.
type SessionReport struct {
	ID             string        `json:"id"`
	Project        string        `json:"project"`
	Calls          int           `json:"calls"`
	Before         pricing.Costs `json:"before"`
	After          pricing.Costs `json:"after"`
	SavingsUSD     float64       `json:"savings_usd"`
	SavingsPercent float64       `json:"savings_percent"`
	Condensations  int           `json:"condensations"`
	UnpricedCalls  int           `json:"unpriced_calls"`
	Agent          string        `json:"agent"`
}

// AgentSummary totals one harness's sessions.
type AgentSummary struct {
	Sessions       int     `json:"sessions"`
	Calls          int     `json:"calls"`
	BeforeUSD      float64 `json:"before_usd"`
	AfterUSD       float64 `json:"after_usd"`
	SavingsPercent float64 `json:"savings_percent"`
	// RecordedCostUSD is the agent's own cost for the priced calls, when it
	// records one (OpenCode does), as a cross-check of the price table.
	RecordedCostUSD float64 `json:"recorded_cost_usd,omitempty"`
	// RecordedPricedUSD is TokenDefrag's baseline for those same calls.
	RecordedPricedUSD float64 `json:"recorded_priced_usd,omitempty"`
}

// Recall summarizes later references to content condensed by old-turn
// summaries: hits are still in context, misses were only in dropped turns.
type Recall struct {
	Hits    int     `json:"hits"`
	Misses  int     `json:"misses"`
	Percent float64 `json:"percent"`
}

// Summary is the aggregate report.
type Summary struct {
	Files                   int            `json:"files"`
	Sessions                int            `json:"sessions"`
	Calls                   int            `json:"calls"`
	DuplicateCalls          int            `json:"duplicate_calls"`
	Before                  pricing.Costs  `json:"before"`
	After                   pricing.Costs  `json:"after"`
	SavingsUSD              float64        `json:"savings_usd"`
	SavingsPercent          float64        `json:"savings_percent"`
	SessionsAffected        int            `json:"sessions_affected"`
	Prunes                  int            `json:"prunes"`
	Condensations           int            `json:"condensations"`
	CacheRewriteOverheadUSD float64        `json:"cache_rewrite_overhead_usd"`
	HistoryRewriteCalls     int            `json:"history_rewrite_calls"`
	UnpricedCalls           int            `json:"unpriced_calls"`
	Skipped                 map[string]int `json:"skipped"`
	TokenUsage              *pricing.Usage `json:"token_usage,omitempty"`
}

// Report is the stable JSON schema emitted by tokendefrag estimate --json.
type Report struct {
	Schema           string                  `json:"schema"`
	Provider         string                  `json:"provider"`
	PricesAsOf       string                  `json:"prices_as_of"`
	Since            string                  `json:"since,omitempty"`
	ProjectFilterSet bool                    `json:"project_filter_set"`
	Config           rules.Config            `json:"config"`
	Summary          Summary                 `json:"summary"`
	Rules            map[string]RuleReport   `json:"rules"`
	SessionLength    []LengthBucket          `json:"session_length"`
	Agents           map[string]AgentSummary `json:"agents"`
	InferredPrices   []InferredPrice         `json:"inferred_prices,omitempty"`
	Recall           Recall                  `json:"summary_recall"`
	AllowsEdits      *Report                 `json:"allows_edits,omitempty"`
	Scenario         string                  `json:"scenario"`
	Sessions         []SessionReport         `json:"sessions"`
	Assumptions      []string                `json:"assumptions"`
}

// Assumptions explains the estimator's reach and deliberate conservatism.
func Assumptions() []string {
	return []string{
		"USD values are API-equivalent list-price estimates, not invoices or subscription bills.",
		"Each baseline call uses its recorded input, output, cache-read, and 5m/1h cache-write usage; raw tool output is never used as the counterfactual.",
		"Output tokens and subsequent agent behavior are held unchanged; quality requires a paired live eval.",
		"Every later mention of a name found only in a dropped tool result is charged as one extra request that reads that result again and keeps it in context.",
		"Rewritten text is approximated at about four Unicode characters per token; the context trigger uses adjusted API-reported usage.",
		"A new prune preserves the first prompt's stable floor and writes the shortened suffix once; other history edits charge the invalidated suffix, preserving the original 5m/1h write share.",
		"The enforcing-account scenario skips smaller history edits before thinking; the enforcing-account scenario prunes with the documented drop_block behavior, trading retained reasoning for a smaller context.",
		"The first recorded prompt approximates the immutable system/tools floor. System prompts and tools are absent from transcripts; their unchanged cost is carried by recorded usage.",
		"Fresh-output trimming reduces that call's cache write; stored edits reduce later cache reads. No model-written summary is requested or charged.",
		"Repeated response IDs across resumed transcript files are counted once. Transcript reconstruction may differ from the exact wire request.",
		"Unknown model prices are excluded from dollar totals and counted as unpriced, never treated as free.",
		"Server-tool fees, fast mode, batch discounts and negotiated prices are not modelled. Geography premiums require an explicit rate for the routing ID.",
		"The --since filter selects transcripts by file modification time and retains their full request sequences; the report contains pseudonyms, never project names or content.",
		"OpenCode sessions are read from the local database in read-only mode. Writes use the short cache tier (5 minutes for Claude, 30 minutes for GPT-6.3 Astra). Claude uses first-party list prices; GPT-6.3 Astra on Bedrock uses the published routing tier. Recorded cost is shown as a cross-check.",
		"Summary recall counts later references (paths and distinctive identifiers in prompts, replies, and tool inputs) to content an old-turn summary dropped. A miss means the name was only in the dropped turns; it suggests, but does not prove, that the agent needed condensed detail.",
	}
}

// Run performs both isolated account scenarios against one read-only local
// transcript set. Each scenario has independent frozen rewrite state.
func Run(options Options) (Report, error) {
	if options.Prices == nil {
		return Report{}, fmt.Errorf("price table is required")
	}
	if strings.ToLower(options.Provider) != "anthropic" {
		return Report{}, fmt.Errorf("only provider anthropic is supported in Phase 0")
	}
	if options.Rules.ThresholdTokens < 0 {
		return Report{}, fmt.Errorf("threshold must not be negative")
	}
	files, err := discover(options)
	if err != nil {
		return Report{}, err
	}
	options.Prices = options.Prices.Clone()
	inferred, inferenceFailed := inferPrices(options, files)
	var scenarios []*scenario
	if !options.Enforced && !options.ScenarioOnly {
		enforced := options
		enforced.Enforced = true
		permissive := options
		scenarios = []*scenario{newScenario(enforced, len(files)), newScenario(permissive, len(files))}
	} else {
		scenarios = []*scenario{newScenario(options, len(files))}
	}
	// Transcripts are parsed once; every scenario keeps independent frozen
	// state and only reads the shared call, so scenarios run concurrently.
	missingUsage, oversized := 0, 0
	read := func(file transcript.File) ([]transcript.Call, error) {
		if file.Agent == opencode.Agent {
			return opencode.Read(file)
		}
		if file.Agent == codex.Agent || file.Agent == pi.Agent {
			var calls []transcript.Call
			var missing, skipped int
			var err error
			if file.Agent == codex.Agent {
				calls, missing, skipped, err = codex.ReadWithStats(file)
			} else {
				calls, missing, skipped, err = pi.ReadWithStats(file)
			}
			missingUsage += missing
			oversized += skipped
			return calls, err
		}
		calls, skipped, err := transcript.ReadWithStats(file)
		oversized += skipped
		return calls, err
	}
	_, problems, err := transcript.ReadAllWith(files, read, func(file transcript.File, call transcript.Call) error {
		var wg sync.WaitGroup
		for _, s := range scenarios[1:] {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.visit(file, call)
			}()
		}
		scenarios[0].visit(file, call)
		wg.Wait()
		return nil
	})
	if err != nil {
		return Report{}, fmt.Errorf("cannot estimate transcripts")
	}
	if missingUsage > 0 {
		problems["missing_usage"] += missingUsage
	}
	if oversized > 0 {
		problems["oversized_record"] += oversized
	}
	if inferenceFailed {
		problems["opencode_price_inference_failed"]++
	}
	reports := make([]Report, len(scenarios))
	for i, s := range scenarios {
		reports[i] = s.finish(problems)
	}
	for i := range reports {
		reports[i].InferredPrices = inferred
	}
	if len(reports) == 2 {
		reports[0].AllowsEdits = &reports[1]
	}
	return reports[0], nil
}

// InferredPrice records a model priced from the agent's own recorded costs.
type InferredPrice struct {
	Provider string        `json:"provider"`
	Model    string        `json:"model"`
	Calls    int           `json:"calls"`
	Price    pricing.Model `json:"price_per_million"`
	FitError float64       `json:"fit_error"`
}

// inferPrices adds OpenCode models the pinned table does not know, using the
// per-call costs OpenCode recorded. The pinned table always wins.
func inferPrices(options Options, files []transcript.File) ([]InferredPrice, bool) {
	if options.NoInferPrices {
		return nil, false
	}
	hasOpenCode := false
	var samples []opencode.RateSample
	for _, file := range files {
		hasOpenCode = hasOpenCode || file.Agent == opencode.Agent
		if file.Agent == pi.Agent {
			calls, _, err := pi.Read(file)
			if err == nil {
				for _, c := range calls {
					if c.HasRecordedCost && !c.Auxiliary {
						samples = append(samples, opencode.RateSample{Provider: c.Provider, Model: c.Model, Usage: c.Usage, Cost: c.RecordedCost})
					}
				}
			}
		}
	}
	rates := opencode.FitRates(samples)
	inferenceFailed := false
	if hasOpenCode {
		path := options.OpenCodeDB
		if path == "" {
			path = opencode.DefaultDB()
		}
		more, err := opencode.InferRates(path, options.Since)
		if err != nil {
			inferenceFailed = true
		} else {
			rates = append(rates, more...)
		}
	}
	var out []InferredPrice
	for _, rate := range rates {
		// Inferred prices are scoped to their provider: the same model ID can
		// cost differently through another provider or region.
		if _, _, known := options.Prices.Lookup(rate.Model); known {
			continue
		}
		if options.Prices.AddInferred(rate.Provider+"/"+rate.Model, rate.Price) {
			out = append(out, InferredPrice{Provider: rate.Provider, Model: rate.Model, Calls: rate.Calls, Price: rate.Price, FitError: rate.Residual})
		}
	}
	return out, inferenceFailed
}

// discover lists the selected agents' sessions. With "all", an agent whose
// history is absent is skipped; naming it explicitly makes absence an error.
func discover(options Options) ([]transcript.File, error) {
	agent := strings.ToLower(options.Agent)
	if agent == "" {
		agent = transcript.AgentClaude
	}
	if agent != "all" && agent != transcript.AgentClaude && agent != opencode.Agent && agent != codex.Agent && agent != pi.Agent {
		return nil, fmt.Errorf("--agent must be claude, opencode, codex, pi, or all")
	}
	var files []transcript.File
	found := false
	if agent == "all" || agent == transcript.AgentClaude {
		claude, err := transcript.Discover(options.Root, options.Since, options.Project)
		if err == nil {
			files, found = append(files, claude...), true
		} else if agent != "all" {
			return nil, fmt.Errorf("cannot discover Claude Code transcripts (use --root)")
		}
	}
	if agent == "all" || agent == opencode.Agent {
		path := options.OpenCodeDB
		if path == "" {
			path = opencode.DefaultDB()
		}
		sessions, err := opencode.Discover(path, options.Since, options.Project)
		if err == nil {
			files, found = append(files, sessions...), true
		} else if agent != "all" {
			return nil, fmt.Errorf("cannot read the OpenCode database (use --opencode-db)")
		}
	}
	if agent == "all" || agent == codex.Agent {
		path := options.CodexHome
		if path == "" {
			path = codex.DefaultHome()
		}
		sessions, err := codex.Discover(path, options.Since, options.Project)
		if err == nil {
			files, found = append(files, sessions...), true
		} else if agent != "all" {
			return nil, fmt.Errorf("cannot discover Codex sessions (use --codex-home)")
		}
	}
	if agent == "all" || agent == pi.Agent {
		path := options.PiDir
		if path == "" {
			path = pi.DefaultDir()
		}
		sessions, err := pi.Discover(path, options.Since, options.Project)
		if err == nil {
			files, found = append(files, sessions...), true
		} else if agent != "all" {
			return nil, fmt.Errorf("cannot discover Pi sessions (use --pi-dir)")
		}
	}
	if !found {
		return nil, fmt.Errorf("no agent histories found")
	}
	return files, nil
}

type scenario struct {
	options   Options
	report    Report
	sessions  map[string]*SessionReport
	states    map[string]*rules.Session
	seenCalls map[string]bool
	recorded  map[string]float64
	// recordedPriced is TokenDefrag's baseline for the calls in recorded.
	recordedPriced map[string]float64
	// reread holds dropped content assumed to be back in each conversation.
	reread map[string]int64
}

func newScenario(options Options, files int) *scenario {
	report := Report{Schema: "tokendefrag.estimate.v1", Provider: "anthropic", PricesAsOf: options.Prices.AsOf,
		Scenario: "allows_edits",
		Since:    options.SinceLabel, ProjectFilterSet: options.Project != "", Config: options.Rules,
		Rules: make(map[string]RuleReport), Summary: Summary{Files: files, Skipped: make(map[string]int)}, Assumptions: Assumptions()}
	if options.Enforced {
		report.Scenario = "enforcing_thinking_prefix"
	}
	for _, name := range rules.Names() {
		report.Rules[name] = RuleReport{}
	}
	return &scenario{options: options, report: report, sessions: make(map[string]*SessionReport), recorded: map[string]float64{}, recordedPriced: map[string]float64{}, reread: map[string]int64{},
		states: make(map[string]*rules.Session), seenCalls: make(map[string]bool)}
}

func (s *scenario) visit(file transcript.File, call transcript.Call) {
	options, report := s.options, &s.report
	if s.seenCalls[call.ID] {
		report.Summary.DuplicateCalls++
		return
	}
	s.seenCalls[call.ID] = true
	// --since selects sessions by transcript modification time. Keep every
	// call in a selected session to preserve its history.
	stateKey := file.ID + ":" + pseudonym(call.Messages[0].Role+canonicalCallPrefix(call.Messages[0]))
	if file.Agent == codex.Agent || file.Agent == pi.Agent {
		stateKey = file.Agent + ":" + file.ID
	}
	state := s.states[stateKey]
	if state == nil {
		state = &rules.Session{FloorTokens: call.Usage.PromptTokens()}
		s.states[stateKey] = state
		report.Summary.Sessions++
	}
	session := s.sessions[stateKey]
	if session == nil {
		session = &SessionReport{ID: pseudonym(call.Root), Project: file.Project, Agent: file.Agent}
		s.sessions[stateKey] = session
	}
	model := priceKey(options.Prices, call)
	before, priced := options.Prices.Price(model, call.Usage)
	automaticCache := file.Agent == codex.Agent || (file.Agent == pi.Agent && call.Provider == "openai" && call.Usage.Cache5m+call.Usage.Cache1h == 0)
	readMultiplier, writeMultiplier := 0.1, 1.25
	premiumRebuild := false
	if automaticCache {
		writeMultiplier = 1
	}
	price, priceID, found := options.Prices.Lookup(model)
	if found && price.Input > 0 {
		readMultiplier = price.CacheRead / price.Input
		fiveMinute, oneHour := options.Prices.WriteMultipliers(price)
		if call.Usage.Cache1h > 0 || (call.Usage.Cache5m == 0 && !pricing.IsAstra63(priceID)) {
			writeMultiplier = oneHour
		} else {
			writeMultiplier = fiveMinute
		}
		if automaticCache {
			writeMultiplier = 1
			if price.CacheWrite != nil {
				writeMultiplier = fiveMinute
				premiumRebuild = fiveMinute > 1
			}
		}
	}
	plan := rules.Plan{}
	if !call.Auxiliary {
		ttl := cacheTTL(priceID, call.Usage, automaticCache && premiumRebuild)
		plan = rules.ApplyRequest(state, rules.Request{Messages: call.Messages, ContextTokens: state.PreviousPrompt,
			At: call.At, CacheTTL: ttl, WriteMultiplier: writeMultiplier, ReadMultiplier: readMultiplier, Enforced: options.Enforced}, options.Rules)
	}
	afterUsage := counterfactualFor(call.Usage, plan, state.FloorTokens, automaticCache, premiumRebuild)
	sentPrompt := afterUsage.PromptTokens()
	if !call.Auxiliary {
		afterUsage = withRereads(afterUsage, s.reread[stateKey], state.Rereads()-s.reread[stateKey])
		s.reread[stateKey] = state.Rereads()
	}
	after, afterPriced := options.Prices.Price(model, afterUsage)
	if !priced || !afterPriced {
		session.UnpricedCalls++
		report.Summary.UnpricedCalls++
		before = pricing.Costs{}
		after = pricing.Costs{}
	}
	if priced && afterPriced && call.HasRecordedCost && call.RecordedCost > 0 {
		s.recorded[file.Agent] += call.RecordedCost
		s.recordedPriced[file.Agent] += before.Total()
	}
	if !call.Auxiliary {
		state.PreviousPrompt = sentPrompt
		state.LastRequest = call.At
		session.Calls++
		report.Summary.Calls++
	}
	if file.Agent == codex.Agent || file.Agent == pi.Agent {
		if report.Summary.TokenUsage == nil {
			report.Summary.TokenUsage = &pricing.Usage{}
		}
		u := report.Summary.TokenUsage
		u.Input += call.Usage.Input
		u.Output += call.Usage.Output
		u.CacheRead += call.Usage.CacheRead
		u.Cache5m += call.Usage.Cache5m
		u.Cache1h += call.Usage.Cache1h
	}
	session.Before.Add(before)
	session.After.Add(after)
	report.Summary.Before.Add(before)
	report.Summary.After.Add(after)
	created := make(map[string]bool)
	var changedTokens int64
	for _, change := range plan.Changes {
		if change.Created {
			created[change.Rule] = true
		}
		rule := report.Rules[change.Rule]
		rule.TokensRemoved += change.Tokens
		report.Rules[change.Rule] = rule
		if change.Tokens > 0 {
			changedTokens += change.Tokens
		}
	}
	// The call's net effect (including any cache rebuild) is shared between
	// the rules that shaped it, in proportion to the tokens each removed, so
	// per-rule net savings always add up to the total.
	if net := before.Total() - after.Total(); changedTokens > 0 && net != 0 {
		for _, change := range plan.Changes {
			if change.Tokens <= 0 {
				continue
			}
			rule := report.Rules[change.Rule]
			rule.NetSavings += net * float64(change.Tokens) / float64(changedTokens)
			report.Rules[change.Rule] = rule
		}
	}
	gross := 0.0
	for name := range created {
		// A rewrite counts whether or not its call can be priced.
		rule := report.Rules[name]
		rule.Firings++
		session.Condensations++
		report.Summary.Condensations++
		without := counterfactualFor(call.Usage, withoutPlan(plan, name), state.FloorTokens, automaticCache, premiumRebuild)
		if withoutCost, ok := options.Prices.Price(model, without); ok && priced && afterPriced {
			value := withoutCost.Total() - after.Total()
			rule.AvoidedCost += value
			gross += value
		}
		report.Rules[name] = rule
	}
	if plan.NewPrune {
		report.Summary.Prunes++
	}
	if plan.NewPrune || plan.HistoryEdit {
		if priced && afterPriced {
			report.Summary.CacheRewriteOverheadUSD += after.Total() + gross - before.Total()
			report.Summary.HistoryRewriteCalls++
		}
	}
	for note, count := range plan.Skipped {
		report.Summary.Skipped[note] += count
	}
}

// rereadOutput is the approximate output of a request that only reads files.
const rereadOutput = 150

// withRereads adds the cost of fetching dropped content again: one extra
// request over the whole context, the content written to the cache, and its
// place in every later prompt. Every later mention is assumed to need it.
func withRereads(usage pricing.Usage, carried, fresh int64) pricing.Usage {
	if carried+fresh <= 0 {
		return usage
	}
	out := usage
	writes := usage.Cache5m + usage.Cache1h
	added := fresh
	if writes > usage.CacheRead {
		added += carried
	} else {
		out.CacheRead += carried
	}
	if fresh > 0 {
		out.CacheRead += usage.PromptTokens() + carried
		out.Output += rereadOutput
	}
	if writes == 0 && usage.CacheRead == 0 {
		out.Input += added
		return out
	}
	out.Cache5m, out.Cache1h = pricing.WriteSplits(usage, writes+added)
	return out
}

// Automatic-cache input is eligible for trimming. Newly invalidated cached
// tokens are writes only when the model has an explicit write premium.
func counterfactualFor(base pricing.Usage, plan rules.Plan, floor int64, automatic, premiumRebuild bool) pricing.Usage {
	if !automatic {
		return counterfactual(base, plan, floor)
	}
	input := base.Input
	base.Cache5m += base.Input
	base.Input = 0
	out := counterfactual(base, plan, floor)
	if premiumRebuild {
		ordinary := min(out.Cache5m, input)
		out.Input = ordinary
		out.Cache5m -= ordinary
	} else {
		out.Input = out.Cache5m + out.Cache1h
		out.Cache5m = 0
		out.Cache1h = 0
	}
	return out
}

func (s *scenario) finish(problems map[string]int) Report {
	report := s.report
	for name, count := range problems {
		report.Summary.Skipped[name] += count
	}
	report.SessionLength = lengthBuckets()
	report.Agents = map[string]AgentSummary{}
	for _, state := range s.states {
		hits, misses := state.Recall()
		report.Recall.Hits += hits
		report.Recall.Misses += misses
	}
	if total := report.Recall.Hits + report.Recall.Misses; total > 0 {
		report.Recall.Percent = 100 * float64(report.Recall.Hits) / float64(total)
	}
	for _, session := range s.sessions {
		agent := report.Agents[session.Agent]
		agent.Sessions++
		agent.Calls += session.Calls
		agent.BeforeUSD += session.Before.Total()
		agent.AfterUSD += session.After.Total()
		report.Agents[session.Agent] = agent
		session.SavingsUSD = session.Before.Total() - session.After.Total()
		session.SavingsPercent = percent(session.Before.Total(), session.After.Total())
		if session.Condensations > 0 {
			report.Summary.SessionsAffected++
		}
		for i := range report.SessionLength {
			bucket := &report.SessionLength[i]
			if session.Calls >= bucket.MinCalls && (bucket.MaxCalls == 0 || session.Calls <= bucket.MaxCalls) {
				bucket.Sessions++
				bucket.Calls += session.Calls
				bucket.BeforeUSD += session.Before.Total()
				bucket.AfterUSD += session.After.Total()
				break
			}
		}
		report.Sessions = append(report.Sessions, *session)
	}
	for name, agent := range report.Agents {
		agent.SavingsPercent = percent(agent.BeforeUSD, agent.AfterUSD)
		agent.RecordedCostUSD = s.recorded[name]
		agent.RecordedPricedUSD = s.recordedPriced[name]
		report.Agents[name] = agent
	}
	total := report.Summary.Before.Total()
	for i := range report.SessionLength {
		bucket := &report.SessionLength[i]
		bucket.SpendShare = share(bucket.BeforeUSD, total)
		bucket.SavingsPercent = percent(bucket.BeforeUSD, bucket.AfterUSD)
	}
	sort.Slice(report.Sessions, func(i, j int) bool {
		if report.Sessions[i].Before.Total() == report.Sessions[j].Before.Total() {
			return report.Sessions[i].ID < report.Sessions[j].ID
		}
		return report.Sessions[i].Before.Total() > report.Sessions[j].Before.Total()
	})
	report.Summary.SavingsUSD = report.Summary.Before.Total() - report.Summary.After.Total()
	report.Summary.SavingsPercent = percent(report.Summary.Before.Total(), report.Summary.After.Total())
	return report
}

// LengthBucket groups sessions by their number of API calls.
type LengthBucket struct {
	Label          string  `json:"label"`
	MinCalls       int     `json:"min_calls"`
	MaxCalls       int     `json:"max_calls,omitempty"`
	Sessions       int     `json:"sessions"`
	Calls          int     `json:"calls"`
	BeforeUSD      float64 `json:"before_usd"`
	AfterUSD       float64 `json:"after_usd"`
	SpendShare     float64 `json:"spend_share_percent"`
	SavingsPercent float64 `json:"savings_percent"`
}

func lengthBuckets() []LengthBucket {
	return []LengthBucket{
		{Label: "1-49 calls", MinCalls: 1, MaxCalls: 49},
		{Label: "50-199 calls", MinCalls: 50, MaxCalls: 199},
		{Label: "200+ calls", MinCalls: 200},
	}
}

func share(part, total float64) float64 {
	if total == 0 {
		return 0
	}
	return 100 * part / total
}

func canonicalCallPrefix(message transcript.Message) string {
	data, _ := json.Marshal(message.Content)
	return string(data)
}

// counterfactual prices frozen rewrites and new prunes. Output usage is held
// unchanged; a prune pays to write its suffix. See NOTICE for attribution.
func counterfactual(base pricing.Usage, plan rules.Plan, floor int64) pricing.Usage {
	out := base
	if plan.NewPrune {
		newPrompt := max(base.PromptTokens()-plan.SavedTokens, base.Input)
		out.CacheRead = min(out.CacheRead, floor)
		writes := max(newPrompt-out.Input-out.CacheRead, 0)
		out.Cache5m, out.Cache1h = pricing.WriteSplits(base, writes)
		return out
	}
	rest := take(&out.CacheRead, plan.ReplaySaved)
	writes := base.Cache5m + base.Cache1h
	writes -= min(writes, rest)
	writes = max(writes-plan.FreshSaved, 0)
	if plan.HistoryEdit {
		epochSaved := max(plan.SavedTokens-plan.ReplaySaved-plan.FreshSaved, 0)
		// A history edit invalidates the suffix after the first edit. Charge that
		// suffix as a write, rather than pretending it remains a cached read.
		moved := min(out.CacheRead, max(base.PromptTokens()-floor-plan.ReplaySaved, 0))
		out.CacheRead -= moved
		writes += max(moved-epochSaved, 0)
	}
	out.Cache5m, out.Cache1h = pricing.WriteSplits(base, writes)
	return out
}

func withoutPlan(plan rules.Plan, rule string) rules.Plan {
	out := plan
	out.Changes = nil
	out.NewPrune = false
	out.HistoryEdit = false
	out.SavedTokens = 0
	out.ReplaySaved = 0
	out.FreshSaved = 0
	for _, change := range plan.Changes {
		if change.Rule == rule {
			continue
		}
		out.Changes = append(out.Changes, change)
		out.SavedTokens += change.Tokens
		switch {
		case change.Fresh:
			out.FreshSaved += change.Tokens
		case change.Created:
			// A new history edit is neither a replay nor fresh output; the
			// counterfactual charges it as a cache rebuild.
			out.HistoryEdit = true
		default:
			out.ReplaySaved += change.Tokens
		}
	}
	return out
}

func take(value *int64, amount int64) int64 {
	removed := min(*value, max(amount, 0))
	*value -= removed
	return amount - removed
}

func cacheTTL(id string, usage pricing.Usage, automaticPremium bool) time.Duration {
	if pricing.IsAstra63(id) {
		if usage.Cache1h > 0 && (id == "codex/gpt-6.3-astra" || id == "openai/gpt-6.3-astra") {
			return 12 * time.Hour
		}
		return 30 * time.Minute
	}
	if automaticPremium {
		return 30 * time.Minute
	}
	if usage.Cache1h > 0 || usage.Cache5m == 0 {
		return time.Hour
	}
	return 5 * time.Minute
}

func pseudonym(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:12]
}
func percent(before, after float64) float64 {
	if before == 0 {
		return 0
	}
	return 100 * (before - after) / before
}

// priceKey prefers a provider-scoped inferred price, then the model alone.
func priceKey(prices *pricing.Table, call transcript.Call) string {
	if call.Provider != "" {
		scoped := call.Provider + "/" + call.Model
		if _, _, ok := prices.Lookup(scoped); ok {
			return scoped
		}
	}
	return call.Model
}

// Counterfactual prices a plan against recorded usage the same way estimate
// does, for live shadow measurement.
func Counterfactual(base pricing.Usage, plan rules.Plan, floor int64) pricing.Usage {
	return counterfactual(base, plan, floor)
}
