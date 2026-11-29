package opencode

import (
	"encoding/json"
	"strings"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

// HookMessage is one message of OpenCode's provider-neutral request, as a
// plugin's `context` hook receives it.
type HookMessage struct {
	Role    string     `json:"role"`
	Content []HookPart `json:"content"`
}

// HookPart is one content part. Only the fields the rules read are kept.
type HookPart struct {
	Type      string      `json:"type"`
	Text      string      `json:"text"`
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Input     any         `json:"input"`
	Result    *hookResult `json:"result"`
	Encrypted string      `json:"encrypted"`
}

type hookResult struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// FromHook converts a context-hook request into the Messages-API shape the
// rules use. Tool messages become user tool_result turns and in-conversation
// system messages become reminders, which never count as prompts.
func FromHook(messages []HookMessage) []transcript.Message {
	return fromHook(messages, false)
}

// FromLiveHook limits rewrites to plain text results; all other result types
// still participate in tool pairing but remain opaque to the rules.
func FromLiveHook(messages []HookMessage) []transcript.Message {
	return fromHook(messages, true)
}

func fromHook(messages []HookMessage, live bool) []transcript.Message {
	var out []transcript.Message
	appendTo := func(role string, blocks ...transcript.Block) {
		if len(blocks) == 0 {
			return
		}
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Content = append(out[n-1].Content, blocks...)
			return
		}
		out = append(out, transcript.Message{Role: role, Content: blocks})
	}
	for _, message := range messages {
		var blocks []transcript.Block
		for _, part := range message.Content {
			switch part.Type {
			case "text":
				text := part.Text
				if message.Role == "system" {
					text = "<system-reminder>" + text + "</system-reminder>"
				}
				if text != "" {
					blocks = append(blocks, transcript.Block{"type": "text", "text": text})
				}
			case "media":
				blocks = append(blocks, transcript.Block{"type": "image"})
			case "reasoning":
				blocks = append(blocks, transcript.Block{"type": "thinking", "thinking": part.Text, "signature": part.Encrypted})
			case "tool-call":
				input := part.Input
				if input == nil {
					input = map[string]any{}
				}
				blocks = append(blocks, transcript.Block{"type": "tool_use", "id": part.ID, "name": part.Name, "input": input})
			case "tool-result":
				block := hookResultBlock(part)
				if live && (message.Role != "tool" || part.Result == nil || part.Result.Type != "text") {
					block["content"] = []any{map[string]any{"type": "image"}}
				}
				blocks = append(blocks, block)
			}
		}
		switch message.Role {
		case "assistant":
			appendTo("assistant", blocks...)
		default:
			appendTo("user", blocks...)
		}
	}
	return out
}

func hookResultBlock(part HookPart) transcript.Block {
	block := transcript.Block{"type": "tool_result", "tool_use_id": part.ID, "content": ""}
	if part.Result == nil {
		return block
	}
	switch part.Result.Type {
	case "text", "error":
		var text string
		if json.Unmarshal(part.Result.Value, &text) != nil {
			text = string(part.Result.Value)
		}
		block["content"] = text
	case "json":
		block["content"] = string(part.Result.Value)
	case "content":
		var items []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		_ = json.Unmarshal(part.Result.Value, &items)
		var texts []string
		for _, item := range items {
			if item.Type == "text" {
				texts = append(texts, item.Text)
			}
		}
		block["content"] = strings.Join(texts, "\n")
	}
	if part.Result.Type == "error" {
		block["is_error"] = true
	}
	return block
}
