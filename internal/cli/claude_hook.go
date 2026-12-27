package cli

import (
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/shadow"
)

const maxHookBytes = 2 << 20

var hookToolID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

// A successful hook with empty stdout leaves Claude's tool result untouched.
// Never echo input, command text or parser errors into a session.
func runClaudeHook(args []string, in io.Reader, out, diagnostics io.Writer) int {
	return handleClaudeHook(args, in, out, diagnostics, false)
}

func handleClaudeHook(args []string, in io.Reader, out, diagnostics io.Writer, nativeFallback bool) int {
	live := len(args) == 1 && args[0] == "--live"
	if len(args) > 0 && !live {
		fmt.Fprintln(diagnostics, "usage: tokendefrag claude-hook [--live]")
		return 1
	}
	home := shadow.Home()
	if os.Getenv("TOKENDEFRAG_CLAUDE_PROXY") != "" || (!nativeFallback && os.Getenv("TOKENDEFRAG_CLAUDE_NATIVE") != "") || !filepath.IsAbs(home) || shadow.ReadMode() == shadow.ModeOff {
		return 0
	}
	data, err := io.ReadAll(io.LimitReader(in, maxHookBytes+1))
	if err != nil || len(data) > maxHookBytes || !jsontext.Value(data).IsValid() {
		return 0
	}
	var event struct {
		Input struct {
			Command string `json:"command"`
		} `json:"tool_input"`
		Event    string                     `json:"hook_event_name"`
		Tool     string                     `json:"tool_name"`
		ID       string                     `json:"tool_use_id"`
		Response map[string]json.RawMessage `json:"tool_response"`
	}
	if json.Unmarshal(data, &event) != nil || event.Event != "PostToolUse" || event.Tool != "Bash" || !hookToolID.MatchString(event.ID) {
		return 0
	}
	r := event.Response
	// Be conservative about unrecognized Bash variants (images, background
	// jobs, already persisted output). Keep stderr and metadata verbatim.
	for key, value := range r {
		switch key {
		case "stdout", "stderr", "interrupted", "isImage":
		case "noOutputExpected":
			if string(value) != "false" {
				return 0
			}
		default:
			return 0
		}
	}
	var text string
	if string(r["interrupted"]) != "false" || string(r["isImage"]) != "false" ||
		!strings.HasPrefix(string(r["stderr"]), `"`) || !strings.HasPrefix(string(r["stdout"]), `"`) || json.Unmarshal(r["stdout"], &text) != nil ||
		strings.ContainsAny(text, "\x00\ufffd") || strings.Count(text, "\n") > 50000 {
		return 0
	}
	start := time.Now()
	before := rules.Tokens(text)
	metric := shadow.HookEvent{Time: start.UTC(), Live: live, Before: before, After: before, NativeFallback: nativeFallback}
	defer func() {
		metric.Micros = time.Since(start).Microseconds()
		shadow.RecordHook(home, metric)
	}()
	shorter, file := rules.TrimStandalone(text, event.ID, event.Input.Command, home, !shadow.CleanupOnly())
	if shorter == "" {
		return 0
	}
	if !live {
		metric.After = rules.Tokens(shorter)
		fmt.Fprintf(diagnostics, "TokenDefrag shadow: Bash stdout %d -> %d estimated tokens\n", before, metric.After)
		return 0
	}
	if shadow.StoreRecovery(home, file) != nil {
		metric.Failed = true
		return 0
	}
	r["stdout"], _ = json.Marshal(shorter)
	err = json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": event.Event, "updatedToolOutput": r,
	}})
	if err != nil {
		metric.Failed = true
	} else {
		metric.After = rules.Tokens(shorter)
	}
	return 0
}
