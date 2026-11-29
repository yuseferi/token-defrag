package rules

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func TestStripNoiseRemovesTerminalControl(t *testing.T) {
	in := "\x1b[32mok\x1b[0m build\n\x1b]0;title\x07done"
	if got := stripNoise(in); got != "ok build\ndone" {
		t.Fatalf("got %q", got)
	}
}

func TestStripNoiseKeepsFinalRedraw(t *testing.T) {
	in := "downloading 10%\rdownloading 50%\rdownloading 100%\nnext\r\n"
	if got := stripNoise(in); got != "downloading 100%\nnext\n" {
		t.Fatalf("got %q", got)
	}
}

func TestStripNoisePreservesUnrecognizedRedraws(t *testing.T) {
	in := "diagnostic reference 9341\rreplacement\n" +
		"settings.env:2 actual state 10%\rsettings.env:2 actual state 50%\n" +
		"fetching module [  0%]\rfetching module [ 25%]\rfetching module [100%]"
	want := "diagnostic reference 9341\rreplacement\n" +
		"settings.env:2 actual state 10%\rsettings.env:2 actual state 50%\nfetching module [100%]"
	if got := stripNoise(in); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestNoiseOnlyRewriteKeepsOriginal(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CollectRecovery = true
	// Both originals normalize to the same visible text. Their recovery files
	// must remain distinct so either tool result can be read back verbatim.
	var paths []string
	for _, color := range []string{"\x1b[31m", "\x1b[32m"} {
		original := strings.Repeat(color+"waiting for compilation\x1b[0m\n", 800)
		messages := []transcript.Message{textMessage("user", "build"), callMessage("b1", "shell", ""), resultMessage("b1", original)}
		plan := Apply(&Session{}, messages, 10000, cfg)
		if len(plan.Recovery) != 1 || string(plan.Recovery[0].Data) != original || len(plan.Changes) != 1 || plan.Changes[0].Rule != NoiseStrip {
			t.Fatal("expected a normalization-only rewrite with the original in recovery")
		}
		text, _ := resultText(plan.Messages[2].Content[0])
		if !strings.Contains(text, plan.Recovery[0].Path) || plan.TotalSaved() != tokens(original)-tokens(text) {
			t.Fatalf("bad recovery pointer or token count: %q", text)
		}
		paths = append(paths, plan.Recovery[0].Path)
	}
	if paths[0] == paths[1] {
		t.Fatal("different originals use the same recovery path")
	}
}

func TestStripNoiseCollapsesRunsAndKeepsCount(t *testing.T) {
	in := "start\n" + strings.Repeat("warning: retrying\n", 5) + "a\na\nend"
	want := "start\nwarning: retrying\n[TokenDefrag: previous line repeated 4 more times]\na\na\nend"
	if got := stripNoise(in); got != want {
		t.Fatalf("got %q", got)
	}
	if got := stripNoise("a\n\n\n\n\nb"); got != "a\n\nb" {
		t.Fatalf("blank run: %q", got)
	}
}

func TestStripNoiseLeavesCleanTextUnchanged(t *testing.T) {
	in := "line 1\nline 2\n\nline 3\nline 3\n"
	if got := stripNoise(in); got != in {
		t.Fatalf("clean text changed: %q", got)
	}
}

func TestMinifyJSONIsLossless(t *testing.T) {
	in := "{\n  \"z\": 1.50,\n  \"a\": [\n    \"x\\u00e9 y\",\n    null\n  ]\n}\n"
	got, ok := minifyJSON(in)
	if !ok || got != `{"z":1.50,"a":["x\u00e9 y",null]}` {
		t.Fatalf("got %q %v", got, ok)
	}
	var before, after any
	if json.Unmarshal([]byte(in), &before) != nil || json.Unmarshal([]byte(got), &after) != nil || fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatal("minified JSON does not parse to the same value")
	}
	for _, text := range []string{`{"already":"compact"}`, "not json {\n}", "{\n broken"} {
		if _, ok := minifyJSON(text); ok {
			t.Fatalf("minified %q", text)
		}
	}
}

