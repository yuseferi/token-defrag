package eval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

// MockAPI is an offline stand-in for the Anthropic Messages API. It plays a
// task's scripted turns and reports usage the way prompt caching would: the
// longest byte prefix shared with the conversation's previous request is a
// cache read, the rest is a cache write. A shorter, stable request therefore
// really is cheaper, so the whole pipeline can be checked without a model.
type MockAPI struct {
	URL      string
	server   *http.Server
	mu       sync.Mutex
	script   []MockTurn
	prompts  []string
	previous map[string][]byte
	serial   atomic.Int64
}

// MockModel is the model ID the mock reports; it is priced like Sonnet 5.5.
const MockModel = "claude-sonnet-5-5"

// StartMockAPI listens on a random loopback port.
func StartMockAPI() (*MockAPI, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	mock := &MockAPI{URL: "http://" + listener.Addr().String(), previous: map[string][]byte{}}
	mock.server = &http.Server{Handler: http.HandlerFunc(mock.serve)}
	go func() { _ = mock.server.Serve(listener) }()
	return mock, nil
}

// Close stops the server.
func (m *MockAPI) Close() error { return m.server.Close() }

// Use sets the task for the next run and forgets cached prefixes.
func (m *MockAPI) Use(task Task) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.script = task.Mock
	m.prompts = task.Prompts
	m.previous = map[string][]byte{}
}

type mockRequest struct {
	System   json.RawMessage   `json:"system"`
	Tools    json.RawMessage   `json:"tools"`
	Messages []json.RawMessage `json:"messages"`
}

type mockMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func (m *MockAPI) serve(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/v1/messages") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var request mockRequest
	if json.Unmarshal(body, &request) != nil || len(request.Messages) == 0 {
		http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"bad request"}}`, http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	prompt, step := position(request.Messages, m.prompts)
	script := m.script
	key := conversationKey(request.Messages[0])
	encoded, _ := json.Marshal(request.Messages)
	prefix := string(request.System) + string(request.Tools)
	current := []byte(prefix + string(encoded))
	cached := commonPrefix(m.previous[key], current)
	m.previous[key] = current
	m.mu.Unlock()

	var content []map[string]any
	stop := "end_turn"
	if prompt >= 0 && prompt < len(script) && step < len(script[prompt].Bash) {
		content = []map[string]any{
			{"type": "text", "text": fmt.Sprintf("Running step %d.", step+1)},
			{"type": "tool_use", "id": fmt.Sprintf("toolu_mock_%d", m.serial.Add(1)), "name": "Bash", "input": map[string]any{"command": script[prompt].Bash[step]}},
		}
		stop = "tool_use"
	} else {
		reply := "Done."
		if prompt >= 0 && prompt < len(script) && script[prompt].Reply != "" {
			reply = script[prompt].Reply
		}
		content = []map[string]any{{"type": "text", "text": reply}}
	}
	total := int64((len(current) + 3) / 4)
	read := int64(cached / 4)
	output, _ := json.Marshal(content)
	response := map[string]any{
		"id": fmt.Sprintf("msg_mock_%d", m.serial.Add(1)), "type": "message", "role": "assistant", "model": MockModel,
		"content": content, "stop_reason": stop,
		"usage": map[string]any{
			"input_tokens": 3, "output_tokens": int64(len(output)/4) + 20,
			"cache_read_input_tokens": read, "cache_creation_input_tokens": max(total-read-3, 0),
			"cache_creation": map[string]any{"ephemeral_5m_input_tokens": max(total-read-3, 0), "ephemeral_1h_input_tokens": 0},
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

// position finds the latest task prompt in the request by its text, so a
// condensed history still maps to the right scripted turn, and counts the
// tool steps that ran since it.
func position(messages []json.RawMessage, prompts []string) (prompt, step int) {
	prompt = -1
	index := map[string]int{}
	for i, text := range prompts {
		index[strings.TrimSpace(text)] = i
	}
	for _, raw := range messages {
		var message mockMessage
		if json.Unmarshal(raw, &message) != nil || message.Role != "user" {
			continue
		}
		var texts []string
		results := 0
		var text string
		if json.Unmarshal(message.Content, &text) == nil {
			texts = append(texts, text)
		} else {
			var blocks []map[string]any
			_ = json.Unmarshal(message.Content, &blocks)
			for _, block := range blocks {
				switch block["type"] {
				case "tool_result":
					results++
				case "text":
					if value, _ := block["text"].(string); value != "" {
						texts = append(texts, value)
					}
				}
			}
		}
		matched := false
		for _, candidate := range texts {
			if i, ok := index[strings.TrimSpace(candidate)]; ok {
				prompt, step, matched = i, 0, true
			}
		}
		if !matched {
			step += results
		}
	}
	return prompt, step
}

func conversationKey(first json.RawMessage) string {
	sum := sha256.Sum256(first)
	return hex.EncodeToString(sum[:8])
}

func commonPrefix(a, b []byte) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}
