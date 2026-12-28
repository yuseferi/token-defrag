// Package rules simulates TokenDefrag's deterministic conversation transformations.
// It never writes condensed content and never calls a model or a network service.
//
// See NOTICE for third-party attribution.
package rules

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"hash/maphash"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

const (
	OldTurns         = "old_turn_summary"
	StaleReads       = "stale_reads"
	RepeatedSearches = "repeated_searches"
	DuplicateResult  = "duplicate_result"
	JSONTable        = "json_table"
	GrepPaths        = "grep_paths"
	ReadOverlap      = "read_overlap"
	LargeOutputs     = "large_output_trim"
	JSONMinify       = "json_minify"
	NoiseStrip       = "noise_strip"
)

// Names lists every rule in report order.
func Names() []string {
	return []string{OldTurns, StaleReads, RepeatedSearches, DuplicateResult, JSONTable, GrepPaths, ReadOverlap, LargeOutputs, JSONMinify, NoiseStrip}
}

// Config controls simulation. Token counts are approximations except the trigger,
// which is checked against adjusted API-reported prompt usage.
type Config struct {
	// ThresholdTokens allows a summary while the prompt cache is still warm.
	// Zero, the default, waits until the cache has expired: a warm summary has
	// to earn back the cache it rebuilds, and a real paired run lost money.
	ThresholdTokens   int64 `json:"threshold_tokens"`
	KeepRecentTokens  int64 `json:"keep_recent_tokens"`
	MinKeptPrompts    int   `json:"min_kept_prompts"`
	MaxSummaryTokens  int   `json:"max_summary_tokens"`
	LargeOutputTokens int   `json:"large_output_tokens"`
	HeadLines         int   `json:"head_lines"`
	TailLines         int   `json:"tail_lines"`
	ErrorContext      int   `json:"error_context"`
	ProtectedPrompts  int   `json:"protected_prompts"`
	HistoryMinSaving  int64 `json:"history_min_saving_tokens"`
	ColdTriggerTokens int64 `json:"cold_trigger_tokens"`
	// ColdKeepTokens and ColdKeptPrompts replace the recent-turn limits when
	// the cache has expired and the whole prompt is rebuilt anyway.
	ColdKeepTokens    int64   `json:"cold_keep_tokens,omitempty"`
	ColdKeptPrompts   int     `json:"cold_kept_prompts,omitempty"`
	MinDropTokens     int64   `json:"min_drop_tokens"`
	PruneSafetyFactor float64 `json:"prune_safety_factor"`
	LosslessMinTokens int64   `json:"lossless_min_tokens"`
	Structured        string  `json:"structured,omitempty"`
	// RecoveryDir is the directory named in stubs and summaries as the place
	// where condensed originals are kept. Live mode writes them there.
	RecoveryDir string `json:"-"`
	// CollectRecovery fills Plan.Recovery with the originals of new rewrites.
	CollectRecovery bool `json:"-"`
}

func (c Config) recoveryDir() string {
	if c.RecoveryDir == "" {
		return "~/.tokendefrag"
	}
	return c.RecoveryDir
}

// RecoveryFile is an original that a new rewrite condensed. Live mode must
// store it before the condensed request is sent, so every pointer resolves.
type RecoveryFile struct {
	// Path is relative to Config.RecoveryDir.
	Path string
	// A nil Data means a replay needs the existing file.
	Data   []byte
	toolID string
}

// DefaultConfig is deliberately conservative about history edits.
func DefaultConfig() Config {
	return Config{KeepRecentTokens: 100000, MinKeptPrompts: 3,
		MaxSummaryTokens: 16000, LargeOutputTokens: 4000, HeadLines: 60, TailLines: 80,
		ErrorContext: 2, ProtectedPrompts: 3, HistoryMinSaving: 10000,
		ColdTriggerTokens: 30000, ColdKeepTokens: 20000, ColdKeptPrompts: 2, MinDropTokens: 10000, PruneSafetyFactor: 2, LosslessMinTokens: 50}
}

type rewrite struct {
	Hash, Text, Rule string
	OriginalTokens   int64
	RecoveryPath     string `json:",omitempty"`
	AnchorID         string `json:",omitempty"`
	CallHash         string `json:",omitempty"`
	// quick is a fast in-process fingerprint of the original (maphash plus
	// length), so replays need not rehash it with SHA-256 or keep its text.
	quick uint64
	// textTokens caches tokens(Text); zero means not yet computed.
	textTokens int64
	// Parts splits the saving between rules when more than one shaped the
	// rewrite, for example noise stripping followed by a large-output trim.
	Parts []part
	// Seq orders rewrites by creation, so a rejected plan can be rolled back.
	Seq uint64
}

func (r rewrite) changes(id string, fresh, created bool) []Change {
	if len(r.Parts) == 0 {
		textTokens := r.textTokens
		if textTokens == 0 {
			textTokens = tokens(r.Text)
		}
		total := r.OriginalTokens - textTokens
		return []Change{{Rule: r.Rule, Tokens: total, Fresh: fresh, Created: created, Count: 1, ToolID: id}}
	}
	out := make([]Change, 0, len(r.Parts))
	for _, item := range r.Parts {
		out = append(out, Change{Rule: item.Rule, Tokens: item.Tokens, Fresh: fresh, Created: created, Count: 1, ToolID: id})
	}
	return out
}

type prune struct {
	PrefixHash, SuffixHash, Summary string
	Boundary, KeptMessages          int
	CarriedSystems                  int    `json:",omitempty"`
	CarriedHash                     string `json:",omitempty"`
	ResumedMessages                 int    `json:",omitempty"`
	DroppedTokens                   int64
}

// Session holds frozen transformations for one reconstructed conversation.
// State is per estimator run and is not persisted.
type Session struct {
	Rewrites       map[string]rewrite
	Prunes         []prune
	FloorTokens    int64
	PreviousPrompt int64
	LastRequest    time.Time
	// CacheTTL is the cache lifetime the last response reported; zero is unknown.
	CacheTTL time.Duration
	recall   *recall
	nextSeq  uint64
}

// Request supplies the live signals available to an offline replay.
type Request struct {
	Messages        []transcript.Message
	ContextTokens   int64
	At              time.Time
	CacheTTL        time.Duration
	WriteMultiplier float64
	ReadMultiplier  float64
	Enforced        bool
	// StripThinking removes signed thinking blocks from the completed turns a
	// summary keeps. The blocks are bound to the history they followed, so
	// once that history is summarized the provider would drop or reject them.
	StripThinking bool
	// ReplayOnly replays stored rewrites and summaries but creates no new
	// ones. Live mode uses it after a provider rejected a new rewrite.
	ReplayOnly bool
	// FreshOnly permits new edits only to the current tool results.
	FreshOnly bool
}

// Change is a non-overlapping token reduction attributed to one rule.
type Change struct {
	Rule    string `json:"rule"`
	Tokens  int64  `json:"tokens"`
	Fresh   bool   `json:"fresh"`
	Created bool   `json:"created"`
	Count   int    `json:"count"`
	ToolID  string `json:"-"`
}

