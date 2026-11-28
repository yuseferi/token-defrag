package rules

import (
	"fmt"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

// Validate checks that a transformed request is still a well-formed Messages
// API conversation: it starts and ends with the user, every
// tool_use is answered by a tool_result in the next message, and every
// tool_result answers a tool_use in the previous message. Live mode sends the
// original request whenever this fails.
func Validate(messages []transcript.Message) error {
	if len(messages) == 0 || messages[0].Role != "user" || messages[len(messages)-1].Role != "user" {
		return fmt.Errorf("conversation must start and end with a user message")
	}
	for i, message := range messages {
		if message.Role != "user" && message.Role != "assistant" {
			return fmt.Errorf("message %d has role %q", i, message.Role)
		}
		if len(message.Content) == 0 {
			return fmt.Errorf("message %d is empty", i)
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
				return fmt.Errorf("tool_use in message %d has no result", i)
			}
			answered := map[string]bool{}
			for _, block := range messages[i+1].Content {
				if kind(block) == "tool_result" {
					answered[stringField(block, "tool_use_id")] = true
				}
			}
			for id := range uses {
				if !answered[id] {
					return fmt.Errorf("tool_use %d has no result in the next message", i)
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
					return fmt.Errorf("tool_result in message %d answers no tool_use", i)
				}
			}
		}
	}
	return nil
}
