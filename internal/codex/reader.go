// Package codex reads local rollout journals without modifying them.
package codex

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yuseferi/token-defrag/internal/jsonl"
	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/transcript"
)

const Agent = "codex"

func DefaultHome() string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".codex")
}

func Discover(home string, since *time.Time, project string) ([]transcript.File, error) {
	files, err := transcript.LocalFiles(filepath.Join(home, "sessions"), Agent, "rollout-", since)
	if err != nil {
		return nil, err
	}
	var out []transcript.File
	for _, f := range files {
		h, err := os.Open(f.Path)
		if err != nil {
			continue
		}
		scanner := jsonl.NewReader(h, jsonl.MaxLine)
		var cwd string
		for scanner.Scan() {
			var e struct {
				Type    string `json:"type"`
				Payload struct {
					Cwd string `json:"cwd"`
				} `json:"payload"`
			}
			if json.Unmarshal(scanner.Bytes(), &e) == nil && e.Type == "session_meta" {
				cwd = e.Payload.Cwd
				break
			}
		}
		h.Close()
		if project != "" && !strings.Contains(strings.ToLower(cwd), strings.ToLower(project)) {
			continue
		}
		f.Project = transcript.Hash(cwd)
		out = append(out, f)
	}
	return out, nil
}

type usage struct {
	Input  int64 `json:"input_tokens"`
	Cached int64 `json:"cached_input_tokens"`
	Write  int64 `json:"cache_write_input_tokens"`
	Output int64 `json:"output_tokens"`
}
type payload struct {
	Type        string            `json:"type"`
	Model       string            `json:"model"`
	Role        string            `json:"role"`
	Name        string            `json:"name"`
	CallID      string            `json:"call_id"`
	Arguments   json.RawMessage   `json:"arguments"`
	Input       json.RawMessage   `json:"input"`
	Output      json.RawMessage   `json:"output"`
	Content     json.RawMessage   `json:"content"`
	Replacement []json.RawMessage `json:"replacement_history"`
	Info        *struct {
		Last  *usage `json:"last_token_usage"`
		Total *usage `json:"total_token_usage"`
	} `json:"info"`
}
type item struct {
	Type      string  `json:"type"`
	Timestamp string  `json:"timestamp"`
	Payload   payload `json:"payload"`
}

// Read returns calls and the count of responses for which usable usage is absent.
func Read(file transcript.File) ([]transcript.Call, int, error) {
	calls, missing, _, err := ReadWithStats(file)
	return calls, missing, err
}

// ReadWithStats also returns the number of oversized records skipped.
func ReadWithStats(file transcript.File) ([]transcript.Call, int, int, error) {
	return readWithLimit(file, jsonl.MaxLine)
}

func readWithLimit(file transcript.File, limit int) ([]transcript.Call, int, int, error) {
	h, err := os.Open(file.Path)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("cannot read rollout")
	}
	defer h.Close()
	s := jsonl.NewReader(h, limit)
	var messages, request []transcript.Message
	var calls []transcript.Call
	var model string
	var total *usage
	missing := 0
	responsePending := false
	n := 0
	for s.Scan() {
		n++
		var e item
		if json.Unmarshal(s.Bytes(), &e) != nil {
			continue
		}
		p := e.Payload
		if e.Type == "turn_context" {
			if p.Model != "" {
				model = p.Model
			}
			continue
		}
		if e.Type == "event_msg" && p.Type == "token_count" {
			if p.Info == nil || p.Info.Last == nil {
				continue
			}
			u := *p.Info.Last
			if p.Info.Total != nil && total != nil && *p.Info.Total == *total {
				continue
			}
			if p.Info.Total == nil && !responsePending {
				continue
			}
			if p.Info.Total != nil {
				x := *p.Info.Total
				total = &x
			}
			if u.Input < 0 || u.Cached < 0 || u.Write < 0 || u.Cached > u.Input || u.Write > u.Input-u.Cached || u.Output < 0 || u.Input+u.Output == 0 {
				continue
			}
			ctx := request
			if !responsePending {
				ctx = messages
			}
			if len(ctx) == 0 {
				ctx = []transcript.Message{{Role: "user", Content: []transcript.Block{{"type": "text", "text": ""}}}}
			}
			at, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
			calls = append(calls, transcript.Call{ID: fmt.Sprintf("%s:%d", file.ID, n), Root: file.ID, Model: model, Provider: "codex", At: at, Usage: pricing.Usage{Input: u.Input - u.Cached - u.Write, CacheRead: u.Cached, Cache5m: u.Write, Output: u.Output}, Messages: append([]transcript.Message(nil), ctx...)})
			responsePending = false
			request = nil
			continue
		}
		if e.Type == "compacted" {
			messages = nil
			responsePending = false
			for _, raw := range p.Replacement {
				var v payload
				if json.Unmarshal(raw, &v) == nil {
					// Some older replacement histories omit the message type.
					if v.Type == "" && (v.Role == "user" || v.Role == "assistant") {
						v.Type = "message"
					}
					messages = addPayload(messages, v)
				}
			}
			continue
		}
		if e.Type != "response_item" {
			continue
		}
		if p.Type == "message" && p.Role == "user" && responsePending {
			missing++
			responsePending = false
			request = nil
		}
		if (p.Type == "function_call_output" || p.Type == "custom_tool_call_output") && responsePending {
			missing++
			responsePending = false
			request = nil
		}
		if (p.Role == "assistant" || p.Type == "reasoning" || p.Type == "function_call" || p.Type == "custom_tool_call") && !responsePending {
			request = append([]transcript.Message(nil), messages...)
			responsePending = true
		}
		messages = addPayload(messages, p)
	}
	if responsePending {
		missing++
	}
	if s.Err() != nil {
		return nil, missing, s.Skipped(), fmt.Errorf("cannot read rollout")
	}
	return calls, missing, s.Skipped(), nil
}

func addPayload(messages []transcript.Message, p payload) []transcript.Message {
	switch p.Type {
	case "message":
		if p.Role == "user" || p.Role == "assistant" {
			messages = transcript.AddMessage(messages, p.Role, transcript.TextBlocks(p.Content))
		}
	case "function_call", "custom_tool_call":
		var input any
		raw := p.Arguments
		if p.Type == "custom_tool_call" && len(p.Input) != 0 {
			raw = p.Input
		}
		if json.Unmarshal(raw, &input) != nil {
			input = string(raw)
		}
		if v, ok := input.(string); ok {
			var parsed any
			if json.Unmarshal([]byte(v), &parsed) == nil {
				input = parsed
			}
		}
		messages = transcript.AddMessage(messages, "assistant", []transcript.Block{{"type": "tool_use", "id": p.CallID, "name": p.Name, "input": input}})
	case "function_call_output", "custom_tool_call_output":
		var output any
		_ = json.Unmarshal(p.Output, &output)
		messages = transcript.AddMessage(messages, "user", []transcript.Block{{"type": "tool_result", "tool_use_id": p.CallID, "content": output}})
	}
	return messages
}
