package pi

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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
