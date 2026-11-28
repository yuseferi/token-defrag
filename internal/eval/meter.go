package eval

import (
	"encoding/json"
	"sync"

	"github.com/yuseferi/token-defrag/internal/pricing"
)

// CacheMeter prices requests to a backend that reports no prompt-cache usage,
// such as a local model, as if they were sent to a caching provider: the
// longest prefix shared with the conversation's previous request (tools,
// system, then messages, in the provider's prompt order) is a cache read,
// the rest a cache write. Token totals come from the backend when it reports
// them. Both variants are priced the same way, so the comparison is fair; the
// absolute dollars are a simulation.
type CacheMeter struct {
	Prices *pricing.Table
	Model  string

	mu       sync.Mutex
	previous map[string][]byte
	run      Run
}

// Record is the proxy's meter callback.
func (m *CacheMeter) Record(sent []byte, usage *pricing.Usage) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(sent, &fields) != nil {
		return
	}
	var messages []json.RawMessage
	if json.Unmarshal(fields["messages"], &messages) != nil || len(messages) == 0 {
		return
	}
	prompt := append(append(append([]byte{}, fields["tools"]...), fields["system"]...), fields["messages"]...)
	key := conversationKey(messages[0])
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.previous == nil {
		m.previous = map[string][]byte{}
	}
	shared := commonPrefix(m.previous[key], prompt)
	m.previous[key] = prompt
	total := int64(len(prompt) / 4)
	var output int64
	if usage != nil {
		if reported := usage.PromptTokens(); reported > 0 {
			total = reported
		}
		output = usage.Output
	}
	read := total * int64(shared) / int64(max(len(prompt), 1))
	simulated := pricing.Usage{Input: 0, Cache5m: total - read, CacheRead: read, Output: output}
	cost, _ := m.Prices.Price(m.Model, simulated)
	m.run.Requests++
	m.run.CostUSD += cost.Total()
	m.run.Prompt += total
	m.run.CacheRead += read
	m.run.Output += output
}

func (m *CacheMeter) totals() Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.run
}