// Plan is a validated transformed request and its accounting metadata.
type Plan struct {
	Messages         []transcript.Message
	Changes          []Change
	NewPrune         bool
	HistoryEdit      bool
	DropThinking     bool
	FirstHistoryEdit int
	Skipped          map[string]int
	SavedTokens      int64
	ReplaySaved      int64
	FreshSaved       int64
	Recovery         []RecoveryFile
	// Applied lists every tool result whose text this plan replaced, new or
	// replayed, for adapters that edit a request in place.
	Applied []AppliedRewrite
	// Prune describes the old-turn summary in this plan, new or replayed.
	Prune *PruneInfo
}

// AppliedRewrite is one tool result's replacement text.
type AppliedRewrite struct {
	ToolID string `json:"tool_id"`
	Text   string `json:"text"`
}

// PruneInfo locates an old-turn summary in the request the plan was made from.
type PruneInfo struct {
	// Boundary is the index of the first kept message after the summarized
	// span; messages 1 to Boundary-1 are replaced by Summary.
	Boundary int
	Summary  string
	// StripEnd is the index below which kept messages lost their thinking
	// blocks, when the request asked for that.
	StripEnd int
}

// TotalSaved returns non-overlapping approximate prompt tokens removed.
func (p Plan) TotalSaved() int64 {
	var total int64
	for _, change := range p.Changes {
		if change.Tokens > 0 {
			total += change.Tokens
		}
	}
	return total
}

// FreshTokens returns tokens condensed before their first model response.
func (p Plan) FreshTokens() int64 { return p.FreshSaved }

// Apply replays stored transformations, then considers new deterministic rules.
// The legacy wrapper is kept for unit tests that do not need cache economics.
func Apply(session *Session, messages []transcript.Message, contextTokens int64, cfg Config) Plan {
	return ApplyRequest(session, Request{Messages: messages, ContextTokens: contextTokens, CacheTTL: time.Hour}, cfg)
}

// ApplyRequest replays one request using the same live-visible context that a
// proxy would have seen after its previous transformed response.
func ApplyRequest(session *Session, request Request, cfg Config) Plan {
	if session.Rewrites == nil {
		session.Rewrites = make(map[string]rewrite)
	}
	plan := Plan{Messages: shareMessages(request.Messages), FirstHistoryEdit: -1, Skipped: make(map[string]int)}
	storedPruneMatches, alreadyPruned := false, false
	if len(session.Prunes) > 0 {
		stored := session.Prunes[len(session.Prunes)-1]
		summaryIndex := 1 + stored.CarriedSystems
		if stored.Boundary > 0 && stored.Boundary < len(request.Messages) && stored.PrefixHash != "" && fingerprintMessages(request.Messages[:stored.Boundary]) == stored.PrefixHash {
			storedPruneMatches = true
		} else if stored.Boundary > 1 && len(request.Messages) > summaryIndex && len(request.Messages[summaryIndex].Content) > 0 && stringField(request.Messages[summaryIndex].Content[0], "text") == stored.Summary {
			// The client already contains the frozen summary. Its retained prefix
			// must match, but ordinary new turns may extend the suffix.
			alreadyPruned = true
			keptEnd := stored.ResumedMessages
			if keptEnd == 0 {
				keptEnd = stored.KeptMessages + stored.CarriedSystems
			}
			storedPruneMatches = keptEnd > summaryIndex && len(request.Messages) >= keptEnd &&
				stored.SuffixHash != "" && fingerprintMessages(request.Messages[summaryIndex+1:keptEnd]) == stored.SuffixHash &&
				(stored.CarriedHash == "" || fingerprintMessages(request.Messages[1:summaryIndex]) == stored.CarriedHash)
			if !storedPruneMatches {
				plan.Skipped["pruned_resume_suffix_mismatch"]++
				return plan
			}
		}
	}
	boundary := 0
	if storedPruneMatches && !alreadyPruned {
		session.observeRecall(request.Messages)
		boundary = session.Prunes[len(session.Prunes)-1].Boundary
	}
	plan.applyStoredRewrites(session, boundary, cfg)
	if storedPruneMatches && !alreadyPruned {
		stored := session.Prunes[len(session.Prunes)-1]
		plan.Changes = visibleRewrites(plan.Changes, request.Messages, stored.Boundary)
		plan.keepVisibleRecovery(request.Messages[stored.Boundary:])
		stripEnd := stored.Boundary + stored.KeptMessages - 2
		plan.Messages = appendPrune(plan.Messages, stored.Boundary, stored.Summary, request.StripThinking, stripEnd)
		plan.Prune = &PruneInfo{Boundary: stored.Boundary, Summary: stored.Summary, StripEnd: stripEnd}
		plan.Changes = append(plan.Changes, Change{Rule: OldTurns, Tokens: stored.DroppedTokens, Count: 1})
	}
	plan.ReplaySaved = plan.TotalSaved()
	plan.SavedTokens = plan.TotalSaved()
	replayPruned := shareMessages(plan.Messages)
	if request.Enforced && storedPruneMatches && len(session.Prunes) > 0 {
		plan.DropThinking = true
	}
	lastTurn := lastConversationTurn(plan.Messages)
	isPrompt := lastTurn >= 0 && userPrompt(plan.Messages[lastTurn])

	if isPrompt && request.ContextTokens > 0 && !request.FreshOnly {
		cold := session.LastRequest.IsZero() || (!request.At.IsZero() && request.At.Sub(session.LastRequest) > request.CacheTTL)
		trigger := cfg.ThresholdTokens
		if cold && cfg.ColdTriggerTokens > 0 && (trigger <= 0 || cfg.ColdTriggerTokens < trigger) {
			trigger = cfg.ColdTriggerTokens
		}
		droppedBefore := int64(0)
		if storedPruneMatches && len(session.Prunes) > 0 {
			droppedBefore = session.Prunes[len(session.Prunes)-1].DroppedTokens
		}
		unpruned := max(request.ContextTokens-session.FloorTokens, 0) + droppedBefore
		if trigger > 0 && unpruned-droppedBefore > trigger && !alreadyPruned && !request.ReplayOnly {
			originalPlan := Plan{Messages: shareMessages(request.Messages), Skipped: plan.Skipped}
			if originalPlan.newPrune(session, request, cfg, cold, unpruned, storedPruneMatches) {
				latest := session.Prunes[len(session.Prunes)-1]
				// Recheck references against the new suffix: a retained duplicate
				// may have lost its original to this summary.
				plan.Messages = shareMessages(request.Messages)
				plan.Applied, plan.Changes, plan.Recovery = nil, nil, nil
				plan.applyStoredRewrites(session, latest.Boundary, cfg)
				plan.ReplaySaved = plan.TotalSaved()
				plan.Changes = append(plan.Changes, originalPlan.Changes...)
				plan.Recovery = append(plan.Recovery, originalPlan.Recovery...)
				plan.Messages = appendPrune(plan.Messages, latest.Boundary, latest.Summary, request.StripThinking, len(request.Messages))
				// Plugins may resume with rewritten content; fingerprint the sent suffix
				// (including any stripped thinking) rather than the original suffix.
				summaryIndex := 1 + latest.CarriedSystems
				session.Prunes[len(session.Prunes)-1].SuffixHash = fingerprintMessages(plan.Messages[summaryIndex+1:])
				session.Prunes[len(session.Prunes)-1].ResumedMessages = len(plan.Messages)
				plan.Prune = &PruneInfo{Boundary: latest.Boundary, Summary: latest.Summary, StripEnd: len(request.Messages)}
				plan.NewPrune = true
				plan.HistoryEdit = true
				plan.DropThinking = originalPlan.DropThinking
				plan.SavedTokens = plan.TotalSaved()
				plan.validatePairing()
				return plan
			}
			plan.Messages = replayPruned
		}
	}

	if cfg.CollectRecovery && plan.Prune != nil {
		stored := session.Prunes[len(session.Prunes)-1]
		plan.Recovery = append(plan.Recovery, RecoveryFile{Path: historyPath(stored.PrefixHash)})
	}
	if request.ReplayOnly {
		plan.SavedTokens = plan.TotalSaved()
		plan.validatePairing()
		return plan
	}
	plan.addFreshTrims(session, cfg)
	plan.FreshSaved = 0
	for _, change := range plan.Changes {
		if change.Fresh {
			plan.FreshSaved += change.Tokens
		}
	}
	switch {
	case request.FreshOnly:
	case isPrompt && request.StripThinking && hasThinking(plan.Messages):
		// Editing older results would change the history that signed
		// thinking blocks are bound to. Only a summary (which strips them) is
		// safe, so in live mode these edits wait until there is none.
		plan.Skipped["history_edit_before_thinking"]++
	case isPrompt:
		plan.addHistoryBatch(session, cfg, request)
	}
	plan.SavedTokens = plan.TotalSaved()
	plan.validatePairing()
	return plan
}

