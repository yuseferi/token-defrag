// Package shadow runs TokenDefrag's rules on live requests without changing
// them. It records what each request would have cost with the rules applied,
// as numbers only, in a local ledger that `tokendefrag stats` reads.
//
// Nothing here may block, alter, or fail a request: callers forward the
// original bytes regardless of what the engine does.
package shadow

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yuseferi/token-defrag/internal/estimate"
	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/transcript"
)

// Home is TokenDefrag's data directory: $TOKENDEFRAG_HOME or ~/.tokendefrag.
func Home() string {
	if dir := os.Getenv("TOKENDEFRAG_HOME"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".tokendefrag")
}

// Modes. Shadow measures and changes nothing, live also sends condensed
// requests, and off bypasses TokenDefrag entirely.
const (
	ModeShadow = "shadow"
	ModeLive   = "live"
	ModeOff    = "off"
)

// ReadMode returns the configured mode, defaulting to shadow.
func ReadMode() string {
	data, err := os.ReadFile(filepath.Join(Home(), "mode"))
	if err != nil {
		return ModeShadow
	}
	switch strings.TrimSpace(string(data)) {
	case ModeOff:
		return ModeOff
	case ModeLive:
		return ModeLive
	}
	return ModeShadow
}

// OpenCodeMode keeps the legacy default until a user chooses an OpenCode-only
// preference. Global pause always wins, even for a running plugin.
func OpenCodeMode() string {
	mode := ReadMode()
	if mode == ModeOff {
		return ModeOff
	}
	data, err := os.ReadFile(filepath.Join(Home(), "opencode-mode"))
	if os.IsNotExist(err) {
		return mode
	}
	if err == nil && strings.TrimSpace(string(data)) == ModeLive {
		return ModeLive
	}
	return ModeShadow
}

func SetOpenCodeMode(mode string) error {
	if mode != ModeShadow && mode != ModeLive {
		return os.ErrInvalid
	}
	return writeFileAtomic(filepath.Join(Home(), "opencode-mode"), []byte(mode+"\n"))
}

// CleanupOnly defaults to the original hook behaviour. An unreadable or
// invalid preference conservatively disables the lossy middle-line trim.
func CleanupOnly() bool {
	data, err := os.ReadFile(filepath.Join(Home(), "hook-trim"))
	return !os.IsNotExist(err) && (err != nil || strings.TrimSpace(string(data)) != "enabled")
}

func SetCleanupOnly(enabled bool) error {
	value := "enabled\n"
	if enabled {
		value = "disabled\n"
	}
	return writeFileAtomic(filepath.Join(Home(), "hook-trim"), []byte(value))
}

// WriteMode stores the mode for every running and future session.
func WriteMode(mode string) error {
	if mode != ModeLive && mode != ModeShadow && mode != ModeOff {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(Home(), "mode"), []byte(mode+"\n"))
}

// Record is one ledger line. It holds counts, costs, and pseudonyms only.
type Record struct {
	Native  bool      `json:"native,omitempty"`
	Version int       `json:"v"`
	Time    time.Time `json:"t"`
	Agent   string    `json:"agent"`
	Session string    `json:"session"`
	// Thread is the pseudonym of the agent's own session ID (OpenCode only),
	// so stats can join the record to the usage the agent stored locally.
	Thread    string           `json:"thread,omitempty"`
	Model     string           `json:"model"`
	Messages  int              `json:"messages"`
	Usage     *pricing.Usage   `json:"usage,omitempty"`
	After     *pricing.Usage   `json:"after,omitempty"`
	BeforeUSD float64          `json:"before_usd,omitempty"`
	AfterUSD  float64          `json:"after_usd,omitempty"`
	Priced    bool             `json:"priced"`
	Rules     map[string]int64 `json:"rules,omitempty"`
	Saved     int64            `json:"approx_tokens_saved"`
	NewPrune  bool             `json:"new_prune,omitempty"`
	Edit      bool             `json:"history_edit,omitempty"`
	Skipped   map[string]int   `json:"skipped,omitempty"`
	PlanMS    float64          `json:"plan_ms"`
	// Live marks a rewrite forwarded by the proxy or applied by the plugin.
	// When visible, Usage is the usage of the shorter request and After equals Usage;
	// Baseline and BeforeUSD estimate what the original request would have
	// cost, from the prompt size and how much of it the cache already held.
	Live       bool                  `json:"live,omitempty"`
	Baseline   *pricing.Usage        `json:"baseline,omitempty"`
	Fallback   bool                  `json:"fallback,omitempty"`
	Error      string                `json:"error,omitempty"`
	Validation *ValidationDiagnostic `json:"validation,omitempty"`
	// Recall holds the summary-recall hits and misses new since this
	// conversation's previous record.
	Recall *struct{ Hits, Misses int } `json:"recall,omitempty"`
}

