package rules

import (
	"testing"
	"time"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func TestReferencesFindPathsAndDistinctiveIdentifiers(t *testing.T) {
	got := map[string]bool{}
	references(`open internal/rules/rules.go and call parse_config, then fooBarBaz; ignore https://x.io/a plain words`, got)
	for _, want := range []string{"internal/rules/rules.go", "parse_config", "fooBarBaz"} {
		if !got[want] {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
	for _, unwanted := range []string{"plain", "words", "https://x.io/a"} {
		if got[unwanted] {
			t.Fatalf("unexpected %q", unwanted)
		}
	}
}

func TestRecallCountsLaterReferencesToDroppedContent(t *testing.T) {
	messages := longSyntheticConversation(false)
	// The dropped span mentions two names; only one survives in the kept turns.
	messages[2].Content[0]["content"] = "found pkg/lost/only_here.go and kept_symbol_name"
	messages = append(messages[:len(messages)-1],
		textMessage("assistant", "noting kept_symbol_name again"), textMessage("user", "Document the final result"))
	session := &Session{FloorTokens: 10000}
	cfg := DefaultConfig()
	first := ApplyRequest(session, Request{Messages: messages, ContextTokens: 260000, CacheTTL: time.Hour, ReadMultiplier: .05, WriteMultiplier: 2}, cfg)
	if !first.NewPrune {
		t.Fatal("expected a prune")
	}
	later := append(cloneMessages(messages),
		transcript.Message{Role: "assistant", Content: []transcript.Block{{"type": "tool_use", "id": "late", "name": "Read", "input": map[string]any{"file_path": "pkg/lost/only_here.go"}}}},
		resultMessage("late", "body"),
		textMessage("assistant", "and kept_symbol_name is fine"),
		textMessage("user", "next"))
	ApplyRequest(session, Request{Messages: later, ContextTokens: 120000, CacheTTL: time.Hour}, cfg)
	hits, misses := session.Recall()
	if misses != 1 || hits != 1 {
		t.Fatalf("hits=%d misses=%d, want 1 and 1", hits, misses)
	}
	// Already-scanned messages are not counted twice.
	ApplyRequest(session, Request{Messages: later, ContextTokens: 120000, CacheTTL: time.Hour}, cfg)
	if h, m := session.Recall(); h != hits || m != misses {
		t.Fatal("recall double-counted a replayed request")
	}
}