func (p *Plan) applyStoredRewrites(session *Session, start int, cfg Config) {
	if len(session.Rewrites) == 0 {
		return
	}
	calls := toolCalls(p.Messages[start:])
	var results *resultIndex
	for mi := start; mi < len(p.Messages); mi++ {
		for bi := range p.Messages[mi].Content {
			block := p.Messages[mi].Content[bi]
			if kind(block) != "tool_result" {
				continue
			}
			id := stringField(block, "tool_use_id")
			stored, ok := session.Rewrites[id]
			if !ok {
				continue
			}
			text, ok := resultText(block)
			if !ok || !textOnlyResult(block) || (quickHash(text) != stored.quick && hashText(text) != stored.Hash) {
				p.Skipped["rewrite_fingerprint_mismatch"]++
				continue
			}
			if protectedTool(calls[id]) || !cfg.canReplay(stored, calls[id], block) {
				continue
			}
			if stored.Rule == StaleReads || stored.Rule == RepeatedSearches || stored.Rule == DuplicateResult || stored.Rule == ReadOverlap {
				if results == nil {
					results = indexResults(p.Messages[start:], calls, session)
				}
				if !results.validReplay(id, stored) {
					p.Skipped["rewrite_fingerprint_mismatch"]++
					continue
				}
			}
			setContent(&p.Messages[mi].Content[bi], replacementContent(block, stored.Text))
			if stored.Rule == GrepPaths && results != nil {
				// References later in this replay can use this complete match list.
				if evidence, ok := results.byID[id]; ok {
					evidence.rewritten = false
					results.byID[id] = evidence
				}
			}
			p.Messages[mi].Edited = true
			p.Applied = append(p.Applied, AppliedRewrite{ToolID: id, Text: stored.Text})
			if stored.RecoveryPath != "" {
				p.Recovery = append(p.Recovery, RecoveryFile{Path: stored.RecoveryPath, toolID: id})
			}
			if stored.OriginalTokens == 0 {
				stored.OriginalTokens = tokens(text)
				session.Rewrites[id] = stored
			}
			p.Changes = append(p.Changes, stored.changes(id, false, false)...)
		}
	}
}

func (p *Plan) keepVisibleRecovery(messages []transcript.Message) {
	if len(p.Recovery) == 0 {
		return
	}
	visible := visibleToolResults(messages)
	kept := p.Recovery[:0]
	for _, file := range p.Recovery {
		if visible[file.toolID] {
			kept = append(kept, file)
		}
	}
	p.Recovery = kept
}

func visibleRewrites(changes []Change, messages []transcript.Message, boundary int) []Change {
	visible := make(map[string]bool)
	if boundary < len(messages) {
		visible = visibleToolResults(messages[boundary:])
	}
	kept := make([]Change, 0, len(changes))
	for _, change := range changes {
		if change.ToolID != "" && visible[change.ToolID] {
			kept = append(kept, change)
		}
	}
	return kept
}

func visibleToolResults(messages []transcript.Message) map[string]bool {
	visible := make(map[string]bool)
	for _, message := range messages {
		for _, block := range message.Content {
			if kind(block) == "tool_result" {
				visible[stringField(block, "tool_use_id")] = true
			}
		}
	}
	return visible
}

func (p *Plan) newPrune(session *Session, request Request, cfg Config, cold bool, unpruned int64, storedPruneMatches bool) bool {
	after := 1
	if storedPruneMatches && len(session.Prunes) > 0 {
		after = session.Prunes[len(session.Prunes)-1].Boundary
	}
	if cold && cfg.ColdKeepTokens > 0 {
		cfg.KeepRecentTokens = min(cfg.KeepRecentTokens, cfg.ColdKeepTokens)
	}
	if cold && cfg.ColdKeptPrompts > 0 {
		cfg.MinKeptPrompts = min(cfg.MinKeptPrompts, cfg.ColdKeptPrompts)
	}
	boundary := chooseBoundaryAfter(p.Messages, cfg, after, unpruned)
	if boundary < 2 {
		return false
	}
	for _, message := range p.Messages[1:boundary] {
		if message.Role == "system" && message.ClearAt != "" && message.ClearAt != "never" {
			// Moving a scoped instruction to another turn can reactivate it or
			// change when it expires. Keep the original history in that case.
			p.Skipped["prune_turn_scoped_system_message"]++
			return false
		}
	}
	if request.Enforced && hasThinking(p.Messages[boundary:]) {
		p.DropThinking = true
	}
	if p.Messages[0].Role != "user" || p.Messages[boundary].Role != "user" || !userPrompt(p.Messages[boundary]) {
		return false
	}
	digest := fingerprintMessages(p.Messages[:boundary])
	if digest == "" {
		return false
	}
	summary := buildSummary(p.Messages, boundary, cfg.MaxSummaryTokens, digest[:16], cfg.recoveryDir())
	candidate := appendPrune(p.Messages, boundary, summary, false, 0)
	carried := len(candidate) - (len(p.Messages) - boundary + 2)
	carriedMessages := candidate[1 : 1+carried]
	removedTokens := messageTokens(p.Messages[1:boundary]) - messageTokens(carriedMessages)
	dropped := int64(float64(removedTokens)*pruneScale(p.Messages, unpruned)) - tokens(summary)
	if dropped <= 0 {
		return false
	}
	droppedBefore := int64(0)
	if storedPruneMatches && len(session.Prunes) > 0 {
		droppedBefore = session.Prunes[len(session.Prunes)-1].DroppedTokens
	}
	gain := dropped - droppedBefore
	if gain < cfg.MinDropTokens {
		p.Skipped["prune_below_min_drop"]++
		return false
	}
	kept := max(unpruned-dropped, 0)
	if !cold && request.ReadMultiplier > 0 && gain > 0 {
		nStar := (request.WriteMultiplier*float64(kept) - request.ReadMultiplier*float64(kept+gain)) / (request.ReadMultiplier * float64(gain))
		if float64(countPrompts(p.Messages)) < cfg.PruneSafetyFactor*nStar {
			p.Skipped["prune_deferred_break_even"]++
			return false
		}
	}
	if cfg.CollectRecovery {
		var history bytes.Buffer
		for _, message := range p.Messages[1:boundary] {
			line, _ := json.Marshal(message)
			history.Write(append(line, '\n'))
		}
		p.Recovery = append(p.Recovery, RecoveryFile{Path: historyPath(digest), Data: history.Bytes()})
	}
	session.startRecall(p.Messages, boundary, summary)
	stored := prune{PrefixHash: digest, Summary: summary,
		Boundary: boundary, KeptMessages: len(p.Messages) - boundary + 2, DroppedTokens: dropped, CarriedSystems: carried}
	if carried > 0 {
		stored.CarriedHash = fingerprintMessages(carriedMessages)
	}
	session.Prunes = []prune{stored}
	p.Messages = candidate
	// Keep the attribution non-overlapping with output rewrites inside the prune.
	p.SavedTokens = dropped
	p.Changes = []Change{{Rule: OldTurns, Tokens: dropped, Created: true, Count: 1}}
	p.NewPrune = true
	p.HistoryEdit = true
	p.FirstHistoryEdit = after
	return true
}

