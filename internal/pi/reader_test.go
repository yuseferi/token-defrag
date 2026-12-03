package pi

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func TestActiveBranchCompactionAndAuxiliary(t *testing.T) {
	d := t.TempDir()
	dir := filepath.Join(d, "sessions", "--example--")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := `{"type":"session","version":3,"id":"synthetic","cwd":"/private/example"}
{"type":"message","id":"a","parentId":null,"message":{"role":"user","content":"old secret"}}
{"type":"message","id":"b","parentId":"a","message":{"role":"assistant","provider":"openai","model":"unknown-model","content":[{"type":"text","text":"old"}],"usage":{"input":100,"output":20,"cacheRead":30,"cacheWrite":0}}}
{"type":"message","id":"abandoned","parentId":"b","message":{"role":"assistant","content":[],"usage":{"input":999,"output":1}}}
{"type":"message","id":"c","parentId":"b","message":{"role":"user","content":"retained"}}
{"type":"compaction","id":"d","parentId":"c","firstKeptEntryId":"c","summary":"summary"}
{"type":"context_edit","id":"e","parentId":"d","targetId":"c","replacement":{"content":"replacement"}}
{"type":"usage","id":"f","parentId":"e","model":"unknown-model","provider":"openai","usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0,"cost":{"total":0.01}}}
{"type":"message","id":"g","parentId":"f","message":{"role":"assistant","provider":"openai","model":"unknown-model","content":[],"usage":{"input":50,"output":10,"cacheRead":20,"cacheWrite":5}}}
{"type":"message","id":"h","parentId":"g","message":{"role":"assistant","content":[]}}
`
	if err := os.WriteFile(filepath.Join(dir, "test.jsonl"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	files, err := Discover(d, nil, "")
	if err != nil || len(files) != 1 {
		t.Fatal("discover", err)
	}
	calls, missing, err := Read(files[0])
	if err != nil || len(calls) != 3 || missing != 1 {
		t.Fatalf("calls %d missing %d err %v", len(calls), missing, err)
	}
	if !calls[1].Auxiliary || calls[2].Usage.Cache5m != 5 {
		t.Fatal("usage")
	}
	again, skipped, err := Read(files[0])
	if err != nil || skipped != missing || !reflect.DeepEqual(again, calls) {
		t.Fatal("nondeterministic")
	}
	s := ""
	for _, m := range calls[2].Messages {
		for _, b := range m.Content {
			if v, ok := b["text"].(string); ok {
				s += v
			}
		}
	}
	if !strings.Contains(s, "summary") || !strings.Contains(s, "replacement") || strings.Contains(s, "old secret") || strings.Contains(s, "retained") {
		t.Fatalf("bad synthetic context: %s", s)
	}
}

func TestToolResultUsageIsAuxiliary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	data := `{"type":"session","version":3,"id":"synthetic"}
{"type":"model_change","id":"m","parentId":null,"provider":"anthropic","modelId":"model-a"}
{"type":"message","id":"u","parentId":"m","message":{"role":"user","content":"hello"}}
{"type":"message","id":"a","parentId":"u","message":{"role":"assistant","provider":"anthropic","model":"model-a","content":[],"usage":{"input":100,"output":5}}}
{"type":"message","id":"unused","parentId":"a","message":{"role":"toolResult","toolCallId":"t0","content":[]}}
{"type":"message","id":"tool","parentId":"unused","message":{"role":"toolResult","toolCallId":"t1","content":[],"usage":{"input":10,"output":2,"cacheRead":3,"cacheWrite":8,"cacheWrite1h":2,"cost":{"total":0.25}}}}
{"type":"message","id":"bad","parentId":"tool","message":{"role":"toolResult","toolCallId":"t2","content":[],"usage":{"input":-1,"output":2}}}
{"type":"message","id":"z","parentId":"bad","message":{"role":"assistant","provider":"anthropic","model":"model-a","content":[],"usage":{"input":20,"output":1}}}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	calls, missing, err := Read(transcript.File{Path: path, ID: "session"})
	if err != nil || len(calls) != 3 || missing != 1 {
		t.Fatalf("calls %d missing %d err %v", len(calls), missing, err)
	}
	c := calls[1]
	if calls[0].Auxiliary || !c.Auxiliary || calls[2].Auxiliary || c.ID != "session:tool" || c.Model != "model-a" || c.Provider != "anthropic" || c.Usage.Input != 10 || c.Usage.Output != 2 || c.Usage.CacheRead != 3 || c.Usage.Cache5m != 6 || c.Usage.Cache1h != 2 || !c.HasRecordedCost || c.RecordedCost != 0.25 {
		t.Fatalf("unexpected calls: %+v", calls)
	}
}

func TestOversizedRecordPreservesCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	data := `{"type":"session","version":3}
{"type":"message","id":"a","message":{"role":"user","content":"first"}}
{"type":"message","id":"b","parentId":"a","message":{"role":"assistant","content":"answer","usage":{"input":1,"output":1}}}
` + strings.Repeat("x", 10000) + `
{"type":"message","id":"c","parentId":"b","message":{"role":"user","content":"second"}}
{"type":"message","id":"d","parentId":"c","message":{"role":"assistant","content":"answer","usage":{"input":2,"output":1}}}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	calls, missing, skipped, err := readWithLimit(transcript.File{Path: path, ID: "s"}, 256)
	if err != nil || len(calls) != 2 || missing != 0 || skipped != 1 || calls[1].Usage.Input != 2 {
		t.Fatalf("calls %v missing %d skipped %d err %v", calls, missing, skipped, err)
	}
}
