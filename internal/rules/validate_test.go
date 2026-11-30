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
		"invalid_role":        {textMessage("user", "x"), textMessage("tool", "y"), textMessage("user", "z")},
		"empty_message":       {textMessage("user", "x"), {Role: "assistant"}, textMessage("user", "y")},
		"missing_tool_result": {textMessage("user", "x"), use, textMessage("user", "no result")},
		"orphan_tool_result":  {textMessage("user", "x"), textMessage("assistant", "y"), resultMessage("t9", "z")},
	} {
		if err := Validate(messages); err == nil || err.Code != code {
			t.Errorf("wanted %s, got %v", code, err)
		}
	}
}

func TestValidateSystemMessagePlacement(t *testing.T) {
	user := textMessage("user", "Run the build")
	assistant := textMessage("assistant", "Build finished")
	note := textMessage("system", "Keep the build status visible")
	effort := transcript.Message{Role: "system", OutputConfig: []byte(`{"effort":"low"}`)}
	call := callMessage("t1", "Bash", "build")
	result := resultMessage("t1", "done")
	for _, messages := range [][]transcript.Message{
		{user, note}, {user, note, effort, call, result, note}, {user, assistant, effort, user},
		{user, {Role: "assistant", Content: []transcript.Block{{"type": "web_search_tool_result"}}}, note},
	} {
		if err := Validate(messages); err != nil {
			t.Errorf("rejected a supported system section: %v", err)
		}
	}
	for _, messages := range [][]transcript.Message{
		{user, note, user}, {user, call, note, result}, {user, assistant, effort, note},
	} {
		if err := Validate(messages); err == nil || err.Code != "invalid_system_placement" {
			t.Errorf("expected invalid_system_placement, got %v", err)
		}
	}
	if err := Validate([]transcript.Message{user, call, effort, result}); err == nil || err.Code != "missing_tool_result" {
		t.Errorf("effort-only message must not interrupt a tool pair: %v", err)
	}
}