// ValidationDiagnostic records only stable structural reason codes.
type ValidationDiagnostic struct {
	Original string `json:"original"`
	Proposed string `json:"proposed"`
}

// Engine holds per-conversation frozen state for one process.
type Engine struct {
	// planningModel overrides only rewrite economics for simulated evals.
	planningModel string
	prices        *pricing.Table
	config        rules.Config
	ledger        string
	home          string
	live          bool
	// persist saves each conversation's frozen state under home/state, so a
	// restart replays the same rewrites and the provider's cache stays warm.
	persist bool
	// onRecord, when set, sees every record after it is written.
	onRecord func(Record)

	mu       sync.Mutex
	sessions map[string]*conversation
	writeMu  sync.Mutex
}

type conversation struct {
	mu       sync.Mutex
	lastUsed time.Time
	active   int // live plans and waiters; guarded by Engine.mu
	state    *rules.Session
	// lastSaved is the previous plan's reduction, for agents whose usage is
	// not visible to the engine.
	lastSaved int64
	// planned numbers plans; applied is the newest plan whose usage updated
	// the state, so a late response cannot move the conversation backwards.
	planned, applied uint64
	// reportedHits and reportedMisses are the recall totals already written
	// to the ledger; each record carries only what is new.
	reportedHits, reportedMisses int

	key string
	// live is whether state belongs to live mode.
	live bool
	// level is how far live rewriting was backed off after the provider
	// rejected a request: 0 none, 1 replay stored rewrites but create no new
	// ones, 2 send requests unchanged.
	level int
	// lastOriginal is the prompt size the previous request would have had
	// without any rewriting, for the estimated baseline.
	lastOriginal int64
	// lastModel is the previous request's model. Prompt caches are per model,
	// so a switch starts the original request's cache cold as well.
	lastModel string
	// Revision of the frozen state read by a one-shot native request helper.
	loadedRevision [sha256.Size]byte
	// savedSeq and savedAt track what has been written to disk.
	savedSeq uint64
	savedAt  time.Time
}

// New creates an engine writing to the default ledger.
func New(prices *pricing.Table, config rules.Config) *Engine {
	home := Home()
	return &Engine{prices: prices, config: config, home: home, ledger: filepath.Join(home, "stats", "ledger.jsonl"), sessions: map[string]*conversation{}}
}

// Conversation state is kept for idle sessions only this long, and for at
// most this many sessions, so a long-running proxy or plugin stays bounded.
// Prompt caches expire within an hour, so older state has no cache to keep warm.
const (
	maxIdle          = 6 * time.Hour
	maxConversations = 512
)

// evictLocked drops idle conversations, then the least recently used ones
// when over the cap. The caller holds e.mu.
func (e *Engine) evictLocked(now time.Time) {
	if len(e.sessions) < maxConversations/2 {
		return
	}
	for key, conv := range e.sessions {
		if conv.active == 0 && now.Sub(conv.lastUsed) > maxIdle {
			delete(e.sessions, key)
		}
	}
	for len(e.sessions) >= maxConversations {
		oldest, oldestAt := "", now
		for key, conv := range e.sessions {
			if conv.active == 0 && (conv.lastUsed.Before(oldestAt) || oldest == "") {
				oldest, oldestAt = key, conv.lastUsed
			}
		}
		if oldest == "" {
			break
		}
		delete(e.sessions, oldest)
	}
}

// Conversations reports how many conversations hold state, for tests.
func (e *Engine) Conversations() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.sessions)
}

// NewLive creates an engine whose plans may be sent when the caller asks for
// live mode: originals are stored under Home() before a rewrite is used, and
// frozen state is saved there between runs.
func NewLive(prices *pricing.Table, config rules.Config) *Engine {
	home := Home()
	config.RecoveryDir = home
	config.CollectRecovery = true
	engine := New(prices, config)
	engine.live, engine.persist = true, true
	return engine
}

