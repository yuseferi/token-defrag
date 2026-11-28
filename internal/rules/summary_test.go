package rules

import (
	"reflect"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func summaryCall(id, name string, input map[string]any) transcript.Block {
	return transcript.Block{"type": "tool_use", "id": id, "name": name, "input": input}
}

func summaryMessages(blocks ...transcript.Block) []transcript.Message {
	return []transcript.Message{
		{Role: "user", Content: []transcript.Block{{"type": "text", "text": "initial request"}}},
		{Role: "assistant", Content: blocks},
	}
}

func summaryTestLimits() map[string]int {
	return map[string]int{
		"prompt": 4000, "prompt_old": 1500, "recent_prompts": 12, "middle_prompts": 10000,
		"reply": 2500, "replies": 40, "files": 120, "commands": 60, "subagent": 1500,
		"subagents": 12, "errors": 25, "defined": 25, "command_paths": 80,
		"system_notes": 6, "system_note": 2000,
	}
}

func TestSummaryClip(t *testing.T) {
	for _, tc := range []struct {
		text  string
		limit int
		want  string
	}{
		{"  alpha  ", 5, "alpha"},
		{"  abc  def  ", 5, "abc … [3 more characters in the history file]"},
		{"  é世 \t界ab  ", 4, "é世 … [3 more characters in the history file]"},
		{"  abc  ", 0, " … [3 more characters in the history file]"},
	} {
		if got := summaryClip(tc.text, tc.limit); got != tc.want {
			t.Errorf("summaryClip(%q, %d) = %q; want %q", tc.text, tc.limit, got, tc.want)
		}
	}
}

func TestSummaryFirstUseOrderAndPaths(t *testing.T) {
	messages := summaryMessages(
		summaryCall("e1", "Edit", map[string]any{"file_path": "z.go"}),
		summaryCall("e2", "Write", map[string]any{"file_path": "a.go", "content": "func Alpha() {}"}),
		summaryCall("e3", "Edit", map[string]any{"file_path": "z.go", "content": "func Zeta() {}"}),
		summaryCall("e4", "NotebookEdit", map[string]any{"notebook_path": "m.ipynb", "content": "class Middle:"}),
		summaryCall("r1", "Read", map[string]any{"file_path": "z-read.go"}),
		summaryCall("r2", "Read", map[string]any{"file_path": "a-read.go"}),
		summaryCall("r3", "Read", map[string]any{"file_path": "z-read.go"}),
		summaryCall("r4", "NotebookRead", map[string]any{"file_path": "", "notebook_path": "book.ipynb"}),
		summaryCall("r5", "Read", map[string]any{"path": "ignored.go"}),
		summaryCall("e5", "Edit", map[string]any{"file_path": "preferred.go", "notebook_path": "ignored.ipynb"}),
	)
	data := collectSummary(messages, len(messages))
	if want := []string{"z.go", "a.go", "m.ipynb", "preferred.go"}; !reflect.DeepEqual(data.editedOrder, want) {
		t.Errorf("edited order = %v; want %v", data.editedOrder, want)
	}
	if want := []string{"z-read.go", "a-read.go", "book.ipynb"}; !reflect.DeepEqual(data.readOrder, want) {
		t.Errorf("read order = %v; want %v", data.readOrder, want)
	}
	if data.other["Read"] != 1 {
		t.Errorf("pathless read should be counted as other: %v", data.other)
	}
	limits := summaryTestLimits()
	limits["files"] = 2
	got := renderSummary(data, "header", limits)
	for _, want := range []string{
		"Edited or written: z.go (2x), a.go",
		"Read: z-read.go, a-read.go",
		"Names your edits defined: z.go: Zeta; a.go: Alpha",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary missing %q:\n%s", want, got)
		}
	}
}

func TestSummaryToolPathFallback(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  string
	}{
		{nil, "fallback.ipynb"},
		{"", "fallback.ipynb"},
		{false, "fallback.ipynb"},
		{float64(0), "fallback.ipynb"},
		{[]any{}, "fallback.ipynb"},
		{map[string]any{}, "fallback.ipynb"},
		{[]any{"invalid"}, ""},
		{"first.go", "first.go"},
	} {
		got := summaryToolPath(map[string]any{"file_path": tc.value, "notebook_path": "fallback.ipynb"})
		if got != tc.want {
			t.Errorf("summaryToolPath(%v) = %q; want %q", tc.value, got, tc.want)
		}
	}
}

func TestSummaryCommandPaths(t *testing.T) {
	messages := summaryMessages(
		summaryCall("b1", "Bash", map[string]any{"command": "run zeta/one alpha/two zeta/one src/read.go"}),
		summaryCall("b2", "PowerShell", map[string]any{"command": "run alpha/two gamma/three zeta/one src/edit.go"}),
		summaryCall("r", "Read", map[string]any{"file_path": "src/read.go"}),
		summaryCall("e", "Edit", map[string]any{"file_path": "src/edit.go"}),
	)
	data := collectSummary(messages, len(messages))
	wantOrder := []string{"zeta/one", "alpha/two", "src/read.go", "gamma/three", "src/edit.go"}
	if !reflect.DeepEqual(data.commandPathOrder, wantOrder) {
		t.Errorf("command path order = %v; want %v", data.commandPathOrder, wantOrder)
	}
	if len(data.commandPaths) != len(wantOrder) {
		t.Errorf("command paths should be keyed by each token: %v", data.commandPaths)
	}
	for _, path := range wantOrder {
		if _, ok := data.commandPaths[path]; !ok {
			t.Errorf("command paths missing key %q", path)
		}
	}
	limits := summaryTestLimits()
	limits["command_paths"] = 2
	got := renderSummary(data, "header", limits)
	if !strings.Contains(got, "Paths used in commands: alpha/two, gamma/three\n") {
		t.Errorf("expected last unlisted paths in first-use order:\n%s", got)
	}
}

func TestSummaryTodosAndEmptyError(t *testing.T) {
	messages := summaryMessages(
		summaryCall("t1", "TodoWrite", map[string]any{"todos": []any{map[string]any{"status": "pending", "content": "old"}}}),
		summaryCall("t2", "todowrite", map[string]any{"todos": []any{map[string]any{"content": "new"}}}),
		summaryCall("t3", "TodoWrite", map[string]any{"todos": "invalid"}),
	)
	messages = append(messages, transcript.Message{Role: "user", Content: []transcript.Block{{"type": "tool_result", "tool_use_id": "unknown", "is_error": true, "content": " \n "}}})
	data := collectSummary(messages, len(messages))
	got := renderSummary(data, "header", summaryTestLimits())
	for _, want := range []string{"- [?] new", "## Errors seen\n- tool: ", "## Other tools used: TodoWrite (1x)"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary missing %q:\n%s", want, got)
		}
	}
}

func TestBuildSummaryUsesTokenDefragHistoryAndClipping(t *testing.T) {
	messages := []transcript.Message{
		{Role: "user", Content: []transcript.Block{{"type": "text", "text": "initial"}}},
		{Role: "user", Content: []transcript.Block{{"type": "text", "text": strings.Repeat("x", 4001)}}},
	}
	got := buildSummary(messages, len(messages), 8000, "synthetic", "~/.tokendefrag")
	if !strings.Contains(got, "[TokenDefrag:") || !strings.Contains(got, "~/.tokendefrag/history/synthetic.jsonl") {
		t.Error("summary is missing TokenDefrag branding or local recovery path")
	}
	if !strings.Contains(got, " … [1 more characters in the history file]") {
		t.Error("summary did not use the reference clipping note")
	}
}
