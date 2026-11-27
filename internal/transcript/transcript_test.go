package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadBranchesAndStreamingFragments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project", "session.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data := strings.Join([]string{
		`{"uuid":"u1","type":"user","sessionId":"s","message":{"role":"user","content":"First request"}}`,
		`{"uuid":"a1","parentUuid":"u1","type":"assistant","timestamp":"2026-11-01T00:00:00Z","message":{"id":"msg_1","role":"assistant","model":"claude-test","content":[{"type":"text","text":"part one"}],"usage":{"input_tokens":100,"output_tokens":2}}}`,
		`{"uuid":"a2","parentUuid":"a1","type":"assistant","timestamp":"2026-11-01T00:00:00Z","message":{"id":"msg_1","role":"assistant","model":"claude-test","content":[{"type":"tool_use","id":"call_1","name":"Read","input":{"file_path":"example.txt"}}]}}`,
		`{"uuid":"u2","parentUuid":"a2","type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"result"}]}}`,
		`{"uuid":"a3","parentUuid":"u2","type":"assistant","timestamp":"2026-11-01T00:01:00Z","message":{"id":"msg_2","role":"assistant","model":"claude-test","content":[{"type":"thinking","thinking":"private","signature":"sig"},{"type":"text","text":"Done"}],"usage":{"input_tokens":3,"output_tokens":4,"cache_creation_input_tokens":50,"cache_read_input_tokens":100,"cache_creation":{"ephemeral_5m_input_tokens":20,"ephemeral_1h_input_tokens":30}}}}`,
	}, "\n")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	calls, err := Read(File{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("got %d calls", len(calls))
	}
	call := calls[1]
	if call.Usage.Cache5m != 20 || call.Usage.Cache1h != 30 {
		t.Fatalf("bad TTL split: %#v", call.Usage)
	}
	if len(call.Messages) != 3 || len(call.Messages[1].Content) != 2 {
		t.Fatalf("bad reconstructed history: %#v", call.Messages)
	}
	if call.Messages[2].Content[0]["tool_use_id"] != "call_1" {
		t.Fatal("tool result lost")
	}
}

func TestDiscoverDoesNotLeakProjectNames(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "secret-project", "private-session.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := Discover(root, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || strings.Contains(files[0].ID+files[0].Project, "private") || len(files[0].ID) != 12 {
		t.Fatalf("unsafe identity: %#v", files)
	}
}