// Rewritten returns the condensed request to send, after storing every
// original it points at. It returns false, and the caller sends the original
// request, when nothing changed, the model's cache economics are unknown, the
// result fails validation, or recovery files cannot be written.
func (p *Pending) Rewritten() ([]transcript.Message, bool) {
	if p == nil || !p.locked || p.abandoned || len(p.plan.Changes) == 0 {
		return nil, false
	}
	if p.conv.level >= 2 {
		p.skip("live_backed_off")
		return nil, false
	}
	// History edits require known cache economics; fresh tool results do not.
	if _, _, known := p.engine.prices.Lookup(p.engine.modelForPlanning(p.model)); !p.freshOnly && !known {
		p.skip("live_unpriced_model")
		return nil, false
	}
	if err := rules.Validate(p.plan.Messages); err != nil {
		p.record.Error = "invalid_rewrite"
		original := "ok"
		if err := rules.Validate(p.original); err != nil {
			original = err.Code
		}
		p.record.Validation = &ValidationDiagnostic{Original: original, Proposed: err.Code}
		return nil, false
	}
	for _, file := range p.plan.Recovery {
		if err := StoreRecovery(p.engine.home, file); err != nil {
			p.record.Error = "recovery_write"
			return nil, false
		}
	}
	p.record.Live = true
	return p.plan.Messages, true
}

func (p *Pending) skip(reason string) {
	if p.record.Skipped == nil {
		p.record.Skipped = map[string]int{}
	}
	p.record.Skipped[reason]++
}

// storeRecovery writes one original under home, owner-only.
// StoreRecovery atomically stores a new original or checks and refreshes a replay.
func StoreRecovery(home string, file rules.RecoveryFile) error {
	if !filepath.IsLocal(filepath.FromSlash(file.Path)) {
		return os.ErrInvalid
	}
	target := filepath.Join(home, filepath.FromSlash(file.Path))
	if file.Data == nil {
		info, err := os.Lstat(target)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return os.ErrInvalid
		}
		now := time.Now()
		return os.Chtimes(target, now, now)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(target, file.Data)
}

// Rejected records that the provider refused the rewritten request and the
// original was sent instead. The rejected plan's new rewrites are forgotten,
// since the model never saw them, and live rewriting backs off for this
// conversation: to replay-only when the plan created something new, and off
// when only already-accepted rewrites were replayed.
func (p *Pending) Rejected() {
	if p == nil || !p.locked {
		return
	}
	created := p.plan.NewPrune
	for _, change := range p.plan.Changes {
		created = created || change.Created
	}
	p.Abandon()
	if created {
		p.conv.level = max(p.conv.level, 1)
	} else {
		p.conv.level = 2
	}
	p.engine.saveLocked(p.conv, true)
	p.record.Fallback = true
}

// Failed notes an upstream failure, such as a stream that broke midway, in the
// ledger record.
func (p *Pending) Failed(reason string) {
	if p == nil {
		return
	}
	p.record.Error = reason
}

// Abandon forgets what a plan created when its rewrite was not sent, so the
// conversation's frozen state only ever holds what the model has seen.
func (p *Pending) Abandon() {
	if p == nil || !p.locked || p.abandoned {
		return
	}
	p.state.Rollback(p.mark)
	p.abandoned = true
	p.plan = rules.Plan{}
	p.record.Live, p.record.NewPrune, p.record.Edit = false, false, false
	p.record.Rules, p.record.Saved = nil, 0
}

// OnRecord registers a callback for every written record, for example a
// budget guard. Set it before the engine is used.
func (e *Engine) OnRecord(callback func(Record)) { e.onRecord = callback }

// UseLedger writes records to path instead of the default ledger.
func (e *Engine) UseLedger(path string) { e.ledger = path }

// SimulatePlanningAs selects the eval's price model before serving requests.
// The wire model, recorded usage, and real-spend accounting are unchanged.
func (e *Engine) SimulatePlanningAs(model string) { e.planningModel = model }

func (e *Engine) modelForPlanning(actual string) string {
	if e.planningModel != "" {
		return e.planningModel
	}
	return actual
}

// LedgerPath is where records are appended.
func (e *Engine) LedgerPath() string { return e.ledger }

// Pending is a planned request awaiting its recorded usage.
type Pending struct {
	engine    *Engine
	conv      *conversation
	seq       uint64
	model     string
	live      bool
	freshOnly bool
	locked    bool
	abandoned bool
	state     *rules.Session
	mark      rules.Mark
	plan      rules.Plan
	original  []transcript.Message
	record    Record
}

