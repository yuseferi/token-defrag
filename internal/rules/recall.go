package rules

import (
	"strings"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

// Summary recall measures how much condensed content the conversation still
// needs. When an old-turn summary is created, every file path and distinctive
// identifier in the dropped span is classified as covered (still present in
// the summary or the kept turns) or lost (only in the dropped span). Each
// later reference to one of them, in a user prompt, an assistant reply, or a
// tool call's input, counts as a hit or a miss.
//
// Tool results are not scanned: output that happens to mention a name is not
// the agent asking for it.

type recall struct {
	lost, covered map[string]bool
	watermark     int
	hits, misses  int
}

// Recall reports later references to condensed content that are still in
// context (hits) and that only the dropped turns contained (misses).
func (s *Session) Recall() (hits, misses int) {
	if s.recall == nil {
		return 0, 0
	}
	return s.recall.hits, s.recall.misses
}

// references collects file paths and distinctive identifiers (snake_case or
// camelCase, at least six characters) with a single allocation-free scan.
func references(text string, into map[string]bool) {
	start := -1
	for i := 0; i <= len(text); i++ {
		if i < len(text) && referenceByte(text[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			addReference(strings.Trim(text[start:i], ".:-~"), into)
			start = -1
		}
	}
}

func referenceByte(c byte) bool {
	return c == '_' || c == '/' || c == '\\' || c == '.' || c == '-' || c == '~' || c == ':' ||
		('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || c >= 0x80
}

func addReference(word string, into map[string]bool) {
	if len(word) < 4 {
		return
	}
	if strings.ContainsAny(word, "/\\") {
		if strings.Contains(word, "://") || strings.Trim(word, "/\\.") == "" {
			return
		}
		into[word] = true
		return
	}
	if len(word) < 6 || strings.ContainsAny(word, ".:-~") {
		return
	}
	distinctive := strings.Contains(word, "_")
	for i := 1; i < len(word) && !distinctive; i++ {
		distinctive = 'a' <= word[i-1] && word[i-1] <= 'z' && 'A' <= word[i] && word[i] <= 'Z'
	}
	if distinctive {
		into[word] = true
	}
}

func messageReferences(messages []transcript.Message, includeResults bool, into map[string]bool) {
	for _, message := range messages {
		for _, block := range message.Content {
			switch kind(block) {
			case "text":
				references(systemReminderPattern.ReplaceAllString(stringField(block, "text"), ""), into)
			case "tool_use":
				references(canonical(block["input"]), into)
			case "tool_result":
				if includeResults {
					if text, ok := resultText(block); ok {
						references(text, into)
					}
				}
			}
		}
	}
}

// startRecall classifies the references of a newly pruned span.
func (s *Session) startRecall(messages []transcript.Message, boundary int, summary string) {
	dropped := map[string]bool{}
	messageReferences(messages[1:boundary], true, dropped)
	kept := map[string]bool{}
	references(summary, kept)
	messageReferences(messages[:1], true, kept)
	messageReferences(messages[boundary:], true, kept)
	r := &recall{lost: map[string]bool{}, covered: map[string]bool{}, watermark: len(messages)}
	if s.recall != nil {
		r.hits, r.misses = s.recall.hits, s.recall.misses
	}
	for ref := range dropped {
		if kept[ref] {
			r.covered[ref] = true
		} else {
			r.lost[ref] = true
		}
	}
	s.recall = r
}

// observeRecall scans messages added since the last request for references
// to condensed content.
func (s *Session) observeRecall(messages []transcript.Message) {
	r := s.recall
	if r == nil || len(messages) <= r.watermark {
		return
	}
	later := map[string]bool{}
	messageReferences(messages[r.watermark:], false, later)
	for ref := range later {
		if r.lost[ref] {
			r.misses++
		} else if r.covered[ref] {
			r.hits++
		}
	}
	r.watermark = len(messages)
}
