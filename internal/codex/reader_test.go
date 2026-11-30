package codex

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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
