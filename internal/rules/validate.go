package rules

import (
	"fmt"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

// ValidationError describes a structural failure without exposing message content.
type ValidationError struct {
	Code    string
	Message int
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("%s at message %d", e.Code, e.Message)
}

// Validate checks that a transformed request is still a well-formed Messages
// API conversation: it starts and ends with the user, every
// tool_use is answered by a tool_result in the next message, and every
// tool_result answers a tool_use in the previous message. Live mode sends the
// original request whenever this fails.
func Validate(messages []transcript.Message) *ValidationError {
	if len(messages) == 0 {
		return &ValidationError{Code: "empty_conversation"}
	}
	if messages[0].Role != "user" {
		return &ValidationError{Code: "invalid_start_role"}
	}
	if last := len(messages) - 1; messages[last].Role != "user" {
		return &ValidationError{Code: "invalid_end_role", Message: last}
	}
	for i, message := range messages {
		if message.Role != "user" && message.Role != "assistant" {
			return &ValidationError{Code: "invalid_role", Message: i}
		}
		if len(message.Content) == 0 {
			return &ValidationError{Code: "empty_message", Message: i}
		}
	}
	for i, message := range messages {
		uses := map[string]bool{}
		for _, block := range message.Content {
			if kind(block) == "tool_use" {
				uses[stringField(block, "id")] = true
			}
		}
		if len(uses) > 0 {
			if i+1 >= len(messages) {
				return &ValidationError{Code: "missing_tool_result", Message: i}
			}
			answered := map[string]bool{}
			for _, block := range messages[i+1].Content {
				if kind(block) == "tool_result" {
					answered[stringField(block, "tool_use_id")] = true
				}
			}
			for id := range uses {
				if !answered[id] {
					return &ValidationError{Code: "missing_tool_result", Message: i}
				}
			}
		}
		if message.Role == "user" {
			var previous map[string]bool
			for _, block := range message.Content {
				if kind(block) != "tool_result" {
					continue
				}
				if previous == nil {
					previous = map[string]bool{}
					if i > 0 {
						for _, use := range messages[i-1].Content {
							if kind(use) == "tool_use" {
								previous[stringField(use, "id")] = true
							}
						}
					}
				}
				if !previous[stringField(block, "tool_use_id")] {
					return &ValidationError{Code: "orphan_tool_result", Message: i}
				}
			}
		}
	}
	return nil
}
