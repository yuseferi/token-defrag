package rules

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Lossless rewrites run on fresh tool output before the model first reads it,
// so they never invalidate a cached prefix. They remove bytes that carry no
// information for the model: terminal control sequences, redrawn progress
// lines, runs of identical lines, and JSON indentation.

var (
	ansiCSI         = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	ansiOSC         = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	ansiESC         = regexp.MustCompile(`\x1b[@-Z\\-_]`)
	progressPercent = regexp.MustCompile(`^(.*?)([0-9]{1,3})%([ \t]*\]?[ \t]*)$`)
	progressLabel   = regexp.MustCompile(`(?i)^(download(?:ing)?|upload(?:ing)?|fetch(?:ing)?|progress)\b`)
)

// minRepeatRun is the shortest run of identical lines that gets collapsed.
const minRepeatRun = 3

// stripNoise removes terminal escape codes, keeps only the final state of
// recognizable progress redraws, and collapses runs of identical lines while
// recording how many were removed.
func stripNoise(text string) string {
	if strings.ContainsRune(text, '\x1b') {
		text = ansiOSC.ReplaceAllString(text, "")
		text = ansiCSI.ReplaceAllString(text, "")
		text = ansiESC.ReplaceAllString(text, "")
	}
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		line := normalizeLogLine(lines[i])
		run := 1
		for i+run < len(lines) && normalizeLogLine(lines[i+run]) == line {
			run++
		}
		out = append(out, line)
		switch {
		case run >= minRepeatRun && strings.TrimSpace(line) == "":
			// Blank-line runs shrink to a single blank line.
		case run >= minRepeatRun:
			out = append(out, fmt.Sprintf("[TokenDefrag: previous line repeated %d more times]", run-1))
		default:
			for j := 1; j < run; j++ {
				out = append(out, line)
			}
		}
		i += run
	}
	return strings.Join(out, "\n")
}

func normalizeLogLine(raw string) string {
	line := strings.TrimSuffix(raw, "\r")
	last := strings.LastIndexByte(line, '\r')
	if last < 0 {
		return line
	}
	final := line[last+1:]
	match := progressPercent.FindStringSubmatch(final)
	if match == nil || diagnosticLine(final) {
		return line
	}
	label := strings.TrimRight(match[1], " \t")
	if !progressLabel.MatchString(strings.TrimLeft(label, " \t")) && !(strings.HasSuffix(label, "[") && strings.Contains(match[3], "]")) {
		return line
	}
	for frame := range strings.SplitSeq(strings.TrimPrefix(line[:last], "\r"), "\r") {
		previous := progressPercent.FindStringSubmatch(frame)
		if previous == nil || strings.TrimRight(previous[1], " \t") != label ||
			previous[3] != match[3] || diagnosticLine(frame) {
			return line
		}
	}
	return final
}

// minifyJSON compacts a tool result that is entirely pretty-printed JSON.
// Key order, string escapes, and numbers are preserved byte for byte.
func minifyJSON(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') || !strings.ContainsRune(trimmed, '\n') {
		return text, false
	}
	var out bytes.Buffer
	if json.Compact(&out, []byte(trimmed)) != nil {
		return text, false
	}
	return out.String(), true
}

// part is one rule's contribution to a single tool-result rewrite.
type part struct {
	Rule   string
	Tokens int64
}

// losslessRewrite applies JSON minification or noise stripping. It returns the
// rewritten text and the tokens each rule removed; rules removing fewer than
// minGain tokens are not applied. JSON that is still larger than trimAbove
// after minification is left pretty-printed, so the line-based large-output
// trim can keep its head, tail, and error lines instead of one huge line.
func losslessRewrite(text string, minGain, trimAbove int64) (string, []part) {
	if minified, ok := minifyJSON(text); ok {
		if gain := tokens(text) - tokens(minified); gain >= minGain && tokens(minified) <= trimAbove {
			return minified, []part{{Rule: JSONMinify, Tokens: gain}}
		}
		return text, nil
	}
	cleaned := stripNoise(text)
	if gain := tokens(text) - tokens(cleaned); gain >= minGain {
		return cleaned, []part{{Rule: NoiseStrip, Tokens: gain}}
	}
	return text, nil
}

// textOnlyResult reports whether a tool result carries only text, so that a
// rewrite to a single text block cannot drop an image or document.
func textOnlyResult(block map[string]any) bool {
	switch content := block["content"].(type) {
	case string:
		return true
	case []any:
		for _, item := range content {
			inner, ok := item.(map[string]any)
			if !ok || kind(inner) != "text" {
				return false
			}
		}
		return true
	}
	return false
}
