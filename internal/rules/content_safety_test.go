package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func historyFixture(name string, oldInput, newInput map[string]any, content any) []transcript.Message {
	call := func(id string, input map[string]any) transcript.Message {
		return transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": "tool_use", "id": id, "name": name, "input": input}}}
	}
	return []transcript.Message{
		textMessage("user", "first"), call("old", oldInput),
		{Role: "user", Content: []transcript.Block{{"type": "tool_result", "tool_use_id": "old", "content": content}}},
		call("new", newInput), resultMessage("new", fmt.Sprint(content)),
		textMessage("user", "protected 1"), textMessage("user", "protected 2"), textMessage("user", "protected 3"),
	}
}

func safetyConfig() Config {
	cfg := DefaultConfig()
	cfg.HistoryMinSaving = 1
	cfg.LargeOutputTokens = 1000000
	return cfg
}

func TestHistoryRewritesPreserveMixedMedia(t *testing.T) {
	for _, name := range []string{"Read", "Grep"} {
		for _, media := range []string{"image", "document"} {
			t.Run(name+"/"+media, func(t *testing.T) {
				input := map[string]any{"file_path": "fixture.txt", "pattern": "needle"}
				content := []any{map[string]any{"type": "text", "text": strings.Repeat("long output ", 300)}, map[string]any{"type": media, "source": map[string]any{"data": "data"}}}
				messages := historyFixture(name, input, input, content)
				plan := Apply(&Session{}, messages, 10000, safetyConfig())
				if !reflect.DeepEqual(plan.Messages[2].Content[0]["content"], content) || len(plan.Changes) != 0 {
					t.Fatalf("mixed media changed: %v", plan.Changes)
				}
			})
		}
	}
}

func TestReplayRewritePreservesNewMixedMedia(t *testing.T) {
	original := strings.Repeat("long output ", 300)
	input := map[string]any{"file_path": "fixture.txt"}
	messages := historyFixture("Read", input, input, original)
	session := &Session{}
	if plan := Apply(session, messages, 10000, safetyConfig()); len(plan.Changes) != 1 {
		t.Fatalf("fixture did not create a stale rewrite: %v", plan.Changes)
	}
	content := []any{map[string]any{"type": "text", "text": original}, map[string]any{"type": "image", "source": map[string]any{"data": "image"}}}
	messages[2].Content[0]["content"] = content
	plan := Apply(session, messages, 10000, safetyConfig())
	if !reflect.DeepEqual(plan.Messages[2].Content[0]["content"], content) {
		t.Fatal("frozen text rewrite dropped newly added media")
	}
}

func TestStaleReadRequiresCoveredRange(t *testing.T) {
	tests := []struct {
		name       string
		old, newer map[string]any
		want       bool
	}{
		{"whole by whole", nil, nil, true},
		{"partial by capped default read", map[string]any{"offset": 2500, "limit": 20}, nil, false},
		{"whole by partial", nil, map[string]any{"offset": 1, "limit": 10}, false},
		{"same range", map[string]any{"offset": 10, "limit": 10}, map[string]any{"offset": 10, "limit": 10}, true},
		{"contained", map[string]any{"offset": 10, "limit": 10}, map[string]any{"offset": 5, "limit": 20}, true},
		{"disjoint", map[string]any{"offset": 1, "limit": 10}, map[string]any{"offset": 11, "limit": 10}, false},
		{"partial overlap", map[string]any{"offset": 10, "limit": 10}, map[string]any{"offset": 15, "limit": 10}, false},
		{"unknown offset", map[string]any{"offset": "bad", "limit": 10}, map[string]any{"offset": 1, "limit": 100}, false},
		{"unknown limit", map[string]any{"offset": 1, "limit": 10}, map[string]any{"offset": 1}, false},
		{"overflow", map[string]any{"offset": 1, "limit": 10}, map[string]any{"offset": json.Number("9223372036854775807"), "limit": 2}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := func(fields map[string]any) map[string]any {
				m := map[string]any{"file_path": "fixture.txt"}
				for k, v := range fields {
					m[k] = v
				}
				return m
			}
			messages := historyFixture("Read", input(tc.old), input(tc.newer), strings.Repeat("long file line\n", 300))
			plan := Apply(&Session{}, messages, 10000, safetyConfig())
			if got := len(plan.Changes) == 1 && plan.Changes[0].Rule == StaleReads; got != tc.want {
				t.Fatalf("stale rewrite=%v, want %v: %v", got, tc.want, plan.Changes)
			}
		})
	}
}