func (p *Plan) addFreshTrims(session *Session, cfg Config) {
	last := lastConversationTurn(p.Messages)
	if last < 0 || userPrompt(p.Messages[last]) {
		return
	}
	recent := recentMessages(p.Messages[:last+1])
	calls := toolCalls(recent)
	var results *resultIndex
	for bi, block := range p.Messages[last].Content {
		id := stringField(block, "tool_use_id")
		if kind(block) != "tool_result" || protectedTool(calls[id]) {
			continue
		}
		if _, done := session.Rewrites[id]; done {
			continue
		}
		if duplicateTool(calls[id]) {
			if results == nil {
				results = indexResults(recent, calls, session)
			}
			if p.deduplicate(session, results, id, last, bi) {
				continue
			}
			if cfg.enabled("overlap") && strings.EqualFold(stringField(calls[id], "name"), "read") {
				if bounds, ok := readBounds(calls[id]); ok && !bounds.whole {
					p.tryOverlap(session, last, bi, results, id, cfg)
					continue
				}
			}
		}
		if cfg.Structured != "" && p.tryStructured(session, last, bi, calls[id], cfg) {
			continue
		}
		if printsFile(calls[id]) {
			continue
		}
		p.considerTrim(session, last, bi, true, cfg)
	}
}

func lastConversationTurn(messages []transcript.Message) int {
	last := len(messages) - 1
	for last >= 0 && messages[last].Role == "system" {
		last--
	}
	return last
}

func (p *Plan) addHistoryBatch(session *Session, cfg Config, request Request) {
	enforced := request.Enforced
	calls := toolCalls(p.Messages)
	results := indexResults(p.Messages, calls, session)
	pinned := make(map[string]bool)
	for _, r := range session.Rewrites {
		pinned[r.AnchorID] = true
	}
	protected := protectedBoundary(p.Messages, cfg.ProtectedPrompts)
	type candidate struct {
		mi, bi                           int
		text, rule, id, original, anchor string
	}
	var candidates []candidate
	var savings int64
	for mi, message := range p.Messages {
		for bi, block := range message.Content {
			if kind(block) != "tool_result" || mi >= protected {
				continue
			}
			id := stringField(block, "tool_use_id")
			if _, done := session.Rewrites[id]; done || pinned[id] {
				continue
			}
			original, ok := resultText(block)
			if !ok || !textOnlyResult(block) || (enforced && hasThinking(p.Messages[mi+1:])) {
				continue
			}
			rule := RepeatedSearches
			if isRead(stringField(calls[id], "name")) {
				rule = StaleReads
			}
			if tokens(original) < 50 || (rule == StaleReads && tokens(original) < 200) {
				continue
			}
			anchor := results.findReference(id, rule)
			if anchor == "" {
				continue
			}
			replacement := referenceText(anchor)
			if tokens(original)-tokens(replacement) > 0 {
				pinned[anchor] = true
				candidates = append(candidates, candidate{mi, bi, replacement, rule, id, original, anchor})
				savings += tokens(original) - tokens(replacement)
			}
		}
	}
	// Trimming old output is batched with stale results; fresh trimming is separate.
	selected := make(map[string]bool, len(candidates))
	for _, item := range candidates {
		selected[item.id] = true
	}
	for mi, message := range p.Messages {
		for bi, block := range message.Content {
			if kind(block) != "tool_result" || mi >= protected || (enforced && hasThinking(p.Messages[mi+1:])) {
				continue
			}
			id := stringField(block, "tool_use_id")
			name := stringField(calls[id], "name")
			if _, done := session.Rewrites[id]; done || selected[id] || pinned[id] || protectedTool(calls[id]) || printsFile(calls[id]) || isSearch(name) {
				continue
			}
			original, ok := resultText(block)
			if !ok || !textOnlyResult(block) || tokens(original) <= int64(cfg.LargeOutputTokens) {
				continue
			}
			if cfg.enabled("json") && jsonDocument(original) {
				continue
			}
			replacement := trimOutput(original, cfg, id, trimDigest(original))
			if tokens(replacement)*4 <= tokens(original)*3 {
				candidates = append(candidates, candidate{mi, bi, replacement, LargeOutputs, id, original, ""})
				savings += tokens(original) - tokens(replacement)
			}
		}
	}
	if savings < cfg.HistoryMinSaving {
		p.Skipped["history_batch_below_break_even"]++
		return
	}
	if !historyEditPays(session, request, cfg, savings, countPrompts(p.Messages)) {
		p.Skipped["history_batch_deferred_break_even"]++
		return
	}
	for _, item := range candidates {
		var recoveryPath string
		if item.rule == LargeOutputs {
			recoveryPath = p.recover(cfg, trimDigest(item.original), item.original)
		}
		parts := []part{{Rule: item.rule, Tokens: tokens(item.original) - tokens(item.text)}}
		p.replaceParts(session, item.mi, item.bi, item.original, item.text, parts, false, recoveryPath)
		if item.anchor != "" {
			session.setAnchor(item.id, item.anchor)
		}
	}
}

