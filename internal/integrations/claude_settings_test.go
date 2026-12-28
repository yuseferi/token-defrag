package integrations

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeManagedHooks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	path := filepath.Join(dir, "settings.json")
	const existing = `{"count":9007199254740993,"hooks":{"PostToolUse":[{"hooks":[{"command":"other","type":"command"}],"matcher":"Bash"}],"PreToolUse":[]}}`
	if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(want string, args ...string) []byte {
		t.Helper()
		var out bytes.Buffer
		if Claude(args, &out) != nil || !strings.Contains(out.String(), want) {
			t.Fatalf("%v: %s", args, out.String())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	initial := run("shadow", "install-hooks")
	if !bytes.Equal(initial, run("shadow", "install-hooks")) || !bytes.Equal(initial, run("shadow", "doctor")) {
		t.Fatal("reinstall or doctor changed settings")
	}
	data := run("live", "install-hooks", "--live")
	if bytes.Count(data, []byte(hookMarker)) != 1 || !bytes.Contains(data, []byte("claude-hook --live")) {
		t.Fatal("expected one live hook")
	}
	run("live", "doctor")
	if !bytes.Equal(initial, run("shadow", "install-hooks")) {
		t.Fatal("failed to restore shadow mode")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, run("removed", "uninstall-hooks")); err != nil || compact.String() != existing {
		t.Fatal("changed unrelated settings", compact.String(), err)
	}
	run("No managed", "uninstall-hooks")
}

func TestClaudeSettingsFailClosed(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	path := filepath.Join(dir, "settings.json")
	for _, input := range []string{`null`, `{`, `{"x":1,"x":2}`, `{"hooks":null}`, `{"hooks":{"PostToolUse":{}}}`,
		`{"hooks":{"PostToolUse":[{"hooks":[{"command":"manual claude-hook"}]}]}}`} {
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if Claude([]string{"install-hooks"}, &out) == nil {
			t.Fatal("accepted", input)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != input {
			t.Fatal("settings overwritten", err)
		}
	}
}

func TestManualHookDetectionIgnoresOtherTools(t *testing.T) {
	for command, want := range map[string]bool{
		"tokendefrag claude-hook --live":                     true,
		"/opt/bin/tokendefrag claude-hook":                   true,
		"sh -c 'tokendefrag claude-hook'":                    true,
		`if [ -x "$HOME/.orca/agent-hooks/claude-hook.sh" ]`: false,
		"/other/claude-hook --live":                          false,
	} {
		if manualCommand.MatchString(command) != want {
			t.Errorf("%q: want %v", command, want)
		}
	}
	dir := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	other := `{"hooks":{"PostToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"/x/agent-hooks/claude-hook.sh"}]}]}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	if hook := Inspect().Claude; hook.Manual || hook.Mode != "absent" {
		t.Fatalf("another tool's hook was treated as ours: %+v", hook)
	}
}

func TestClaudeSettingsProtectChanges(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	path := filepath.Join(dir, "settings.json")
	command := hookCommand("/Users/Dev's Folder/bin/tokendefrag", true)
	if !managedCommand.MatchString(strings.TrimSuffix(command, hookMarker)) {
		t.Fatal("quoted installer path not recognized")
	}
	group := bashHook("/bin/tokendefrag", false)
	group["hooks"].([]any)[0].(map[string]any)["command"] = "other && " + command
	data, err := json.Marshal(map[string]any{"hooks": map[string]any{"PostToolUse": []any{group}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(path, nil, data); err != nil {
		t.Fatal(err)
	}
	if replaceFile(path, nil, []byte("{}")) == nil || replaceFile(path, []byte("{}"), nil) == nil {
		t.Fatal("overwrote a concurrent settings change")
	}
	for _, action := range []string{"install-hooks", "uninstall-hooks"} {
		var out bytes.Buffer
		if Claude([]string{action}, &out) == nil {
			t.Fatal("accepted modified command")
		}
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(data, after) {
		t.Fatal("changed settings", err)
	}
}