func TestFreshLosslessRewriteIsFrozenAndAttributed(t *testing.T) {
	var pretty strings.Builder
	pretty.WriteString("[\n")
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&pretty, "    {\n        \"id\": %d,\n        \"name\": \"item-%d\"\n    },\n", i, i)
	}
	pretty.WriteString("    {}\n]")
	messages := []transcript.Message{textMessage("user", "list items"), callMessage("j1", "mcp__api__list", ""), resultMessage("j1", pretty.String())}
	session := &Session{}
	first := Apply(session, messages, 10000, DefaultConfig())
	if len(first.Changes) != 1 || first.Changes[0].Rule != JSONMinify || !first.Changes[0].Fresh {
		t.Fatalf("expected one fresh json_minify change: %#v", first.Changes)
	}
	messages = append(messages, textMessage("assistant", "done"), textMessage("user", "next"))
	second := Apply(session, messages, 10000, DefaultConfig())
	if second.Messages[2].Content[0]["content"] != first.Messages[2].Content[0]["content"] || second.ReplaySaved != first.TotalSaved() {
		t.Fatal("minified result was not replayed byte for byte")
	}
}

func TestNoiseThenTrimSplitsAttribution(t *testing.T) {
	var noisy strings.Builder
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&noisy, "\x1b[2Kstep %04d of the synthetic build finished\x1b[0m\n", i)
	}
	messages := []transcript.Message{textMessage("user", "build"), callMessage("b1", "Bash", ""), resultMessage("b1", noisy.String())}
	plan := Apply(&Session{}, messages, 10000, DefaultConfig())
	rules := map[string]int64{}
	for _, change := range plan.Changes {
		rules[change.Rule] += change.Tokens
	}
	if rules[NoiseStrip] <= 0 || rules[LargeOutputs] <= 0 || len(rules) != 2 {
		t.Fatalf("expected noise and trim parts: %#v", rules)
	}
	text, _ := resultText(plan.Messages[2].Content[0])
	if strings.ContainsRune(text, '\x1b') {
		t.Fatal("escape codes survived")
	}
	if total := rules[NoiseStrip] + rules[LargeOutputs]; total != tokens(noisy.String())-tokens(text) {
		t.Fatalf("parts %d do not add up to the rewrite", total)
	}
}

func TestLosslessSkipsResultsWithImages(t *testing.T) {
	block := transcript.Block{"type": "tool_result", "tool_use_id": "i1", "content": []any{
		map[string]any{"type": "text", "text": "{\n  \"a\": 1\n}"},
		map[string]any{"type": "image", "source": map[string]any{"type": "base64", "data": ""}},
	}}
	if textOnlyResult(block) {
		t.Fatal("image result treated as text-only")
	}
}

func TestErrorLineMatchesReferencePattern(t *testing.T) {
	fragments := []string{"error", "Errors", "ERRORS", "errorx", "_error", "error_", "fail", "Failed", "failure", "failing", "fails", "failx",
		"panic", "panicked", "panics", "assert", "assertion", "asserts", "exception", "traceback", "fatal", "fatally", "denied", "cannot",
		"unable", "not found", "not  found", "NOT FOUND", "ok", " ", ":", "-", "x", "9", "\t", "(", "✗", "é", "func", "return"}
	seed := uint64(7)
	next := func(n int) int {
		seed = seed*6364136223846793005 + 1442695040888963407
		return int((seed >> 33) % uint64(n))
	}
	for i := 0; i < 50000; i++ {
		var line strings.Builder
		for j := 0; j < 1+next(6); j++ {
			line.WriteString(fragments[next(len(fragments))])
		}
		text := line.String()
		if got, want := errorLine(text), errorPattern.MatchString(text); got != want {
			t.Fatalf("errorLine(%q) = %v, regex %v", text, got, want)
		}
	}
}

func TestLargeOutputTrimKeepsResultsWithImages(t *testing.T) {
	big := strings.Repeat("synthetic screenshot caption line\n", 2000)
	messages := []transcript.Message{textMessage("user", "look"), callMessage("img", "Read", "shot.png"),
		{Role: "user", Content: []transcript.Block{{"type": "tool_result", "tool_use_id": "img", "content": []any{
			map[string]any{"type": "text", "text": big},
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "data": ""}},
		}}}}}
	plan := Apply(&Session{}, messages, 10000, DefaultConfig())
	if len(plan.Changes) != 0 {
		t.Fatalf("a result with an image must not be rewritten: %#v", plan.Changes)
	}
}