// historyEditPays applies the same cache economics as a prune to a batch of
// older tool-result rewrites. Editing history invalidates the cached prefix
// after the system floor, so the edit call writes the whole conversation once
// instead of reading it. It pays only if enough later calls read the shorter
// prefix. A cold cache is rewritten anyway, so the edit is then free.
func historyEditPays(session *Session, request Request, cfg Config, saved int64, calls int) bool {
	if request.ReadMultiplier <= 0 || request.WriteMultiplier <= 0 || cfg.PruneSafetyFactor <= 0 {
		return true
	}
	cold := session.LastRequest.IsZero() || (!request.At.IsZero() && request.At.Sub(session.LastRequest) > request.CacheTTL)
	if cold {
		return true
	}
	history := max(request.ContextTokens-session.FloorTokens, 0)
	once := request.WriteMultiplier*float64(max(history-saved, 0)) - request.ReadMultiplier*float64(history)
	if once <= 0 {
		return true
	}
	breakEven := once / (request.ReadMultiplier * float64(saved))
	return float64(calls) >= cfg.PruneSafetyFactor*breakEven
}

func (p *Plan) considerTrim(session *Session, mi, bi int, fresh bool, cfg Config) {
	block := p.Messages[mi].Content[bi]
	if kind(block) != "tool_result" {
		return
	}
	id := stringField(block, "tool_use_id")
	if _, done := session.Rewrites[id]; done {
		return
	}
	// A rewrite replaces the whole result with text, so results that also
	// carry an image or document are never rewritten.
	original, ok := resultText(block)
	if !ok || !textOnlyResult(block) {
		return
	}
	replacement, parts := original, []part(nil)
	if fresh && cfg.LosslessMinTokens > 0 {
		replacement, parts = losslessRewrite(original, cfg.LosslessMinTokens, int64(cfg.LargeOutputTokens))
	}
	replacementTokens := tokens(replacement)
	var recoveryPath string
	if replacementTokens > int64(cfg.LargeOutputTokens) {
		digest := trimDigest(original)
		trimmed := trimOutput(replacement, cfg, id, digest)
		if trimmedTokens := tokens(trimmed); trimmedTokens*4 <= replacementTokens*3 {
			recoveryPath = p.recover(cfg, digest, original)
			parts = append(parts, part{Rule: LargeOutputs, Tokens: replacementTokens - trimmedTokens})
			replacement = trimmed
		}
	}
	if len(parts) == 0 {
		return
	}
	// Normalization can hide details such as terminal hyperlink targets even
	// when the result is small enough to avoid a large-output trim.
	if len(parts) == 1 && parts[0].Rule == NoiseStrip {
		digest := trimDigest(original)
		withNote := replacement + "\n" + outputRecoveryNote(cfg, id, digest)
		parts[0].Tokens -= tokens(withNote) - replacementTokens
		if parts[0].Tokens < cfg.LosslessMinTokens {
			return
		}
		recoveryPath = p.recover(cfg, digest, original)
		replacement = withNote
	}
	p.replaceParts(session, mi, bi, original, replacement, parts, fresh, recoveryPath)
}

func (p *Plan) replaceParts(session *Session, mi, bi int, original, replacement string, parts []part, fresh bool, recoveryPath string) {
	id := stringField(p.Messages[mi].Content[bi], "tool_use_id")
	if id == "" || replacement == "" || tokens(replacement) >= tokens(original) {
		return
	}
	setContent(&p.Messages[mi].Content[bi], replacementContent(p.Messages[mi].Content[bi], replacement))
	p.Messages[mi].Edited = true
	p.Applied = append(p.Applied, AppliedRewrite{ToolID: id, Text: replacement})
	stored := rewrite{Hash: hashText(original), Text: replacement, Rule: parts[len(parts)-1].Rule, OriginalTokens: tokens(original), quick: quickHash(original), textTokens: tokens(replacement)}
	stored.RecoveryPath = recoveryPath
	if len(parts) > 1 {
		stored.Parts = parts
	}
	session.nextSeq++
	stored.Seq = session.nextSeq
	session.Rewrites[id] = stored
	p.Changes = append(p.Changes, stored.changes(id, fresh, true)...)
	if !fresh {
		p.HistoryEdit = true
		if p.FirstHistoryEdit < 0 || mi < p.FirstHistoryEdit {
			p.FirstHistoryEdit = mi
		}
	}
}

func (p *Plan) validatePairing() {
	calls := make(map[string]bool)
	for _, message := range p.Messages {
		for _, block := range message.Content {
			if kind(block) == "tool_use" {
				calls[stringField(block, "id")] = true
			}
			if kind(block) == "tool_result" {
				id := stringField(block, "tool_use_id")
				if id != "" && !calls[id] {
					p.Skipped["orphaned_tool_result_in_transcript"]++
				}
			}
		}
	}
}

func chooseBoundaryAfter(messages []transcript.Message, cfg Config, after int, unpruned int64) int {
	if after < 1 {
		after = 1
	}
	var prompts []int
	for i := after + 1; i < len(messages); i++ {
		if userPrompt(messages[i]) {
			prompts = append(prompts, i)
		}
	}
	if len(prompts) < cfg.MinKeptPrompts {
		return -1
	}
	candidates := prompts[:len(prompts)-cfg.MinKeptPrompts+1]
	sizes := make([]int64, len(messages))
	estimated := int64(0)
	for i := range messages {
		sizes[i] = messageToken(messages[i])
		if i > 0 {
			estimated += sizes[i]
		}
	}
	scale := 1.0
	if estimated > 0 {
		scale = max(1, float64(unpruned)/float64(estimated))
	}
	suffix := make([]int64, len(messages)+1)
	for i := len(messages) - 1; i >= 0; i-- {
		suffix[i] = suffix[i+1] + sizes[i]
	}
	for _, boundary := range candidates {
		if float64(suffix[boundary])*scale <= float64(cfg.KeepRecentTokens) {
			return boundary
		}
	}
	return candidates[len(candidates)-1]
}

func pruneScale(messages []transcript.Message, unpruned int64) float64 {
	estimated := messageTokens(messages[1:])
	if estimated <= 0 {
		return 1
	}
	return max(1, float64(unpruned)/float64(estimated))
}

func countPrompts(messages []transcript.Message) int {
	count := 0
	for _, message := range messages {
		if message.Role == "user" {
			count++
		}
	}
	return count
}