func TestStaleReadFindsCoveringCallBeforeDifferentLaterRange(t *testing.T) {
	messages := historyFixture("Read", map[string]any{"file_path": "fixture.txt", "offset": 1, "limit": 10},
		map[string]any{"file_path": "fixture.txt", "offset": 1, "limit": 20}, strings.Repeat("long file line\n", 300))
	later := callMessage("latest", "Read", "fixture.txt")
	later.Content[0]["input"] = map[string]any{"file_path": "fixture.txt", "offset": 100, "limit": 10}
	messages = append(messages[:5], append([]transcript.Message{later, resultMessage("latest", "other lines")}, messages[5:]...)...)
	plan := Apply(&Session{}, messages, 10000, safetyConfig())
	if len(plan.Changes) != 1 || plan.Changes[0].Rule != StaleReads || plan.Changes[0].ToolID != "old" {
		t.Fatalf("earlier covering call was not found: %v", plan.Changes)
	}
}

func TestStaleReadReplayRejectsChangedRange(t *testing.T) {
	old := map[string]any{"file_path": "fixture.txt", "offset": 1, "limit": 10}
	newer := map[string]any{"file_path": "fixture.txt", "offset": 1, "limit": 20}
	messages := historyFixture("Read", old, newer, strings.Repeat("long file line\n", 300))
	session := &Session{}
	if plan := Apply(session, messages, 10000, safetyConfig()); len(plan.Changes) != 1 {
		t.Fatal("fixture must create stale rewrite")
	}
	messages[3].Content[0]["input"] = map[string]any{"file_path": "fixture.txt", "offset": 100, "limit": 20}
	plan := ApplyRequest(session, Request{Messages: messages, ReplayOnly: true}, safetyConfig())
	if len(plan.Applied) != 0 || plan.ReplaySaved != 0 {
		t.Fatal("replayed stale read after its covering range changed")
	}
}

