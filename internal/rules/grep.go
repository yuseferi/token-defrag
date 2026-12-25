package rules

import (
	"regexp"
	"strconv"
	"strings"
)

var grepLine = regexp.MustCompile(`^((?:[A-Za-z]:[\\/])?[^:\r\n\x1b]+):([1-9][0-9]*:.*)$`)

const grepHeader = "[TokenDefrag: grep paths; @file:line:match in original order]\n"

// Intern paths in first-seen order. Sorting by file would change the order
// of interleaved matches, and sorting by line could hide duplicate hits.
func groupGrep(text string) (string, bool) {
	if len(text) > 1<<20 || strings.ContainsAny(text, "\r\x1b") || strings.Contains(text, "[TokenDefrag:") {
		return "", false
	}
	paths := map[string]string{}
	var header, matches strings.Builder
	header.WriteString(grepHeader)
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		match := grepLine.FindStringSubmatch(line)
		if match == nil {
			return "", false
		}
		id := paths[match[1]]
		if id == "" {
			id = "@" + strconv.Itoa(len(paths)+1)
			paths[match[1]] = id
			header.WriteString(id + "=" + match[1] + "\n")
		}
		matches.WriteString(id + ":" + match[2] + "\n")
	}
	body := header.String() + matches.String()
	if !strings.HasSuffix(text, "\n") {
		body = strings.TrimSuffix(body, "\n")
	}
	if len(body) >= len(text) || expandGrep(body) != text {
		return "", false
	}
	return body, true
}

func expandGrep(body string) string {
	paths := map[string]string{}
	var b strings.Builder
	for line := range strings.SplitAfterSeq(strings.TrimPrefix(body, grepHeader), "\n") {
		if line == "" {
			continue
		}
		i := strings.IndexAny(line, "=:")
		if i < 1 {
			return ""
		}
		if line[i] == '=' {
			paths[line[:i]] = strings.TrimSuffix(line[i+1:], "\n")
			continue
		}
		path, ok := paths[line[:i]]
		if !ok {
			return ""
		}
		b.WriteString(path)
		b.WriteString(line[i:])
	}
	return b.String()
}
