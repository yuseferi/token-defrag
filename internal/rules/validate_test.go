package rules

import (
	"testing"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func TestValidateAcceptsPrunedConversation(t *testing.T) {
	messages := longSyntheticConversation(false)
	session := &Session{FloorTokens: 10000}
	plan := ApplyRequest(session, Request{Messages: messages, ContextTokens: 260000}, DefaultConfig())
	if !plan.NewPrune {
		t.Fatal("expected a prune")
	}
	if err := Validate(plan.Messages); err != nil {
		t.Fatalf("pruned conversation invalid: %v", err)
	}
	if err := Validate(messages); err != nil {
		t.Fatalf("original invalid: %v", err)
	}
}

func TestValidateRejectsBrokenShapes(t *testing.T) {
	use := callMessage("t1", "Read", "a.go")
	for code, messages := range map[string][]transcript.Message{
		"empty_conversation":  nil,
		"invalid_start_role":  {textMessage("assistant", "x"), textMessage("user", "y")},
		"invalid_end_role":    {textMessage("user", "x"), textMessage("assistant", "y")},
		"invalid_role":        {textMessage("user", "x"), textMessage("system", "y"), textMessage("user", "z")},
		"empty_message":       {textMessage("user", "x"), {Role: "assistant"}, textMessage("user", "y")},
		"missing_tool_result": {textMessage("user", "x"), use, textMessage("user", "no result")},
		"orphan_tool_result":  {textMessage("user", "x"), textMessage("assistant", "y"), resultMessage("t9", "z")},
	} {
		if err := Validate(messages); err == nil || err.Code != code {
			t.Errorf("wanted %s, got %v", code, err)
		}
	}
}