func legacyFingerprint(messages []transcript.Message) string {
	hash := sha256.New()
	for _, message := range messages {
		hash.Write([]byte(message.Role))
		if message.Role == "system" {
			hash.Write([]byte(canonical(message)))
			hash.Write([]byte{0})
			continue
		}
		for _, block := range message.Content {
			kind := kind(block)
			hash.Write([]byte(kind))
			switch kind {
			case "text":
				text := stringField(block, "text")
				runes := []rune(text)
				first, last := text, text
				if len(runes) > 96 {
					first, last = string(runes[:96]), string(runes[len(runes)-96:])
				}
				hash.Write([]byte(fmt.Sprintf("%d|%s|%s", len(text), first, last)))
			case "tool_use":
				hash.Write([]byte(stringField(block, "id")))
			case "tool_result":
				hash.Write([]byte(fmt.Sprintf("%s|%t", stringField(block, "tool_use_id"), boolField(block, "is_error"))))
			}
		}
		hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func TestLegacyPruneSnapshotDoesNotReplay(t *testing.T) {
	messages := longSyntheticConversation(false)
	session := &Session{FloorTokens: 10000}
	first := ApplyRequest(session, pruneRequest(messages, 260000, nil), DefaultConfig())
	if !first.NewPrune {
		t.Fatal("fixture must create a prune")
	}
	stored := &session.Prunes[0]
	stored.PrefixHash = legacyFingerprint(messages[:stored.Boundary])
	stored.SuffixHash = legacyFingerprint(messages[stored.Boundary:])
	stored.ResumedMessages = 0
	data, err := session.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreSession(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range [][]transcript.Message{messages, first.Messages} {
		plan := ApplyRequest(restored, Request{Messages: input, ReplayOnly: true}, DefaultConfig())
		if plan.Prune != nil || plan.ReplaySaved != 0 {
			t.Fatal("legacy fingerprint must not replay")
		}
	}
}

func TestPruneResumeFingerprintsTransformedSuffix(t *testing.T) {
	messages := longSyntheticConversation(true)
	boundary := chooseBoundaryAfter(messages, DefaultConfig(), 1, 250000)
	var id, original string
	for _, message := range messages[boundary:] {
		for _, block := range message.Content {
			if kind(block) == "tool_result" {
				id, original = stringField(block, "tool_use_id"), stringField(block, "content")
				break
			}
		}
		if id != "" {
			break
		}
	}
	if id == "" || original == "" {
		t.Fatal("fixture needs a retained result")
	}
	session := &Session{FloorTokens: 10000, Rewrites: map[string]rewrite{id: {Hash: hashText(original), Text: "short", Rule: LargeOutputs, OriginalTokens: tokens(original)}}}
	first := ApplyRequest(session, pruneRequest(messages, 260000, func(r *Request) { r.StripThinking = true }), DefaultConfig())
	if !first.NewPrune {
		t.Fatal("fixture must prune")
	}
	data, err := session.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreSession(data)
	if err != nil {
		t.Fatal(err)
	}
	resumed := ApplyRequest(restored, Request{Messages: first.Messages, ReplayOnly: true}, DefaultConfig())
	if resumed.Skipped["pruned_resume_suffix_mismatch"] != 0 {
		t.Fatal("unchanged transformed suffix failed to resume")
	}
	changed := cloneMessages(first.Messages)
	for _, message := range changed {
		for _, block := range message.Content {
			if stringField(block, "tool_use_id") == id {
				block["content"] = "changed"
			}
		}
	}
	resumed = ApplyRequest(restored, Request{Messages: changed, ReplayOnly: true}, DefaultConfig())
	if resumed.Skipped["pruned_resume_suffix_mismatch"] != 1 {
		t.Fatal("changed transformed suffix accepted")
	}
}

func TestFrozenPruneInvalidatedByChangedContent(t *testing.T) {
	mutations := map[string]func([]transcript.Message){
		"text middle": func(m []transcript.Message) {
			m[1].Content[0]["text"] = strings.Repeat("a", 100) + "changed" + strings.Repeat("b", 100)
		},
		"tool input":     func(m []transcript.Message) { m[2].Content[0]["input"] = map[string]any{"file_path": "other"} },
		"tool name":      func(m []transcript.Message) { m[2].Content[0]["name"] = "Write" },
		"result content": func(m []transcript.Message) { m[3].Content[0]["content"] = "different result" },
		"result error":   func(m []transcript.Message) { m[3].Content[0]["is_error"] = true },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			messages := longSyntheticConversation(false)
			messages = append(messages[:1], append([]transcript.Message{textMessage("assistant", strings.Repeat("a", 100)+"initial"+strings.Repeat("b", 100)), callMessage("safety", "Read", "fixture"), resultMessage("safety", "original result")}, messages[1:]...)...)
			session := &Session{FloorTokens: 10000}
			first := ApplyRequest(session, pruneRequest(messages, 260000, nil), DefaultConfig())
			if !first.NewPrune || first.Prune.Boundary <= 3 {
				t.Fatal("fixture must prune modified content")
			}
			data, err := session.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			restored, err := RestoreSession(data)
			if err != nil {
				t.Fatal(err)
			}
			unchanged := ApplyRequest(restored, Request{Messages: messages, ReplayOnly: true}, DefaultConfig())
			if unchanged.Prune == nil {
				t.Fatal("unchanged history did not replay")
			}
			changed := cloneMessages(messages)
			mutate(changed)
			plan := ApplyRequest(restored, Request{Messages: changed, ReplayOnly: true}, DefaultConfig())
			if plan.Prune != nil || plan.ReplaySaved != 0 {
				t.Fatal("changed history replayed frozen summary")
			}
		})
	}
}

func TestPruneReplayIgnoresMovingCacheControl(t *testing.T) {
	messages := longSyntheticConversation(false)
	messages = append(messages[:1], append([]transcript.Message{
		callMessage("cache-call", "Read", "fixture"), resultMessage("cache-call", "original result"),
	}, messages[1:]...)...)
	marker := map[string]any{"type": "ephemeral"}
	messages[1].Content[0]["cache_control"] = marker
	session := &Session{FloorTokens: 10000}
	first := ApplyRequest(session, pruneRequest(messages, 260000, nil), DefaultConfig())
	if !first.NewPrune || first.Prune.Boundary <= 2 {
		t.Fatal("fixture must prune the call and result")
	}
	moved := cloneMessages(messages)
	delete(moved[1].Content[0], "cache_control")
	moved[2].Content[0]["cache_control"] = marker
	plan := ApplyRequest(session, Request{Messages: moved, ReplayOnly: true}, DefaultConfig())
	if plan.Prune == nil || plan.ReplaySaved == 0 {
		t.Fatal("moving cache_control prevented prefix replay")
	}
	for _, field := range []string{"input", "content"} {
		changed := cloneMessages(moved)
		if field == "input" {
			changed[1].Content[0]["input"] = map[string]any{"file_path": "different"}
		} else {
			changed[2].Content[0]["content"] = "different result"
		}
		plan := ApplyRequest(session, Request{Messages: changed, ReplayOnly: true}, DefaultConfig())
		if plan.Prune != nil || plan.ReplaySaved != 0 {
			t.Fatalf("changed %s replayed stale summary", field)
		}
	}
}

func TestFingerprintIgnoresNestedCacheControl(t *testing.T) {
	messages := []transcript.Message{
		{Role: "system", Content: []transcript.Block{{"type": "custom", "nested": map[string]any{"cache_control": map[string]any{"type": "ephemeral"}, "value": "keep"}}}, OutputConfig: []byte(`{"cache_control":{"type":"ephemeral"},"effort":"high"}`)},
		{Role: "assistant", Content: []transcript.Block{{"type": "tool_use", "id": "id", "name": "Read", "input": map[string]any{"nested": map[string]any{"value": "x", "cache_control": "moving"}}}}},
		{Role: "user", Content: []transcript.Block{{"type": "tool_result", "tool_use_id": "id", "content": []any{map[string]any{"type": "image", "source": map[string]any{"data": "bytes", "cache_control": "moving"}}}}}},
	}
	first := fingerprintMessages(messages)
	messages[0].Content[0]["nested"].(map[string]any)["cache_control"] = "changed"
	messages[0].OutputConfig = []byte(`{"effort":"high"}`)
	messages[1].Content[0]["input"].(map[string]any)["nested"].(map[string]any)["cache_control"] = "changed"
	messages[2].Content[0]["content"].([]any)[0].(map[string]any)["source"].(map[string]any)["cache_control"] = "changed"
	if got := fingerprintMessages(messages); first == "" || got != first {
		t.Fatal("nested cache_control changed the fingerprint")
	}
	messages[2].Content[0]["content"].([]any)[0].(map[string]any)["source"].(map[string]any)["data"] = "changed"
	if fingerprintMessages(messages) == first {
		t.Fatal("changed image data did not change fingerprint")
	}
}

func TestFingerprintSemanticFraming(t *testing.T) {
	first := []transcript.Message{{Role: "assistant", Content: []transcript.Block{{"type": "tool_use", "id": "a", "name": "bc", "input": map[string]any{"a": "b", "nested": map[string]any{"x": "y"}}}}}}
	reordered := []transcript.Message{{Role: "assistant", Content: []transcript.Block{{"type": "tool_use", "id": "a", "name": "bc", "input": map[string]any{"nested": map[string]any{"x": "y"}, "a": "b"}}}}}
	want := fingerprintMessages(first)
	if want == "" || fingerprintMessages(reordered) != want {
		t.Fatal("canonical object order changed fingerprint")
	}
	reordered[0].Content[0]["id"] = "ab"
	reordered[0].Content[0]["name"] = "c"
	if fingerprintMessages(reordered) == want {
		t.Fatal("field boundaries must not collide")
	}
	first[0].Content[0]["input"] = make(chan int)
	if fingerprintMessages(first) != "" {
		t.Fatal("unencodable input must fail closed")
	}
}
