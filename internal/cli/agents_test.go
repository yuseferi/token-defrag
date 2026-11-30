package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexPiReportsArePrivateAndUnpriced(t *testing.T) {
	for _, agent := range []string{"codex", "pi"} {
		t.Run(agent, func(t *testing.T) {
			d := t.TempDir()
			dir := filepath.Join(d, "sessions", "private-project")
			if agent == "codex" {
				dir = filepath.Join(d, "sessions", "2026", "01", "01")
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			name := "example.jsonl"
			data := `{"type":"session","version":3,"id":"private-session","cwd":"/private-project"}
{"type":"message","id":"a","parentId":null,"message":{"role":"user","content":"sensitive-content"}}
{"type":"message","id":"b","parentId":"a","message":{"role":"assistant","provider":"provider","model":"unknown-model","content":[],"usage":{"input":100,"output":20}}}
`
			flag := "--pi-dir"
			if agent == "codex" {
				flag = "--codex-home"
				name = "rollout-test.jsonl"
				data = `{"type":"session_meta","payload":{"cwd":"/private-project"}}
{"type":"turn_context","payload":{"model":"unknown-model"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"sensitive-content"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[]}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":20,"output_tokens":10},"total_token_usage":{"input_tokens":100,"cached_input_tokens":20,"output_tokens":10}}}}
`
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			var out, errout bytes.Buffer
			args := []string{"estimate", "--agent", agent, flag, d, "--since", "0d", "--json"}
			if Main(args, &out, &errout) != 0 {
				t.Fatalf("failed %s", errout.String())
			}
			result := out.String()
			if strings.Contains(result, "sensitive-content") || strings.Contains(result, "private-project") || strings.Contains(result, "private-session") || strings.Contains(result, d) {
				t.Fatal("private data leaked")
			}
			if !strings.Contains(result, `"unpriced_calls": 1`) {
				t.Fatal("unknown model not counted")
			}
			var out2, err2 bytes.Buffer
			if Main(args, &out2, &err2) != 0 || out2.String() != result {
				t.Fatal("nondeterministic report")
			}
		})
	}
}