func appendPrune(messages []transcript.Message, boundary int, summary string, strip bool, stripEnd int) []transcript.Message {
	out := make([]transcript.Message, 0, len(messages)-boundary+2)
	out = append(out, shareMessage(messages[0]))
	// Keep persistent system messages in their original order and role. They
	// form a system section after the first user turn, before the summary.
	for _, message := range messages[1:boundary] {
		if message.Role == "system" {
			out = append(out, shareMessage(message))
		}
	}
	out = append(out, transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": "text", "text": summary}}})
	for i, message := range messages[boundary:] {
		kept := shareMessage(message)
		if strip && boundary+i < stripEnd {
			kept = withoutThinking(kept)
			// A thinking-only assistant message has no content to send after
			// stripping. Keep pre-existing empty messages for validation.
			if message.Role == "assistant" && len(message.Content) > 0 && len(kept.Content) == 0 {
				continue
			}
		}
		out = append(out, kept)
	}
	return out
}

// withoutThinking drops thinking and redacted_thinking blocks from a message.
func withoutThinking(message transcript.Message) transcript.Message {
	content := make([]transcript.Block, 0, len(message.Content))
	for _, block := range message.Content {
		if kind := kind(block); kind == "thinking" || kind == "redacted_thinking" {
			continue
		}
		content = append(content, block)
	}
	if len(content) != len(message.Content) {
		message.Content, message.Edited = content, true
	}
	return message
}

// recover names the file by the original bytes, so two originals that
// normalize to the same text still have separate recovery pointers.
func (p *Plan) recover(cfg Config, digest, original string) string {
	if !cfg.CollectRecovery {
		return ""
	}
	path := condensedPath(digest)
	p.Recovery = append(p.Recovery, RecoveryFile{Path: path, Data: []byte(original)})
	return path
}

func condensedPath(digest string) string {
	return "condensed/" + digest + ".txt"
}

func historyPath(digest string) string {
	return "history/" + digest[:16] + ".jsonl"
}

var quickSeed = maphash.MakeSeed()

// quickHash identifies text within this process; a zero value never matches.
func quickHash(text string) uint64 {
	return maphash.String(quickSeed, text) ^ uint64(len(text))<<1 | 1
}

func trimDigest(text string) string {
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:])[:16]
}

// TrimStandalone cleans and trims a single large output. A hook cannot verify
// references into earlier messages. Store the original before using the result.
func TrimStandalone(original, id, command, home string, allowTrim bool) (string, RecoveryFile) {
	if command == "" || protectedPath.MatchString(command) || strings.Contains(original, "[TokenDefrag:") {
		return "", RecoveryFile{}
	}
	cfg := DefaultConfig()
	cfg.RecoveryDir = home
	before := tokens(original)
	if before <= int64(cfg.LargeOutputTokens) {
		return "", RecoveryFile{}
	}
	digest := trimDigest(original)
	cleaned, _ := losslessRewrite(original, cfg.LosslessMinTokens, int64(cfg.LargeOutputTokens))
	trimmed := cleaned + "\n" + outputRecoveryNote(cfg, id, digest)
	if size := tokens(cleaned); allowTrim && size > int64(cfg.LargeOutputTokens) {
		if candidate := trimOutput(cleaned, cfg, id, digest); tokens(candidate)*4 <= size*3 {
			trimmed = candidate
		}
	}
	if tokens(trimmed)*4 > before*3 || len(trimmed) >= len(original) {
		return "", RecoveryFile{}
	}
	return trimmed, RecoveryFile{Path: condensedPath(digest), Data: []byte(original)}
}

