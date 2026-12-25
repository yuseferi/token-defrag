package rules

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

// ConfigFromEnv enables experimental formats only at application entry points.
func ConfigFromEnv() Config {
	cfg := DefaultConfig()
	cfg.Structured = os.Getenv("TOKENDEFRAG_STRUCTURED")
	return cfg
}

func (c Config) enabled(format string) bool {
	return c.Structured == "1" || strings.Contains(","+c.Structured+",", ","+format+",")
}

func (c Config) canReplay(r rewrite, call, result transcript.Block) bool {
	var format string
	switch r.Rule {
	case JSONTable:
		format = "json"
	case GrepPaths:
		format = "grep"
	case ReadOverlap:
		format = "overlap"
	default:
		return true
	}
	if parts, ok := result["content"].([]any); ok && len(parts) != 1 {
		return false
	}
	return c.enabled(format) && !boolField(result, "is_error") && r.CallHash == callHash(call)
}

func callHash(call transcript.Block) string {
	return hashText(stringField(call, "name") + "\x00" + canonical(call["input"]))
}

func jsonDocument(text string) bool {
	s := strings.TrimSpace(text)
	return len(s) > 1 && (s[0] == '[' || s[0] == '{') && json.Valid([]byte(s))
}

// Return true for recognized formats even if the output is left intact. A
// failed round trip must never route a structured document into line trimming.
func (p *Plan) tryStructured(s *Session, mi, bi int, call transcript.Block, cfg Config) bool {
	block := p.Messages[mi].Content[bi]
	id := stringField(block, "tool_use_id")
	if call == nil || id == "" || boolField(block, "is_error") || !textOnlyResult(block) {
		return false
	}
	if parts, ok := block["content"].([]any); ok && len(parts) != 1 {
		return true
	}
	text, ok := resultText(block)
	if !ok {
		return false
	}
	if cfg.enabled("grep") && strings.EqualFold(stringField(call, "name"), "grep") {
		if body, ok := groupGrep(text); ok {
			p.storeStructured(s, mi, bi, call, cfg, GrepPaths, text, body, "", tokens(text))
		}
		return true
	}
	if !cfg.enabled("json") || !jsonDocument(text) {
		return false
	}
	if isRead(stringField(call, "name")) || len(text) > 1<<20 {
		return true
	}
	compact, _ := compactJSON(text)
	if table, ok := encodeTable(compact); ok && p.storeStructured(s, mi, bi, call, cfg, JSONTable, text, table, "", tokens(compact)) {
		return true
	}
	if tokens(text)-tokens(compact) >= max(50, cfg.LosslessMinTokens) {
		p.replaceParts(s, mi, bi, text, compact, []part{{Rule: JSONMinify, Tokens: tokens(text) - tokens(compact)}}, true, "")
	}
	return true
}

func (p *Plan) storeStructured(s *Session, mi, bi int, call transcript.Block, cfg Config, rule, text, body, anchor string, baseline int64) bool {
	id := stringField(call, "id")
	digest := trimDigest(text)
	out := body + "\n" + outputRecoveryNote(cfg, id, digest)
	if baseline-tokens(out) < max(50, cfg.LosslessMinTokens) {
		return false
	}
	path := p.recover(cfg, digest, text)
	p.replaceParts(s, mi, bi, text, out, []part{{Rule: rule, Tokens: tokens(text) - tokens(out)}}, true, path)
	r := s.Rewrites[id]
	r.CallHash = callHash(call)
	r.AnchorID = anchor
	s.Rewrites[id] = r
	return true
}