// PlanRequest is one request to plan.
type PlanRequest struct {
	Native bool
	// Claude Code's native status line reports the model window and the
	// previous prompt. Neither is inferred from an offline transcript.
	NativeWindow, NativePrevious int64
	// Agent, Hint (a session ID when the agent sends one), and the first
	// message identify the conversation.
	Agent, Hint, Model string
	Messages           []transcript.Message
	// Approximate sizes the context from the request itself, for agents whose
	// usage the engine cannot see.
	Approximate bool
	// Live asks for a plan that may be sent. It also makes the plan strip the
	// signed thinking blocks that a summary would leave bound to history it no
	// longer has.
	Live bool
	// FreshOnly disables history editing for adapters without a provider
	// fallback. Fresh tool results have no existing cache prefix to rebuild.
	FreshOnly bool
	// ReplayOnly is used when the adapter has no fresh tool results.
	ReplayOnly bool
}

// Plan runs the rules on one request in shadow mode.
func (e *Engine) Plan(agent, hint, model string, messages []transcript.Message, approximate bool) *Pending {
	return e.PlanRequest(PlanRequest{Agent: agent, Hint: hint, Model: model, Messages: messages, Approximate: approximate})
}

// PlanRequest runs the rules on one request. Nothing it does touches the
// request: the caller decides whether to send the plan. A live plan reserves
// the conversation until Complete is called, even on cancellation or failure.
func (e *Engine) PlanRequest(r PlanRequest) (pending *Pending) {
	start := time.Now()
	messages := r.Messages
	record := Record{Version: 1, Time: start.UTC(), Agent: r.Agent, Model: r.Model, Messages: len(messages), Native: r.Native}
	pending = &Pending{engine: e, model: r.Model, live: r.Live && e.live, freshOnly: r.FreshOnly, record: record}
	if pending.live {
		pending.original = messages
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if pending.locked {
				if pending.state != nil {
					pending.Abandon()
				}
				pending.release()
			}
			pending.record.Error = "plan_panic"
			pending.conv = nil
		}
		pending.record.PlanMS = float64(time.Since(start).Microseconds()) / 1000
	}()
	if len(messages) == 0 || messages[0].Role != "user" {
		pending.record.Error = "unsupported_request_shape"
		return pending
	}
	key := r.Agent + ":" + r.Hint + ":" + fingerprint(messages[0])
	pending.record.Session = pseudonym(key)
	e.mu.Lock()
	conv := e.sessions[key]
	if conv == nil {
		e.evictLocked(start)
		conv = &conversation{key: key}
		e.sessions[key] = conv
	}
	conv.lastUsed = start
	if pending.live {
		conv.active++
	}
	e.mu.Unlock()
	conv.mu.Lock()
	pending.conv = conv
	if pending.live {
		pending.locked = true
	} else {
		defer conv.mu.Unlock()
	}
	// Frozen state describes what the model has seen, so shadow mode's
	// would-be rewrites and live mode's sent ones never share it.
	if conv.state == nil || conv.live != pending.live {
		fresh := &rules.Session{}
		if conv.state != nil {
			fresh.FloorTokens, fresh.PreviousPrompt, fresh.LastRequest, fresh.CacheTTL = conv.state.FloorTokens, conv.state.PreviousPrompt, conv.state.LastRequest, conv.state.CacheTTL
		}
		conv.state, conv.live, conv.level = fresh, pending.live, 0
		if conv.live {
			e.load(conv)
		}
	}
	state := conv.state
	readMultiplier, writeMultiplier := 0.1, 1.25
	ttl := time.Hour
	if price, id, found := e.prices.Lookup(e.modelForPlanning(r.Model)); found && price.Input > 0 {
		readMultiplier = price.CacheRead / price.Input
		short, extended := e.prices.WriteMultipliers(price)
		writeMultiplier = extended
		if pricing.IsAstra63(id) {
			ttl, writeMultiplier = 30*time.Minute, short
		} else if state.CacheTTL > 0 && state.CacheTTL < time.Hour {
			ttl, writeMultiplier = state.CacheTTL, short
		}
	}
	context := state.PreviousPrompt
	cfg := e.config
	if r.Native && r.NativeWindow >= 100000 && r.NativeWindow <= 2000000 {
		// A fixed 200k trigger cannot fire before a 200k model compacts.
		// Leave room for the next reply, without reducing the minimum gain
		// or the number of recent prompts that must be retained.
		if cfg.ThresholdTokens > 0 {
			cfg.ThresholdTokens = min(cfg.ThresholdTokens, r.NativeWindow*3/5)
			cfg.ColdTriggerTokens = min(cfg.ColdTriggerTokens, cfg.ThresholdTokens)
		}
		cfg.KeepRecentTokens = min(cfg.KeepRecentTokens, r.NativeWindow*3/10)
		if !pending.live && r.NativePrevious > 0 && r.NativePrevious <= r.NativeWindow {
			context = r.NativePrevious
			state.LastRequest = start
		}
	}
	if r.Approximate {
		context = max(rules.MessagesTokens(messages)-conv.lastSaved, 0)
		if state.LastRequest.IsZero() {
			state.FloorTokens = context
		}
		defer func() { state.LastRequest = start }()
	}
	pending.mark = state.Mark()
	pending.state = state
	pending.plan = rules.ApplyRequest(state, rules.Request{Messages: messages, ContextTokens: context,
		At: start, CacheTTL: ttl, WriteMultiplier: writeMultiplier, ReadMultiplier: readMultiplier, Enforced: true,
		StripThinking: pending.live && !r.FreshOnly, ReplayOnly: r.ReplayOnly || pending.live && conv.level >= 1, FreshOnly: r.FreshOnly}, cfg)
	pending.record.Rules = map[string]int64{}
	for _, change := range pending.plan.Changes {
		pending.record.Rules[change.Rule] += change.Tokens
	}
	pending.record.Saved = pending.plan.SavedTokens
	if !pending.live {
		conv.lastSaved = pending.plan.SavedTokens
		pending.recordRecall()
	}
	conv.planned++
	pending.seq = conv.planned
	pending.record.NewPrune = pending.plan.NewPrune
	pending.record.Edit = pending.plan.HistoryEdit
	if len(pending.plan.Skipped) > 0 {
		pending.record.Skipped = pending.plan.Skipped
	}
	return pending
}

