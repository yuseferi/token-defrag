package codex

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func TestRolloutUsageAndPrivacy(t *testing.T) {
	d := t.TempDir()
	dir := filepath.Join(d, "sessions", "2026", "11", "30")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := `{"type":"session_meta","payload":{"cwd":"/private/example-project"}}
{"type":"turn_context","payload":{"model":"unknown-model"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"private prompt"}]}}
{"type":"event_msg","payload":{"type":"token_count","info":null}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"private output"}]}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":75,"cache_write_input_tokens":10,"output_tokens":20},"total_token_usage":{"input_tokens":100,"cached_input_tokens":75,"cache_write_input_tokens":10,"output_tokens":20}}}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":75,"cache_write_input_tokens":10,"output_tokens":20},"total_token_usage":{"input_tokens":100,"cached_input_tokens":75,"cache_write_input_tokens":10,"output_tokens":20}}}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"missing"}]}}
`
	if err := os.WriteFile(filepath.Join(dir, "rollout-1.jsonl"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	files, err := Discover(d, nil, "example-project")
	if err != nil || len(files) != 1 {
		t.Fatalf("discover: %v", err)
	}
	calls, missing, err := Read(files[0])
	if err != nil || len(calls) != 1 || missing != 1 {
		t.Fatalf("calls %d missing %d err %v", len(calls), missing, err)
	}
	u := calls[0].Usage
	if u.Input != 15 || u.CacheRead != 75 || u.Cache5m != 10 || u.Output != 20 {
		t.Fatalf("usage %+v", u)
	}
	again, m2, err := Read(files[0])
	if err != nil || m2 != missing || !reflect.DeepEqual(calls, again) {
		t.Fatal("nondeterministic")
	}
	if strings.Contains(files[0].Project, "example") {
		t.Fatal("project leaked")
	}
}

func TestOversizedRecordPreservesCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	data := `{"type":"response_item","payload":{"type":"message","role":"user","content":"first"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":"answer"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1,"output_tokens":1}}}}
` + strings.Repeat("x", 10000) + `
{"type":"response_item","payload":{"type":"message","role":"user","content":"second"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":"answer"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":2,"output_tokens":1}}}}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	calls, missing, skipped, err := readWithLimit(transcript.File{Path: path, ID: "s"}, 256)
	if err != nil || len(calls) != 2 || missing != 0 || skipped != 1 || calls[1].Usage.Input != 2 {
		t.Fatalf("calls %v missing %d skipped %d err %v", calls, missing, skipped, err)
	}
}

func TestCustomToolInputAndCompactedToolHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	data := `{"type":"response_item","payload":{"type":"message","role":"user","content":"start"}}
{"type":"response_item","payload":{"type":"custom_tool_call","call_id":"live","name":"shell","input":"echo live"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1,"output_tokens":1}}}}
{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"live","output":"live result"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":"ok"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":2,"output_tokens":1}}}}
{"type":"compacted","payload":{"replacement_history":[{"type":"message","role":"user","content":"summary"},{"type":"function_call","call_id":"f","name":"read","arguments":"{\"file\":\"a\"}"},{"type":"function_call_output","call_id":"f","output":"contents"},{"type":"custom_tool_call","call_id":"c","name":"shell","input":"echo kept"},{"type":"custom_tool_call_output","call_id":"c","output":"kept result"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":"done"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":3,"output_tokens":1}}}}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	calls, missing, err := Read(transcript.File{Path: path, ID: "s"})
	if err != nil || missing != 0 || len(calls) != 3 {
		t.Fatalf("calls %v missing %d err %v", calls, missing, err)
	}
	if b := calls[1].Messages[1].Content[0]; b["input"] != "echo live" || b["id"] != "live" {
		t.Fatalf("live custom tool: %v", b)
	}
	m := calls[2].Messages
	if len(m) != 5 || !reflect.DeepEqual(m[1].Content[0]["input"], map[string]any{"file": "a"}) || m[2].Content[0]["content"] != "contents" || m[3].Content[0]["input"] != "echo kept" || m[4].Content[0]["content"] != "kept result" {
		t.Fatalf("replacement history: %#v", m)
	}
}
