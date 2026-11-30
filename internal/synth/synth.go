// Package synth generates deterministic, synthetic Claude Code transcripts for
// benchmarks and tests. Every byte is invented: no real prompts, code, project
// names, or model responses. The same seed always produces the same files.
package synth

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// Workload describes one kind of coding-agent session.
type Workload struct {
	// Name is the project directory name and the benchmark row label.
	Name        string
	Description string
	Sessions    int
	Prompts     int
	// Steps is the mean number of tool calls the agent makes per prompt.
	Steps int
	// Weights choose the next tool call. Keys are the step kinds below.
	Weights map[string]int
	Files   int
	// FileLines is the mean length of a source file in lines.
	FileLines int
	// ColdGapEvery inserts an idle gap longer than the cache lifetime after
	// every N prompts. Zero disables gaps.
	ColdGapEvery int
	Model        string
}

const (
	stepRead   = "read"
	stepEdit   = "edit"
	stepGrep   = "grep"
	stepTest   = "test"
	stepBuild  = "build"
	stepAPI    = "api"
	stepReread = "reread"
)

var stepOrder = []string{stepRead, stepEdit, stepGrep, stepTest, stepBuild, stepAPI, stepReread}

// Workloads is the standard benchmark corpus, from short to long sessions.
func Workloads() []Workload {
	return []Workload{
		{Name: "quick-fix", Description: "Short bug fix: a few reads, one edit, one test run", Sessions: 8, Prompts: 2, Steps: 4,
			Weights: map[string]int{stepRead: 4, stepEdit: 2, stepGrep: 2, stepTest: 1}, Files: 6, FileLines: 160, Model: "claude-sonnet-5-5"},
		{Name: "feature", Description: "Feature work: read, edit, re-read, test, repeat", Sessions: 4, Prompts: 8, Steps: 9,
			Weights: map[string]int{stepRead: 4, stepEdit: 3, stepReread: 2, stepGrep: 2, stepTest: 2}, Files: 14, FileLines: 260, Model: "claude-opus-5-5"},
		{Name: "debugging", Description: "Debugging with long, noisy build and test logs", Sessions: 3, Prompts: 10, Steps: 8,
			Weights: map[string]int{stepRead: 3, stepEdit: 1, stepGrep: 2, stepTest: 2, stepBuild: 3, stepReread: 1}, Files: 10, FileLines: 220, Model: "claude-opus-5-5"},
		{Name: "api-research", Description: "MCP and API tools returning pretty-printed JSON", Sessions: 3, Prompts: 10, Steps: 7,
			Weights: map[string]int{stepAPI: 5, stepRead: 2, stepGrep: 1, stepEdit: 1}, Files: 8, FileLines: 200, Model: "claude-opus-5-5"},
		{Name: "marathon", Description: "All-day refactor that grows far past 200k tokens", Sessions: 2, Prompts: 20, Steps: 12,
			Weights: map[string]int{stepRead: 4, stepEdit: 3, stepReread: 2, stepGrep: 2, stepTest: 2, stepBuild: 1}, Files: 40, FileLines: 340, ColdGapEvery: 9, Model: "claude-opus-5-5"},
	}
}

// ExtendedWorkloads is a separate set of synthetic scenarios for comparison
// with, not replacement of, the standard benchmark corpus.
func ExtendedWorkloads() []Workload {
	return []Workload{
		{Name: "ci-triage", Description: "Investigate noisy CI failures with few edits", Sessions: 3, Prompts: 6, Steps: 7,
			Weights: map[string]int{stepBuild: 5, stepTest: 3, stepRead: 2, stepGrep: 2, stepEdit: 1}, Files: 18, FileLines: 180, Model: "claude-sonnet-5-5"},
		{Name: "monorepo-refactor", Description: "Cross-package refactor with many files and rereads", Sessions: 3, Prompts: 12, Steps: 7,
			Weights: map[string]int{stepRead: 4, stepReread: 3, stepGrep: 3, stepEdit: 2, stepTest: 1}, Files: 60, FileLines: 110, Model: "claude-opus-5-5"},
		{Name: "code-review", Description: "Short read-and-search review with little editing", Sessions: 5, Prompts: 2, Steps: 4,
			Weights: map[string]int{stepRead: 3, stepGrep: 5, stepEdit: 1}, Files: 30, FileLines: 80, Model: "claude-sonnet-5-5"},
		{Name: "mcp-research", Description: "Research using MCP issue searches and source reads", Sessions: 3, Prompts: 6, Steps: 6,
			Weights: map[string]int{stepAPI: 4, stepRead: 2, stepGrep: 2}, Files: 12, FileLines: 160, Model: "claude-opus-5-5"},
		{Name: "long-feature", Description: "Multi-prompt feature development with tests", Sessions: 2, Prompts: 16, Steps: 8,
			Weights: map[string]int{stepRead: 4, stepEdit: 3, stepReread: 2, stepGrep: 2, stepTest: 2}, Files: 24, FileLines: 200, ColdGapEvery: 10, Model: "claude-opus-5-5"},
	}
}

