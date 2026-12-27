package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/shadow"
)

func hookFixture(t *testing.T) (string, string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	t.Setenv("TOKENDEFRAG_CLAUDE_PROXY", "")
	noise := strings.Repeat("compiling package fragment 1234\n", 450)
	log := "start\n" + noise + "before\nsettings.env:2 expected quartz TD-4821\nafter\n" + noise + "end"
	encoded, err := json.Marshal(log)
	if err != nil {
		t.Fatal(err)
	}
	return home, log, `{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_use_id":"toolu_01test","tool_input":{"command":"make"},"tool_response":{"stdout":` + string(encoded) + `,"stderr":"warning","interrupted":false,"isImage":false,"noOutputExpected":false}}`
}

func invokeHook(t *testing.T, input string, args ...string) (string, string) {
	t.Helper()
	var out, diag bytes.Buffer
	if runClaudeHook(args, strings.NewReader(input), &out, &diag) != 0 {
		t.Fatal("hook failed")
	}
	return out.String(), diag.String()
}

func TestClaudeHookShadow(t *testing.T) {
	home, _, input := hookFixture(t)
	out, diag := invokeHook(t, input)
	if out != "" || !strings.Contains(diag, "estimated tokens") || strings.Contains(diag, "TD-4821") {
		t.Fatal("expected only numeric shadow estimates on stderr")
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 1 || files[0].Name() != "stats" {
		t.Fatal("shadow should write only metrics", err)
	}
	data, err := os.ReadFile(filepath.Join(home, "stats", "claude-hook.jsonl"))
	if err != nil || bytes.ContainsAny(data, "/\\") || bytes.Contains(data, []byte("TD-4821")) || bytes.Contains(data, []byte("make")) || bytes.Contains(data, []byte("toolu_")) {
		t.Fatal("missing ledger or content leak", err)
	}
	var report bytes.Buffer
	if Main([]string{"stats"}, &report, &report) != 0 || !strings.Contains(report.String(), "1 could shrink") || strings.Contains(report.String(), "$") {
		t.Fatal(report.String())
	}
	if err := shadow.WriteMode(shadow.ModeLive); err != nil {
		t.Fatal(err)
	}
	if out, _ := invokeHook(t, input); out != "" {
		t.Fatal("hook needs its own explicit opt-in")
	}
}

func TestClaudeHookLive(t *testing.T) {
	home, original, input := hookFixture(t)
	out, diag := invokeHook(t, input, "--live")
	var reply struct {
		HookSpecificOutput struct {
			HookEventName     string
			UpdatedToolOutput map[string]any
		}
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil || diag != "" || reply.HookSpecificOutput.HookEventName != "PostToolUse" {
		t.Fatal("invalid response", err)
	}
	r := reply.HookSpecificOutput.UpdatedToolOutput
	text, ok := r["stdout"].(string)
	if !strings.Contains(text, "previous line repeated 449 more times") || strings.Contains(text, "omitted") {
		t.Fatal("expected repeat counts before any lossy trimming")
	}
	if !ok || len(text) >= len(original) || !strings.HasPrefix(text, "start\n") || !strings.Contains(text, "\nend\n") || !strings.Contains(text, "before\nsettings.env:2 expected quartz TD-4821\nafter") {
		t.Fatal("missing diagnostic, context or boundaries")
	}
	if len(r) != 5 || r["stderr"] != "warning" || r["interrupted"] != false || r["isImage"] != false || r["noOutputExpected"] != false {
		t.Fatal("changed metadata")
	}
	files, err := os.ReadDir(filepath.Join(home, "condensed"))
	if err != nil || len(files) != 1 {
		t.Fatal("missing original", err)
	}
	path := filepath.Join(home, "condensed", files[0].Name())
	data, err := os.ReadFile(path)
	if err != nil || string(data) != original || !strings.Contains(text, home+"/condensed/"+files[0].Name()) {
		t.Fatal("recovery mismatch", err)
	}
	if again, _ := invokeHook(t, input, "--live"); again != out {
		t.Fatal("unstable output")
	}
}

func TestClaudeHookUniqueLog(t *testing.T) {
	_, _, input := hookFixture(t)
	parts := strings.Split(input, "fragment 1234")
	for i := range len(parts) - 1 {
		parts[i] += "module " + strconv.Itoa(i)
	}
	out, _ := invokeHook(t, strings.Join(parts, ""), "--live")
	if !strings.Contains(out, "omitted") || !strings.Contains(out, "TD-4821") || !strings.Contains(out, "module 899") {
		t.Fatal("expected trimming with diagnostic and tail preserved")
	}
	if err := shadow.SetCleanupOnly(true); err != nil {
		t.Fatal(err)
	}
	if out, _ := invokeHook(t, strings.Join(parts, ""), "--live"); out != "" {
		t.Fatal("cleanup-only mode omitted unique lines")
	}
	if out, _ := invokeHook(t, input, "--live"); !strings.Contains(out, "previous line repeated") {
		t.Fatal("cleanup-only mode disabled repeat compression")
	}
}

func TestClaudeHookBypass(t *testing.T) {
	home, original, input := hookFixture(t)
	for _, pair := range [][2]string{
		{"PostToolUse", "PostToolUseFailure"}, {"Bash", "Read"}, {"toolu_01test", ""},
		{`"stdout":`, `"stdout":"other","stdout":`},
		{"make", "cat AGENTS.md"}, {"make", "cat ~/.tokendefrag/condensed/1234567890abcdef.txt"},
		{`"interrupted":false`, `"interrupted":true`}, {`"isImage":false`, `"isImage":true`},
		{`"noOutputExpected":false`, `"backgroundTaskId":"x"`}, {`"warning"`, `null`},
		{"start", "[TokenDefrag: lines"}, {"start", `\u0000`},
	} {
		if out, _ := invokeHook(t, strings.Replace(input, pair[0], pair[1], 1), "--live"); out != "" {
			t.Fatalf("rewrote %q", pair)
		}
	}
	encoded, _ := json.Marshal(original)
	for _, invalid := range []string{"", input + "{}", strings.Repeat(" ", maxHookBytes) + input, strings.Replace(input, string(encoded), `"ok"`, 1)} {
		if out, _ := invokeHook(t, invalid, "--live"); out != "" {
			t.Fatal("rewrote invalid or small input")
		}
	}
	if err := os.WriteFile(filepath.Join(home, "condensed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _ := invokeHook(t, input, "--live"); out != "" {
		t.Fatal("rewrote without recovery")
	}
	stats, _, err := shadow.ReadActivity(home, time.Time{}, false)
	if err != nil || stats.ClaudeHook == nil || stats.ClaudeHook.Live.Failed != 1 || stats.ClaudeHook.Live.Tokens != 0 {
		t.Fatal("failed recovery must not count savings", err)
	}
}

func TestClaudeHookOffAndProxy(t *testing.T) {
	home, _, input := hookFixture(t)
	checkFallbackPaused := func() {
		t.Helper()
		var out, diag bytes.Buffer
		if handleClaudeHook([]string{"--live"}, strings.NewReader(input), &out, &diag, true) != 0 || out.Len()+diag.Len() != 0 {
			t.Fatal("native fallback did not bypass")
		}
	}
	t.Setenv("TOKENDEFRAG_CLAUDE_NATIVE", "1")
	if out, diag := invokeHook(t, input, "--live"); out+diag != "" {
		t.Fatal("standalone hook active alongside native launcher")
	}
	t.Setenv("TOKENDEFRAG_CLAUDE_NATIVE", "")
	t.Setenv("TOKENDEFRAG_CLAUDE_PROXY", "1")
	checkFallbackPaused()
	if out, diag := invokeHook(t, input, "--live"); out+diag != "" {
		t.Fatal("hook active alongside proxy")
	}
	t.Setenv("TOKENDEFRAG_CLAUDE_PROXY", "")
	if err := shadow.WriteMode(shadow.ModeOff); err != nil {
		t.Fatal(err)
	}
	if out, diag := invokeHook(t, input, "--live"); out+diag != "" {
		t.Fatal("hook active when off")
	}
	checkFallbackPaused()
	if _, err := os.Stat(filepath.Join(home, "stats")); !os.IsNotExist(err) {
		t.Fatal("bypass recorded metrics")
	}
}

func TestClaudeHookMetricsFailureDoesNotBlockRewrite(t *testing.T) {
	home, _, input := hookFixture(t)
	if err := os.WriteFile(filepath.Join(home, "stats"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _ := invokeHook(t, input, "--live"); !strings.Contains(out, "TD-4821") {
		t.Fatal("ledger failure blocked output")
	}
}
