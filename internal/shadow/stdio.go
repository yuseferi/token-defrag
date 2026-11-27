package shadow

import (
	"bufio"
	"encoding/json"
	"io"
	"time"

	"github.com/yuseferi/token-defrag/internal/opencode"
)

// stdioRequest is one line from the OpenCode plugin.
type stdioRequest struct {
	ID      int64  `json:"id"`
	Op      string `json:"op"`
	Session string `json:"session"`
	Model   struct {
		ProviderID string `json:"providerID"`
		ID         string `json:"id"`
	} `json:"model"`
	Messages []opencode.HookMessage `json:"messages"`
}

type stdioResponse struct {
	ID       int64            `json:"id"`
	OK       bool             `json:"ok"`
	Mode     string           `json:"mode,omitempty"`
	Saved    int64            `json:"approx_tokens_saved,omitempty"`
	Rules    map[string]int64 `json:"rules,omitempty"`
	NewPrune bool             `json:"new_prune,omitempty"`
	Error    string           `json:"error,omitempty"`
}

// maxStdioLine bounds one request; larger contexts are skipped, not failed.
const maxStdioLine = 128 << 20

// ServeStdio answers the OpenCode plugin's JSON-lines requests until input
// closes. Each context request is planned in shadow and recorded; the plugin
// never waits for the answer before sending its model request.
func (e *Engine) ServeStdio(in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 1<<20), maxStdioLine)
	encoder := json.NewEncoder(out)
	for scanner.Scan() {
		var request stdioRequest
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			_ = encoder.Encode(stdioResponse{Error: "bad_request"})
			continue
		}
		switch request.Op {
		case "ping":
			_ = encoder.Encode(stdioResponse{ID: request.ID, OK: true, Mode: ReadMode()})
		case "context":
			if ReadMode() == ModeOff {
				_ = encoder.Encode(stdioResponse{ID: request.ID, OK: true, Mode: ModeOff})
				continue
			}
			messages := opencode.FromHook(request.Messages)
			pending := e.Plan(opencode.Agent, request.Session, request.Model.ID, messages, true)
			pending.Complete(nil, time.Now())
			_ = encoder.Encode(stdioResponse{ID: request.ID, OK: pending.record.Error == "", Mode: ModeShadow,
				Saved: pending.record.Saved, Rules: pending.record.Rules, NewPrune: pending.record.NewPrune, Error: pending.record.Error})
		default:
			_ = encoder.Encode(stdioResponse{ID: request.ID, Error: "unknown_op"})
		}
	}
	return scanner.Err()
}
