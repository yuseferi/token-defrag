package rules

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

const duplicateWindow = 10

// Include the current tool call and at most ten earlier assistant turns.
func recentMessages(messages []transcript.Message) []transcript.Message {
	turns := 0
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "assistant" {
			turns++
			if turns > duplicateWindow {
				return messages[i:]
			}
		}
	}
	return messages
}

var protectedPath = regexp.MustCompile(`(?i)(?:^|[/\\\s"'])(?:(?:agents|claude|skill)\.md(?:$|[\s"'])|(?:condensed|history)[/\\][a-f0-9]{16}\.(?:txt|jsonl))`)

// Recovery must not feed the retrieved text straight back into the trimmer.
func protectedTool(call transcript.Block) bool {
	if strings.EqualFold(stringField(call, "name"), "skill") {
		return true
	}
	input, _ := call["input"].(map[string]any)
	for _, key := range []string{"file_path", "filePath", "path", "notebook_path", "command", "cmd"} {
		if value, ok := input[key].(string); ok && protectedPath.MatchString(value) {
			return true
		}
	}
	return false
}

func duplicateTool(call transcript.Block) bool {
	name := stringField(call, "name")
	if isRead(name) {
		return toolPath(name, call) != ""
	}
	input, ok := call["input"].(map[string]any)
	return ok && len(input) > 0 && (strings.EqualFold(name, "grep") || strings.EqualFold(name, "glob"))
}

type resultEvidence struct {
	call          transcript.Block
	text          string
	message, turn int
	rewritten     bool
}

type resultIndex struct {
	byID   map[string]resultEvidence
	byText map[string][]string
}

func indexResults(messages []transcript.Message, calls map[string]transcript.Block, session *Session) *resultIndex {
	results := &resultIndex{byID: make(map[string]resultEvidence), byText: make(map[string][]string)}
	seen := make(map[string]bool)
	turn := 0
	for mi, message := range messages {
		if message.Role == "assistant" {
			turn++
		}
		for _, block := range message.Content {
			if kind(block) != "tool_result" {
				continue
			}
			id := stringField(block, "tool_use_id")
			if seen[id] {
				delete(results.byID, id)
				continue
			}
			seen[id] = true
			call := calls[id]
			if id == "" || boolField(block, "is_error") || !duplicateTool(call) || protectedTool(call) || !textOnlyResult(block) {
				continue
			}
			if items, ok := block["content"].([]any); ok && len(items) != 1 {
				continue
			}
			text, ok := resultText(block)
			if !ok || text == "" {
				continue
			}
			stored, rewritten := session.Rewrites[id]
			if strings.Contains(text, "[TokenDefrag:") {
				// A grouped grep result still contains every match. Verify its
				// expansion against the frozen original before referencing it.
				if stored.Rule != GrepPaths || text != stored.Text {
					continue
				}
				body, _, _ := strings.Cut(text, "\n[TokenDefrag: full output")
				text = expandGrep(body)
				if text == "" || hashText(text) != stored.Hash {
					continue
				}
				rewritten = false
			}
			results.byID[id] = resultEvidence{call, text, mi, turn, rewritten}
			if !rewritten {
				results.byText[text] = append(results.byText[text], id)
			}
		}
	}
	return results
}

// A reference is valid only while the exact text is independently visible.
// This also rejects old snapshots that did not record an anchor ID.
func (results *resultIndex) validReference(id, anchor, rule string) bool {
	a, ok := results.byID[id]
	b, found := results.byID[anchor]
	if !ok || !found || b.rewritten || a.text != b.text || stringField(a.call, "name") != stringField(b.call, "name") {
		return false
	}
	if rule == DuplicateResult {
		return b.message < a.message && a.turn-b.turn <= duplicateWindow && canonical(a.call["input"]) == canonical(b.call["input"])
	}
	if b.message <= a.message {
		return false
	}
	if rule == RepeatedSearches {
		return isSearch(stringField(a.call, "name")) && canonical(a.call["input"]) == canonical(b.call["input"])
	}
	name := stringField(a.call, "name")
	if !isRead(name) || toolPath(name, a.call) != toolPath(name, b.call) {
		return false
	}
	old, ok := readBounds(a.call)
	newer, valid := readBounds(b.call)
	return ok && valid && old.whole == newer.whole && (old.whole || (newer.start <= old.start && newer.end >= old.end))
}

func (results *resultIndex) findReference(id, rule string) string {
	ids := results.byText[results.byID[id].text]
	for i := len(ids) - 1; i >= 0; i-- {
		if results.validReference(id, ids[i], rule) {
			return ids[i]
		}
	}
	return ""
}

func referenceText(anchor string) string {
	return fmt.Sprintf("[TokenDefrag: identical output; see full tool result %q.]", anchor)
}

func (s *Session) setAnchor(id, anchor string) {
	r := s.Rewrites[id]
	r.AnchorID = anchor
	s.Rewrites[id] = r
}

func (p *Plan) deduplicate(session *Session, results *resultIndex, id string, mi, bi int) bool {
	text := results.byID[id].text
	size := tokens(text)
	if size < 200 || size > 4000 {
		return false
	}
	anchor := results.findReference(id, DuplicateResult)
	if anchor == "" {
		return false
	}
	replacement := referenceText(anchor)
	gain := size - tokens(replacement)
	if gain < 50 {
		return false
	}
	p.replaceParts(session, mi, bi, text, replacement, []part{{Rule: DuplicateResult, Tokens: gain}}, true, "")
	session.setAnchor(id, anchor)
	return true
}