// sameProgress compares line shapes without allocating normalized strings.
// Only decimal counters may differ. This is a retention hint, never a reason
// to delete or deduplicate a line.
func sameProgress(a, b string) bool {
	if a == b {
		return true
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	for len(a) > 0 && len(b) > 0 {
		if digit(a[0]) && digit(b[0]) {
			for len(a) > 0 && digit(a[0]) {
				a = a[1:]
			}
			for len(b) > 0 && digit(b[0]) {
				b = b[1:]
			}
			continue
		}
		if a[0] != b[0] {
			return false
		}
		a, b = a[1:], b[1:]
	}
	return len(a) == 0 && len(b) == 0
}

// A single progress template can surround the only useful fact in a log.
// Find a majority candidate in constant space, then require an 80% match.
func dominantProgress(lines []string) string {
	if len(lines) < 20 {
		return ""
	}
	var candidate string
	votes := 0
	for _, line := range lines {
		switch {
		case votes == 0:
			candidate, votes = line, 1
		case sameProgress(candidate, line):
			votes++
		default:
			votes--
		}
	}
	if strings.TrimSpace(candidate) == "" || votes*5 < len(lines)*3 {
		return ""
	}
	count := 0
	for _, line := range lines {
		if sameProgress(candidate, line) {
			count++
		}
	}
	if count*5 < len(lines)*4 {
		return ""
	}
	return candidate
}

func trimOutput(original string, cfg Config, id, digest string) string {
	lines := strings.Split(original, "\n")
	keep := make(map[int]bool)
	for i := 0; i < len(lines) && i < cfg.HeadLines; i++ {
		keep[i] = true
	}
	for i := max(0, len(lines)-cfg.TailLines); i < len(lines); i++ {
		keep[i] = true
	}
	progress := dominantProgress(lines)
	for i, line := range lines {
		if diagnosticLine(line) || (progress != "" && !sameProgress(progress, line)) {
			for j := max(0, i-cfg.ErrorContext); j <= min(len(lines)-1, i+cfg.ErrorContext); j++ {
				keep[j] = true
			}
		}
	}
	indices := make([]int, 0, len(keep))
	for i := range keep {
		indices = append(indices, i)
	}
	sort.Ints(indices)
	var out []string
	previous := -2
	for _, i := range indices {
		if i != previous+1 && previous >= 0 {
			out = append(out, fmt.Sprintf("… [TokenDefrag: lines %d-%d omitted] …", previous+2, i))
		}
		out = append(out, lines[i])
		previous = i
	}
	if previous+1 < len(lines) {
		out = append(out, fmt.Sprintf("… [TokenDefrag: lines %d-%d omitted] …", previous+2, len(lines)))
	}
	out = append(out, fmt.Sprintf("[TokenDefrag: kept head, tail, and detected diagnostics from %d lines.]", len(lines)), outputRecoveryNote(cfg, id, digest))
	return strings.Join(out, "\n")
}

func outputRecoveryNote(cfg Config, id, digest string) string {
	return fmt.Sprintf("[TokenDefrag: full output in live mode: %s/%s (tool result %s).]", cfg.recoveryDir(), condensedPath(digest), id)
}

var sourceLocation = regexp.MustCompile(`(?:^|[\s("'])(?:[A-Za-z]:)?[\w./\\-]+\.[\w+-]+:[0-9]+(?::[0-9]+)?(?:\W|$)`)

func diagnosticLine(line string) bool {
	if errorLine(line) || (strings.ContainsRune(line, ':') && sourceLocation.MatchString(line)) {
		return true
	}
	trimmed := strings.TrimLeft(line, " \t")
	return strings.HasPrefix(trimmed, "Caused by:") || strings.HasPrefix(trimmed, "Suppressed:") ||
		(len(trimmed) < len(line) && (strings.HasPrefix(trimmed, "at ") || strings.HasPrefix(trimmed, `File "`)))
}

var errorPattern = regexp.MustCompile(`(?i)(?:\berrors?\b|\bexception\b|\btraceback\b|\bfail(?:ed|ure|ing|s)?\b|\bfatal\b|\bpanic(?:ked)?\b|\bassert(?:ion)?\b|\bdenied\b|\bcannot\b|\bunable\b|not found|✗|✘|❌)`)

var errorKeywords = []string{"error", "exception", "traceback", "fail", "fatal", "panic", "assert", "denied", "cannot", "unable"}

// errorWords lists each keyword's allowed endings; the whole word must be one
// of these, bounded by non-word characters, as in errorPattern.
var errorWords = map[string][]string{
	"error": {"", "s"}, "exception": {""}, "traceback": {""}, "fail": {"", "ed", "ure", "ing", "s"},
	"fatal": {""}, "panic": {"", "ked"}, "assert": {"", "ion"}, "denied": {""}, "cannot": {""}, "unable": {""},
}

// errorLine is an allocation-free equivalent of errorPattern for ASCII text.
// Lines with non-ASCII letters fall back to the regex, which also handles
// Unicode case folding.
func errorLine(line string) bool {
	if strings.Contains(line, "✗") || strings.Contains(line, "✘") || strings.Contains(line, "❌") {
		return true
	}
	for i := 0; i < len(line); i++ {
		if line[i] >= 0x80 {
			return errorPattern.MatchString(line)
		}
	}
	if containsFold(line, "not found") {
		return true
	}
	for i := 0; i < len(line); i++ {
		if i > 0 && wordByte(line[i-1]) {
			continue
		}
		for _, keyword := range errorKeywords {
			if !hasPrefixFold(line[i:], keyword) {
				continue
			}
			rest := line[i+len(keyword):]
			for _, ending := range errorWords[keyword] {
				if hasPrefixFold(rest, ending) && (len(rest) == len(ending) || !wordByte(rest[len(ending)])) {
					return true
				}
			}
		}
	}
	return false
}

func wordByte(c byte) bool {
	return c == '_' || ('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

func hasPrefixFold(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for j := 0; j < len(lowerPrefix); j++ {
		c := s[j]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[j] {
			return false
		}
	}
	return true
}

func containsFold(s, lowerSub string) bool {
	for i := 0; i+len(lowerSub) <= len(s); i++ {
		if hasPrefixFold(s[i:], lowerSub) {
			return true
		}
	}
	return false
}

func toolCalls(messages []transcript.Message) map[string]transcript.Block {
	out := make(map[string]transcript.Block)
	for _, message := range messages {
		for _, block := range message.Content {
			if kind(block) == "tool_use" {
				id := stringField(block, "id")
				if _, seen := out[id]; seen {
					out[id] = nil // ambiguous tool identity
				} else {
					out[id] = block
				}
			}
		}
	}
	return out
}

var systemReminderPattern = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>`)

func userPrompt(message transcript.Message) bool {
	if message.Role != "user" {
		return false
	}
	found := false
	for _, block := range message.Content {
		if kind(block) == "tool_result" {
			return false
		}
		if !found && kind(block) == "text" {
			found = hasPromptText(stringField(block, "text"))
		}
	}
	return found
}

// hasPromptText reports whether text has anything outside system reminders.
func hasPromptText(text string) bool {
	if !strings.Contains(text, "<system-reminder>") {
		return strings.TrimSpace(text) != ""
	}
	return strings.TrimSpace(systemReminderPattern.ReplaceAllString(text, "")) != ""
}

func protectedBoundary(messages []transcript.Message, count int) int {
	seen := 0
	for i := len(messages) - 1; i >= 0; i-- {
		if userPrompt(messages[i]) {
			seen++
			if seen == count {
				return i
			}
		}
	}
	return 0
}

func hasThinking(messages []transcript.Message) bool {
	for _, message := range messages {
		for _, block := range message.Content {
			if kind(block) == "thinking" || kind(block) == "redacted_thinking" {
				return true
			}
		}
	}
	return false
}

func isRead(name string) bool {
	return strings.EqualFold(name, "read") || strings.EqualFold(name, "notebookread")
}

var printCommand = regexp.MustCompile(`^\s*(?:cat|nl|head|tail|sed\s+-n)\s+[^|;&<>\n]+$`)

// printsFile reports whether the agent asked for a file's own text. In a real
// paired run it reopened every shortened file to get the rest, which cost more
// than sending it once. Logs are still command output.
func printsFile(call transcript.Block) bool {
	if isRead(stringField(call, "name")) {
		return true
	}
	input, _ := call["input"].(map[string]any)
	command := stringField(input, "command")
	return printCommand.MatchString(command) && !strings.Contains(command, ".log")
}

func isEdit(name string) bool {
	return strings.EqualFold(name, "edit") || strings.EqualFold(name, "write") || strings.EqualFold(name, "multiedit")
}
func isSearch(name string) bool {
	return strings.EqualFold(name, "grep") || strings.EqualFold(name, "glob") || strings.Contains(strings.ToLower(name), "search")
}
func toolPath(name string, block transcript.Block) string {
	input, _ := block["input"].(map[string]any)
	for _, key := range []string{"file_path", "filePath", "path", "notebook_path"} {
		if value, ok := input[key].(string); ok && (isRead(name) || isEdit(name)) {
			return value
		}
	}
	return ""
}

type readRange struct {
	start, end int64 // half-open, if not whole
	whole      bool
}

// readBounds only accepts complete, unambiguous ranges. An omitted offset
// or limit on its own is deliberately not guessed to mean a particular end.
func readBounds(block transcript.Block) (readRange, bool) {
	input, ok := block["input"].(map[string]any)
	if !ok {
		return readRange{}, false
	}
	offset, hasOffset := input["offset"]
	limit, hasLimit := input["limit"]
	if !hasOffset && !hasLimit {
		return readRange{whole: true}, true
	}
	if !hasOffset || !hasLimit {
		return readRange{}, false
	}
	start, ok := rangeInteger(offset)
	if !ok || start < 0 {
		return readRange{}, false
	}
	length, ok := rangeInteger(limit)
	if !ok || length <= 0 || start > math.MaxInt64-length {
		return readRange{}, false
	}
	return readRange{start: start, end: start + length}, true
}

func rangeInteger(value any) (int64, bool) {
	switch n := value.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case json.Number:
		v, err := strconv.ParseInt(string(n), 10, 64)
		return v, err == nil
	case float64:
		// JSON decoded to float64 loses integer precision above 2^53.
		if n >= 0 && n <= 1<<53 && math.Trunc(n) == n {
			return int64(n), true
		}
	}
	return 0, false
}

func replacementContent(block transcript.Block, text string) any {
	if _, ok := block["content"].(string); ok {
		return text
	}
	content, ok := block["content"].([]any)
	if !ok {
		return text
	}
	result := map[string]any{"type": "text", "text": text}
	for _, inner := range content {
		if item, ok := inner.(map[string]any); ok {
			if marker, found := item["cache_control"]; found {
				result["cache_control"] = marker
			}
		}
	}
	return []any{result}
}

func resultText(block transcript.Block) (string, bool) {
	switch content := block["content"].(type) {
	case string:
		return content, true
	case []any:
		var parts []string
		for _, item := range content {
			if inner, ok := item.(map[string]any); ok && kind(inner) == "text" {
				parts = append(parts, stringField(inner, "text"))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n"), true
		}
	}
	return "", false
}

func messageTokens(messages []transcript.Message) int64 {
	var total int64
	for _, m := range messages {
		total += messageToken(m)
	}
	return total
}
func messageToken(message transcript.Message) int64 {
	var total int64
	for _, block := range message.Content {
		switch kind(block) {
		case "text":
			total += tokens(stringField(block, "text"))
		case "thinking":
			total += tokens(stringField(block, "thinking"))
		case "tool_use":
			total += tokens(toolInputJSON(block))
		case "tool_result":
			total += resultTokens(block)
		case "image":
			total += imageTokens(block)
		}
	}
	return total
}

// MessagesTokens approximates the prompt size of messages.
func MessagesTokens(messages []transcript.Message) int64 { return messageTokens(messages) }

// Tokens is the estimator's documented ~4 Unicode characters/token heuristic.
func Tokens(text string) int64 { return tokens(text) }
func tokens(text string) int64 {
	if text == "" {
		return 0
	}
	return int64((utf8.RuneCountInString(text) + 3) / 4)
}

// shareMessages copies the message and content slices but shares block maps.
// Blocks are never mutated in place: setContent replaces a block with a copy,
// so the transcript and every earlier plan keep their original bytes.
func shareMessages(messages []transcript.Message) []transcript.Message {
	out := make([]transcript.Message, len(messages))
	for i, message := range messages {
		out[i] = shareMessage(message)
	}
	return out
}

func shareMessage(message transcript.Message) transcript.Message {
	message.Content = append([]transcript.Block(nil), message.Content...)
	return message
}

// setContent swaps *slot for a copy whose content field is replaced.
func setContent(slot *transcript.Block, content any) transcript.Block {
	block := make(transcript.Block, len(*slot))
	for key, value := range *slot {
		block[key] = value
	}
	block["content"] = content
	*slot = block
	return block
}

func cloneMessages(messages []transcript.Message) []transcript.Message {
	out := make([]transcript.Message, len(messages))
	for i, message := range messages {
		out[i] = cloneMessage(message)
	}
	return out
}
func cloneMessage(message transcript.Message) transcript.Message {
	out := message
	out.Content = make([]transcript.Block, len(message.Content))
	for i, block := range message.Content {
		out.Content[i] = make(transcript.Block, len(block))
		for key, value := range block {
			out.Content[i][key] = value
		}
	}
	return out
}

func kind(block map[string]any) string { return stringField(block, "type") }
func stringField(block map[string]any, key string) string {
	value, _ := block[key].(string)
	return value
}
func boolField(block map[string]any, key string) bool { value, _ := block[key].(bool); return value }
func canonical(value any) string                      { encoded, _ := json.Marshal(value); return string(encoded) }
func hashText(text string) string {
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:])
}

// fingerprintMessages hashes semantic content, ignoring moving cache markers.
// Length framing prevents ambiguity and the version tag invalidates old hashes.
func fingerprintMessages(messages []transcript.Message) string {
	f := messageFingerprinter{hash: sha256.New()}
	f.text("TokenDefrag semantic fingerprint v2")
	for _, message := range messages {
		f.text("message")
		f.text(message.Role)
		f.text(message.ClearAt)
		if len(message.OutputConfig) > 0 {
			var config any
			if json.Unmarshal(message.OutputConfig, &config) != nil || !f.canonical(config) {
				return ""
			}
		} else {
			f.text("")
		}
		for _, block := range message.Content {
			if !f.block(block) {
				return ""
			}
		}
		f.text("end message")
	}
	f.flush()
	return hex.EncodeToString(f.hash.Sum(nil))
}

type messageFingerprinter struct {
	hash hash.Hash
	buf  [8192]byte
	used int
}

func (f *messageFingerprinter) text(text string) {
	if len(f.buf)-f.used < binary.MaxVarintLen64 {
		f.flush()
	}
	f.used += binary.PutUvarint(f.buf[f.used:], uint64(len(text)))
	if len(text) <= len(f.buf)-f.used {
		f.used += copy(f.buf[f.used:], text)
		return
	}
	f.flush()
	// sha256.Write only reads the slice and never retains it; avoid copying large
	// tool outputs just to feed the hash.
	f.hash.Write(readOnlyBytes(text))
}

func (f *messageFingerprinter) flush() {
	f.hash.Write(f.buf[:f.used])
	f.used = 0
}

func readOnlyBytes(text string) []byte {
	return unsafe.Slice(unsafe.StringData(text), len(text))
}

func (f *messageFingerprinter) block(block map[string]any) bool {
	kind := kind(block)
	f.text(kind)
	switch kind {
	case "text":
		f.text(stringField(block, "text"))
	case "thinking", "redacted_thinking":
		identity := stringField(block, "signature")
		if identity == "" {
			identity = stringField(block, "data")
		}
		f.text(identity)
	case "tool_use":
		f.text(stringField(block, "id"))
		f.text(stringField(block, "name"))
		return f.canonical(block["input"])
	case "tool_result":
		f.text(stringField(block, "tool_use_id"))
		if boolField(block, "is_error") {
			f.text("true")
		} else {
			f.text("false")
		}
		switch content := block["content"].(type) {
		case string:
			f.text("string")
			f.text(content)
		case []any:
			f.text("blocks")
			for _, item := range content {
				f.text("block item")
				switch inner := item.(type) {
				case map[string]any:
					if !f.block(inner) {
						return false
					}
				case transcript.Block:
					if !f.block(inner) {
						return false
					}
				default:
					if !f.canonical(item) {
						return false
					}
				}
			}
			f.text("end blocks")
		default:
			return f.canonical(content)
		}
	default:
		return f.canonical(block)
	}
	return true
}

// canonical streams sorted object keys and JSON scalar encodings directly to
// the hash, without copying large image sources or structured tool inputs.
func (f *messageFingerprinter) canonical(value any) bool {
	switch v := value.(type) {
	case nil:
		f.text("null")
	case string:
		f.text("string")
		f.text(v)
	case bool:
		f.text("bool")
		if v {
			f.text("true")
		} else {
			f.text("false")
		}
	case float64, json.Number, int, int64:
		encoded, err := json.Marshal(v)
		if err != nil {
			return false
		}
		f.text("number")
		f.text(string(encoded))
	case json.RawMessage:
		var decoded any
		if json.Unmarshal(v, &decoded) != nil {
			return false
		}
		return f.canonical(decoded)
	case transcript.Block:
		return f.canonical(map[string]any(v))
	case map[string]any:
		f.text("object")
		var keysBuf [16]string
		keys := keysBuf[:0]
		for key := range v {
			if key != "cache_control" {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			f.text("key")
			f.text(key)
			if !f.canonical(v[key]) {
				return false
			}
		}
		f.text("end object")
	case []any:
		f.text("array")
		for _, item := range v {
			if !f.canonical(item) {
				return false
			}
		}
		f.text("end array")
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return false
		}
		decoder := json.NewDecoder(bytes.NewReader(encoded))
		decoder.UseNumber()
		var decoded any
		if decoder.Decode(&decoded) != nil {
			return false
		}
		return f.canonical(decoded)
	}
	return true
}