// SystemFloorTokens approximates the system prompt and tool definitions that
// every request carries before the first message.
const SystemFloorTokens = 18000

// Generate writes every workload under root/<workload>/<session>.jsonl and
// returns the paths written.
func Generate(root string, seed uint64, workloads []Workload) ([]string, error) {
	var paths []string
	for wi, workload := range workloads {
		dir := filepath.Join(root, workload.Name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		for si := 0; si < workload.Sessions; si++ {
			rng := rand.New(rand.NewPCG(seed, uint64(wi*1000+si)))
			path := filepath.Join(dir, fmt.Sprintf("session-%02d.jsonl", si+1))
			g := newGenerator(rng, workload, fmt.Sprintf("%s-%02d", workload.Name, si+1),
				time.Date(2026, 11, 2+si, 9, 0, 0, 0, time.UTC))
			if err := os.WriteFile(path, g.transcript(), 0o644); err != nil {
				return nil, err
			}
			paths = append(paths, path)
		}
	}
	return paths, nil
}

type generator struct {
	rng      *rand.Rand
	w        Workload
	id       string
	now      time.Time
	out      strings.Builder
	parent   string
	serial   int
	versions []int
	readSeen []bool
	lastGrep map[string]any
	// context is the approximate request size in tokens, excluding the floor.
	context  int64
	previous int64
	lastCall time.Time
	weights  []int
}

func newGenerator(rng *rand.Rand, w Workload, session string, start time.Time) *generator {
	g := &generator{rng: rng, w: w, id: session, now: start, versions: make([]int, w.Files), readSeen: make([]bool, w.Files)}
	for _, kind := range stepOrder {
		g.weights = append(g.weights, w.Weights[kind])
	}
	return g
}

func (g *generator) transcript() []byte {
	for prompt := 0; prompt < g.w.Prompts; prompt++ {
		if prompt > 0 {
			g.now = g.now.Add(time.Duration(60+g.rng.IntN(600)) * time.Second)
			if g.w.ColdGapEvery > 0 && prompt%g.w.ColdGapEvery == 0 {
				g.now = g.now.Add(95 * time.Minute)
			}
		}
		g.user(fmt.Sprintf("synthetic request %d: %s", prompt+1, sentence(g.rng, 10+g.rng.IntN(30))))
		steps := max(1, g.w.Steps/2+g.rng.IntN(g.w.Steps+1))
		for step := 0; step < steps; step++ {
			g.toolStep(g.pick())
		}
		g.assistant([]any{map[string]any{"type": "text", "text": "Synthetic summary of the change. " + sentence(g.rng, 40+g.rng.IntN(80))}})
	}
	return []byte(g.out.String())
}

func (g *generator) pick() string {
	total := 0
	for _, weight := range g.weights {
		total += weight
	}
	n := g.rng.IntN(total)
	for i, weight := range g.weights {
		if n < weight {
			return stepOrder[i]
		}
		n -= weight
	}
	return stepRead
}

func (g *generator) toolStep(kind string) {
	file := g.rng.IntN(g.w.Files)
	if kind == stepReread || kind == stepEdit {
		// Prefer files the agent has already read, like a real edit loop.
		for tries := 0; tries < 8 && !g.readSeen[file]; tries++ {
			file = g.rng.IntN(g.w.Files)
		}
	}
	path := fmt.Sprintf("src/module_%02d/component_%02d.go", file%7, file)
	var name string
	var input map[string]any
	var result string
	switch kind {
	case stepRead, stepReread:
		name, input = "Read", map[string]any{"file_path": path}
		result = sourceFile(file, g.versions[file], g.w.FileLines)
		g.readSeen[file] = true
	case stepEdit:
		name = "Edit"
		input = map[string]any{"file_path": path, "old_string": sentence(g.rng, 12), "new_string": sentence(g.rng, 16)}
		result = "The file " + path + " has been updated successfully."
		g.versions[file]++
	case stepGrep:
		if g.lastGrep != nil && g.rng.IntN(3) == 0 {
			input = g.lastGrep
		} else {
			input = map[string]any{"pattern": "Synthetic" + word(g.rng) + "Handler", "path": "src", "output_mode": "content"}
			g.lastGrep = input
		}
		name = "Grep"
		result = grepOutput(input["pattern"].(string), g.w.Files)
	case stepTest:
		name, input = "Bash", map[string]any{"command": "go test ./src/...", "description": "Run tests"}
		result = clampOutput(testOutput(g.rng, 30+g.rng.IntN(250)))
	case stepBuild:
		name, input = "Bash", map[string]any{"command": "make build-all", "description": "Full build"}
		result = clampOutput(buildLog(g.rng, 150+g.rng.IntN(900)))
	case stepAPI:
		name = "mcp__tracker__search_issues"
		input = map[string]any{"query": word(g.rng) + " " + word(g.rng), "limit": 100}
		result = prettyJSON(g.rng, 40+g.rng.IntN(260))
	}
	g.serial++
	id := fmt.Sprintf("toolu_%s_%04d", strings.ReplaceAll(g.id, "-", "_"), g.serial)
	blocks := []any{}
	if g.rng.IntN(3) == 0 {
		blocks = append(blocks, map[string]any{"type": "thinking", "thinking": "Synthetic reasoning. " + sentence(g.rng, 30+g.rng.IntN(60)),
			"signature": fmt.Sprintf("synthetic-signature-%s-%d", g.id, g.serial)})
	}
	blocks = append(blocks, map[string]any{"type": "text", "text": sentence(g.rng, 6+g.rng.IntN(20))},
		map[string]any{"type": "tool_use", "id": id, "name": name, "input": input})
	g.assistant(blocks)
	g.now = g.now.Add(time.Duration(2+g.rng.IntN(20)) * time.Second)
	g.write("user", map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": result}}}, result)
}

func (g *generator) user(text string) {
	g.write("user", map[string]any{"role": "user", "content": text}, text)
}

// assistant records one API call: its usage describes the request that ended
// at the current parent, with Claude Code's prefix caching.
func (g *generator) assistant(blocks []any) {
	g.now = g.now.Add(time.Duration(3+g.rng.IntN(25)) * time.Second)
	prompt := SystemFloorTokens + g.context
	cacheRead := g.previous
	if g.lastCall.IsZero() || g.now.Sub(g.lastCall) > time.Hour {
		cacheRead = 0
	}
	const uncached = 3
	write := max(prompt-cacheRead-uncached, 0)
	var visible int64
	for _, block := range blocks {
		data, _ := json.Marshal(block)
		visible += approxTokens(string(data))
	}
	usage := map[string]any{
		"input_tokens": uncached, "output_tokens": visible + int64(40+g.rng.IntN(400)),
		"cache_read_input_tokens": cacheRead, "cache_creation_input_tokens": write,
		"cache_creation": map[string]any{"ephemeral_5m_input_tokens": 0, "ephemeral_1h_input_tokens": write},
	}
	g.serial++
	message := map[string]any{"id": fmt.Sprintf("msg_%s_%04d", strings.ReplaceAll(g.id, "-", "_"), g.serial),
		"role": "assistant", "model": g.w.Model, "content": blocks, "usage": usage}
	g.previous, g.lastCall = prompt, g.now
	data, _ := json.Marshal(blocks)
	g.write("assistant", message, string(data))
}

func (g *generator) write(kind string, message map[string]any, sized string) {
	g.serial++
	uuid := fmt.Sprintf("%s-%06d", g.id, g.serial)
	entry := map[string]any{"uuid": uuid, "type": kind, "sessionId": g.id,
		"timestamp": g.now.Format(time.RFC3339Nano), "message": message}
	if g.parent != "" {
		entry["parentUuid"] = g.parent
	}
	line, _ := json.Marshal(entry)
	g.out.Write(line)
	g.out.WriteByte('\n')
	g.parent = uuid
	g.context += approxTokens(sized)
}

// maxShellChars mirrors Claude Code's default cap on shell output: longer
// output is cut in the middle before the model sees it.
const maxShellChars = 30000

func clampOutput(text string) string {
	if len(text) <= maxShellChars {
		return text
	}
	head, tail := text[:maxShellChars/2], text[len(text)-maxShellChars/2:]
	omitted := strings.Count(text[maxShellChars/2:len(text)-maxShellChars/2], "\n")
	return head + fmt.Sprintf("\n\n... [%d lines truncated] ...\n\n", omitted) + tail
}

func approxTokens(text string) int64 { return int64((utf8.RuneCountInString(text) + 3) / 4) }

var vocabulary = strings.Fields(`alpha beta gamma delta request response handler cache buffer index token
session config router parser schema record batch queue worker stream client server module adapter
filter mapper reducer channel signal metric event payload header context window budget ledger`)

func title(text string) string { return strings.ToUpper(text[:1]) + text[1:] }

func word(rng *rand.Rand) string { return vocabulary[rng.IntN(len(vocabulary))] }

func sentence(rng *rand.Rand, words int) string {
	parts := make([]string, words)
	for i := range parts {
		parts[i] = word(rng)
	}
	return strings.Join(parts, " ") + "."
}

// sourceFile is deterministic per file and version, so re-reading an
// unchanged file returns identical text, as it would in a real session.
func sourceFile(file, version, meanLines int) string {
	rng := rand.New(rand.NewPCG(uint64(file+1), uint64(version+1)))
	lines := meanLines/2 + rng.IntN(meanLines+1)
	var b strings.Builder
	fmt.Fprintf(&b, "     1\tpackage module%02d\n", file%7)
	for i := 2; i <= lines; i++ {
		var code string
		switch rng.IntN(6) {
		case 0:
			code = fmt.Sprintf("func Synthetic%s%d(%s %s) error {", title(word(rng)), i, word(rng), title(word(rng)))
		case 1:
			code = "\treturn nil\n}"
		case 2:
			code = fmt.Sprintf("\t// %s", sentence(rng, 6+rng.IntN(8)))
		default:
			code = fmt.Sprintf("\t%s := %s.%s(%s, %d)", word(rng), word(rng), title(word(rng)), word(rng), rng.IntN(1000))
		}
		fmt.Fprintf(&b, "%6d\t%s\n", i, code)
	}
	return b.String()
}

func grepOutput(pattern string, files int) string {
	rng := rand.New(rand.NewPCG(uint64(len(pattern)), uint64(pattern[len(pattern)-8])))
	var b strings.Builder
	for i := 0; i < 20+rng.IntN(60); i++ {
		file := rng.IntN(files)
		fmt.Fprintf(&b, "src/module_%02d/component_%02d.go:%d:\t%s.%s(%s)\n", file%7, file, 1+rng.IntN(300), word(rng), pattern, word(rng))
	}
	return b.String()
}

func testOutput(rng *rand.Rand, lines int) string {
	var b strings.Builder
	for i := 0; i < lines; i++ {
		switch {
		case rng.IntN(40) == 0:
			fmt.Fprintf(&b, "--- FAIL: TestSynthetic%s%d (0.%02ds)\n    component_test.go:%d: expected %s, got %s\n", title(word(rng)), i, rng.IntN(99), rng.IntN(400), word(rng), word(rng))
		default:
			fmt.Fprintf(&b, "=== RUN   TestSynthetic%s%d\n--- PASS: TestSynthetic%s%d (0.%02ds)\n", title(word(rng)), i, title(word(rng)), i, rng.IntN(99))
		}
	}
	fmt.Fprintf(&b, "FAIL\tsynthetic/src\t%d.%03ds\n", rng.IntN(20), rng.IntN(1000))
	return b.String()
}

// buildLog mimics a terminal build: colour codes, progress redraws, and
// runs of identical warnings.
func buildLog(rng *rand.Rand, lines int) string {
	var b strings.Builder
	for i := 0; i < lines; {
		switch rng.IntN(10) {
		case 0:
			for p := 0; p <= 100; p += 10 {
				fmt.Fprintf(&b, "\r\x1b[2K\x1b[36mdownloading\x1b[0m %s [%s%s] %d%%", word(rng), strings.Repeat("=", p/10), strings.Repeat(" ", 10-p/10), p)
			}
			b.WriteString("\n")
			i++
		case 1:
			warning := fmt.Sprintf("\x1b[33mwarning:\x1b[0m deprecated option %s in %s.yaml", word(rng), word(rng))
			for r := 0; r < 3+rng.IntN(25); r++ {
				b.WriteString(warning + "\n")
				i++
			}
		case 2:
			if rng.IntN(8) == 0 {
				fmt.Fprintf(&b, "\x1b[31merror:\x1b[0m src/module_%02d/component_%02d.go:%d: undefined: %s\n", rng.IntN(7), rng.IntN(40), rng.IntN(300), word(rng))
				i++
			}
		default:
			fmt.Fprintf(&b, "\x1b[32m[%4d/%4d]\x1b[0m compiling synthetic/%s/%s.o\n", i, lines, word(rng), word(rng))
			i++
		}
	}
	return b.String()
}

func prettyJSON(rng *rand.Rand, items int) string {
	var b strings.Builder
	b.WriteString("{\n  \"total\": " + fmt.Sprint(items) + ",\n  \"issues\": [\n")
	for i := 0; i < items; i++ {
		fmt.Fprintf(&b, "    {\n      \"id\": \"SYN-%d\",\n      \"title\": %q,\n      \"status\": %q,\n      \"labels\": [\n        %q,\n        %q\n      ],\n      \"score\": %d\n    }",
			1000+i, sentence(rng, 5+rng.IntN(6)), word(rng), word(rng), word(rng), rng.IntN(100))
		if i < items-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("  ]\n}")
	return b.String()
}
