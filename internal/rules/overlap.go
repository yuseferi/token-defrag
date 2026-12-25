package rules

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

var numberedLine = regexp.MustCompile(`^ *([1-9][0-9]*)(?:\t|→|: )`)

// Require complete, consecutively numbered ranges. Unnumbered text, headers,
// agent truncation and ambiguous offsets cannot establish line identity.
func numberedRead(r resultEvidence) ([]string, readRange, bool) {
	b, ok := readBounds(r.call)
	if !ok || b.whole || b.start < 1 || b.end-b.start > 2000 || len(r.text) > 1<<20 {
		return nil, b, false
	}
	lines := strings.SplitAfter(r.text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if int64(len(lines)) != b.end-b.start {
		return nil, b, false
	}
	for i, line := range lines {
		m := numberedLine.FindStringSubmatch(line)
		if m == nil || m[1] != strconv.FormatInt(b.start+int64(i), 10) {
			return nil, b, false
		}
	}
	return lines, b, true
}

func readIdentity(call transcript.Block) string {
	input, _ := call["input"].(map[string]any)
	other := map[string]any{}
	for key, value := range input {
		if key != "offset" && key != "limit" {
			other[key] = value
		}
	}
	return canonical(other)
}

func (idx *resultIndex) overlap(id, anchor string) (string, bool) {
	cur, ok := idx.byID[id]
	base, found := idx.byID[anchor]
	if !ok || !found || base.rewritten || base.message >= cur.message || cur.turn-base.turn > duplicateWindow {
		return "", false
	}
	name := stringField(cur.call, "name")
	if !strings.EqualFold(name, "read") || name != stringField(base.call, "name") || readIdentity(cur.call) != readIdentity(base.call) {
		return "", false
	}
	lines, c, ok := numberedRead(cur)
	if !ok {
		return "", false
	}
	prior, b, ok := numberedRead(base)
	if !ok || b == c {
		return "", false
	}
	start, end := max(c.start, b.start), min(c.end, b.end)
	if start >= end {
		return "", false
	}
	prefix := strings.Join(lines[:start-c.start], "")
	suffix := strings.Join(lines[end-c.start:], "")
	shared := strings.Join(prior[start-b.start:end-b.start], "")
	if prefix+shared+suffix != cur.text {
		return "", false
	}
	return prefix + fmt.Sprintf("[TokenDefrag: lines %d-%d unchanged; see full tool result %q.]\n", start, end-1, anchor) + suffix, true
}

func (idx *resultIndex) validReplay(id string, r rewrite) bool {
	if r.Rule != ReadOverlap {
		return idx.validReference(id, r.AnchorID, r.Rule)
	}
	body, ok := idx.overlap(id, r.AnchorID)
	return ok && strings.HasPrefix(r.Text, body+"\n[TokenDefrag: full output")
}

func (p *Plan) tryOverlap(s *Session, mi, bi int, idx *resultIndex, id string, cfg Config) {
	cur := idx.byID[id]
	var best, anchor string
	bestSize := tokens(cur.text)
	for key := range idx.byID {
		body, ok := idx.overlap(id, key)
		if !ok {
			continue
		}
		if size := tokens(body); size < bestSize || (size == bestSize && key < anchor) {
			best, anchor, bestSize = body, key, size
		}
	}
	if anchor != "" {
		p.storeStructured(s, mi, bi, cur.call, cfg, ReadOverlap, cur.text, best, anchor, tokens(cur.text))
	}
}