func (p *Pending) recordRecall() {
	conv := p.conv
	if hits, misses := p.state.Recall(); hits+misses > conv.reportedHits+conv.reportedMisses {
		p.record.Recall = &struct{ Hits, Misses int }{hits - conv.reportedHits, misses - conv.reportedMisses}
		conv.reportedHits, conv.reportedMisses = hits, misses
	}
}

// LoadedRevision binds native completion to the state used at planning time.
func (p *Pending) LoadedRevision() [sha256.Size]byte {
	if !p.locked || p.conv == nil {
		return [sha256.Size]byte{}
	}
	return p.conv.loadedRevision
}

// Discard releases a speculative live plan without recording a request.
// Used when a native mod hands a proposal to the host before confirmation.
func (p *Pending) Discard() {
	if p != nil && p.locked {
		p.Abandon()
		p.release()
	}
}

func (p *Pending) release() {
	p.conv.mu.Unlock()
	p.engine.mu.Lock()
	p.conv.active--
	p.engine.mu.Unlock()
	p.locked = false
}

// Complete prices the request with the usage the API reported and appends the
// ledger record. A nil usage records the plan alone.
func (p *Pending) Complete(usage *pricing.Usage, at time.Time) {
	if p == nil {
		return
	}
	defer func() {
		if recover() != nil {
			p.record.Error = "complete_panic"
		}
		p.engine.append(p.record)
	}()
	if p.locked {
		defer p.release()
		if !p.record.Live {
			p.Abandon()
		}
	}
	if usage == nil || p.conv == nil {
		if p.locked && p.record.Live {
			p.recordRecall()
			p.engine.saveLocked(p.conv, p.plan.NewPrune)
		}
		return
	}
	if !p.locked {
		p.conv.mu.Lock()
		defer p.conv.mu.Unlock()
	}
	state := p.state
	if state.FloorTokens == 0 {
		state.FloorTokens = usage.PromptTokens()
	}
	// What this request would have sent without any rewriting.
	original := usage.PromptTokens()
	if p.record.Live {
		original += p.plan.SavedTokens
	}
	var after pricing.Usage
	var baseline *pricing.Usage
	if p.record.Live {
		// The usage already belongs to the condensed request; the baseline is
		// an estimate of the original one.
		after = *usage
		anchor, cold := baselineAnchor(*usage, state.LastRequest, at, p.conv.lastModel, p.model, p.conv.lastOriginal, p.plan.NewPrune || p.plan.HistoryEdit)
		if state.CacheTTL > 0 && at.Sub(state.LastRequest) > state.CacheTTL {
			anchor, cold = 0, true
		}
		estimated := estimateBaseline(*usage, original, anchor, cold)
		baseline = &estimated
	} else {
		after = estimate.Counterfactual(*usage, p.plan, state.FloorTokens)
	}
	if state == p.conv.state && p.seq >= p.conv.applied {
		state.PreviousPrompt = after.PromptTokens()
		state.LastRequest = at
		if usage.Cache1h > 0 {
			state.CacheTTL = time.Hour
		} else if usage.Cache5m > 0 {
			state.CacheTTL = 5 * time.Minute
		}
		p.conv.applied = p.seq
		p.conv.lastOriginal = original
		p.conv.lastModel = p.model
	}
	if p.locked {
		p.recordRecall()
		p.engine.saveLocked(p.conv, p.plan.NewPrune)
	}
	p.record.Usage, p.record.After = usage, &after
	p.record.Baseline = baseline
	reference := *usage
	if baseline != nil {
		reference = *baseline
	}
	before, okBefore := p.engine.prices.Price(p.model, reference)
	cost, okAfter := p.engine.prices.Price(p.model, after)
	if okBefore && okAfter {
		p.record.Priced, p.record.BeforeUSD, p.record.AfterUSD = true, before.Total(), cost.Total()
	}
}

