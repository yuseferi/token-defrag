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

func TestOversizedRecordPreservesCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	data := `{"uuid":"u1","type":"user","message":{"role":"user","content":"first"}}
{"uuid":"a1","parentUuid":"u1","type":"assistant","message":{"id":"m1","model":"m","content":"answer","usage":{"input_tokens":1,"output_tokens":1}}}
` + strings.Repeat("x", 10000) + `
{"uuid":"u2","parentUuid":"a1","type":"user","message":{"role":"user","content":"second"}}
{"uuid":"a2","parentUuid":"u2","type":"assistant","message":{"id":"m2","model":"m","content":"answer","usage":{"input_tokens":2,"output_tokens":1}}}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	calls, skipped, err := readWithLimit(File{Path: path}, 256)
	if err != nil || len(calls) != 2 || skipped != 1 || calls[1].Usage.Input != 2 {
		t.Fatalf("calls %v skipped %d err %v", calls, skipped, err)
	}
}

func TestDiscoverSubagentProject(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"my-project/session.jsonl", "my-project/session/subagents/agent-one.jsonl", "other/session/subagents/agent-two.jsonl"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := Discover(root, nil, "MY-PROJECT")
	if err != nil || len(files) != 2 || files[0].Project != files[1].Project || files[0].Project != pseudonym("my-project") {
		t.Fatalf("filtered files %#v err %v", files, err)
	}
	if files, err := Discover(root, nil, "subagents"); err != nil || len(files) != 0 {
		t.Fatalf("incorrect subagents project: %#v err %v", files, err)
	}
	files, err = Discover(filepath.Join(root, "my-project", "session.jsonl"), nil, "my-project")
	if err != nil || len(files) != 1 || files[0].Project != pseudonym("my-project") {
		t.Fatalf("single file discovery %#v err %v", files, err)
	}
	for _, tc := range []struct {
		root  string
		count int
	}{
		{filepath.Join(root, "my-project"), 2},
		{filepath.Join(root, "my-project", "session", "subagents", "agent-one.jsonl"), 1},
	} {
		files, err := Discover(tc.root, nil, "MY-PROJECT")
		if err != nil || len(files) != tc.count {
			t.Fatalf("root %q: files %#v err %v", tc.root, files, err)
		}
		for _, file := range files {
			if file.Project != pseudonym("my-project") {
				t.Fatalf("root %q: wrong project %#v", tc.root, file)
			}
		}
		files, err = Discover(tc.root, nil, "subagents")
		if err != nil || len(files) != 0 {
			t.Fatalf("root %q: subagents incorrectly matched: %#v, %v", tc.root, files, err)
		}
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
