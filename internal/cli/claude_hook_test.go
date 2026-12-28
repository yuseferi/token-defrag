package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemovedClaudeHook(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	input := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(input, []byte(`{"hook_event_name":"PostToolUse","tool_name":"Bash"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stdin, err := os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	old := os.Stdin
	os.Stdin = stdin
	defer func() { os.Stdin = old }()

	var out, diag bytes.Buffer
	if Main([]string{"claude-hook", "--live"}, &out, &diag) != 0 || out.Len()+diag.Len() != 0 {
		t.Fatal("an installed hook must stay silent and succeed", out.String(), diag.String())
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatal("the hook wrote files", err)
	}
	if Main([]string{"claude", "install-hooks"}, &out, &diag) != 1 || !strings.Contains(diag.String(), "tokendefrag claude --live") {
		t.Fatal("install-hooks must point to the replacement", diag.String())
	}
}