// baselineAnchor decides how much of the original request's prompt would have
// been read from a warm cache: none when cold (a new conversation, idle over an
// hour, or evidence the cache expired), otherwise the previous request's
// original prompt. Caches are per model: after a model switch, only a read the
// provider reports shows a warm prefix, and that observed prefix is used.
// A condensed request that reads nothing shows an expired cache only when
// TokenDefrag did not rewrite history itself; rewrites never touch the system
// prompt or tools, but a new prune or history edit can move the cached prefix.
func baselineAnchor(billed pricing.Usage, last, at time.Time, lastModel, model string, previous int64, editedHistory bool) (anchor int64, cold bool) {
	switch {
	case last.IsZero(), at.Sub(last) > time.Hour:
		return 0, true
	case lastModel != "" && lastModel != model:
		if billed.CacheRead == 0 {
			return 0, true
		}
		return billed.CacheRead + billed.Input, false
	case billed.CacheRead == 0 && billed.Cache5m+billed.Cache1h > 0 && !editedHistory:
		return 0, true
	default:
		return previous, false
	}
}

// estimateBaseline models the original request's usage: its whole prompt, of
// which only what was added since the anchored prefix is a cache write when
// the cache was warm. It is an estimate, and reports label it as one.
func estimateBaseline(billed pricing.Usage, original, previous int64, cold bool) pricing.Usage {
	fresh := original - billed.Input
	write := fresh
	if !cold && previous > 0 {
		write = min(max(original-previous, 0), fresh)
	}
	cache5m, cache1h := pricing.WriteSplits(billed, write)
	return pricing.Usage{Input: billed.Input, Output: billed.Output, Cache5m: cache5m, Cache1h: cache1h, CacheRead: max(fresh-write, 0)}
}

func (e *Engine) append(record Record) {
	data, err := json.Marshal(record)
	if err != nil {
		return
	}
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(e.ledger), 0o700); err != nil {
		return
	}
	file, err := os.OpenFile(e.ledger, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = file.Write(append(data, '\n'))
	_ = file.Close()
	if e.onRecord != nil {
		e.onRecord(record)
	}
}

func fingerprint(message transcript.Message) string {
	// Claude moves cache breakpoints from the initial prompt to subsequent
	// tool results. A cache annotation must not start a new conversation.
	cloned := false
	for i, block := range message.Content {
		if _, ok := block["cache_control"]; ok {
			if !cloned {
				message.Content = slices.Clone(message.Content)
				cloned = true
			}
			message.Content[i] = maps.Clone(block)
			delete(message.Content[i], "cache_control")
		}
	}
	data, _ := json.Marshal(message.Content)
	return pseudonym(message.Role + string(data))
}

func pseudonym(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:12]
}
