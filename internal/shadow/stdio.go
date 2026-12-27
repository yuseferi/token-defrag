package shadow

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"time"

	"github.com/yuseferi/token-defrag/internal/opencode"
	"github.com/yuseferi/token-defrag/internal/rules"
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
	Applied  bool                   `json:"applied,omitempty"`
}

type stdioResponse struct {
	ID       int64                  `json:"id"`
	OK       bool                   `json:"ok"`
	Mode     string                 `json:"mode,omitempty"`
	Saved    int64                  `json:"approx_tokens_saved,omitempty"`
	Rules    map[string]int64       `json:"rules,omitempty"`
	NewPrune bool                   `json:"new_prune,omitempty"`
	Error    string                 `json:"error,omitempty"`
	Edits    []rules.AppliedRewrite `json:"edits,omitempty"`
}

// maxStdioLine bounds one request; larger contexts are skipped, not failed.
var maxStdioLine = 128 << 20

// ServeStdio answers the OpenCode plugin's JSON-lines requests until input
// closes. At most one live plan awaits acknowledgement. A new request or EOF
// abandons an unacknowledged plan so it can never become a frozen replay.
func (e *Engine) ServeStdio(in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 1<<20)
	encoder := json.NewEncoder(out)
	var offered *Pending
	var offerID int64
	finish := func(applied bool) {
		if offered == nil {
			return
		}
		if !applied {
			offered.Abandon()
		}
		offered.Complete(nil, time.Now())
		offered = nil
	}
	defer finish(false)
	for {
		line, tooLong, err := readLine(reader, maxStdioLine)
		if tooLong {
			// An oversized context is skipped, not fatal: measuring continues.
			_ = encoder.Encode(stdioResponse{Error: "request_too_large"})
		} else if len(line) > 0 {
			var request stdioRequest
			if json.Unmarshal(line, &request) != nil {
				_ = encoder.Encode(stdioResponse{Error: "bad_request"})
			} else if request.Op == "applied" {
				if request.ID == offerID {
					finish(request.Applied)
				}
			} else {
				finish(false)
				offered = e.serveRequest(request, encoder)
				offerID = request.ID
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// readLine reads one newline-terminated line, discarding it when it exceeds
// limit bytes.
func readLine(reader *bufio.Reader, limit int) ([]byte, bool, error) {
	var line []byte
	tooLong := false
	for {
		chunk, err := reader.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > limit {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return bytes.TrimSpace(line), tooLong, err
	}
}

// setThread records the pseudonym of OpenCode's session ID for the usage join.
func (p *Pending) setThread(session string) {
	if p != nil && session != "" {
		p.record.Thread = opencode.SessionKey(session)
	}
}

func (e *Engine) serveRequest(request stdioRequest, encoder *json.Encoder) *Pending {
	switch request.Op {
	case "ping":
		_ = encoder.Encode(stdioResponse{ID: request.ID, OK: true, Mode: OpenCodeMode()})
	case "context":
		if ReadMode() == ModeOff {
			_ = encoder.Encode(stdioResponse{ID: request.ID, OK: true, Mode: ModeOff})
			return nil
		}
		messages := opencode.FromHook(request.Messages)
		pending := e.Plan(opencode.Agent, request.Session, request.Model.ID, messages, true)
		pending.setThread(request.Session)
		pending.Complete(nil, time.Now())
		_ = encoder.Encode(stdioResponse{ID: request.ID, OK: pending.record.Error == "", Mode: ModeShadow,
			Saved: pending.record.Saved, Rules: pending.record.Rules, NewPrune: pending.record.NewPrune, Error: pending.record.Error})
	case "live_context":
		mode := OpenCodeMode()
		if mode != ModeLive || !e.live || request.Session == "" {
			_ = encoder.Encode(stdioResponse{ID: request.ID, OK: true, Mode: mode})
			return nil
		}
		hint := request.Model.ProviderID + "/" + request.Model.ID + ":" + request.Session
		fresh := len(request.Messages) > 0 && request.Messages[len(request.Messages)-1].Role == "tool"
		pending := e.PlanRequest(PlanRequest{Agent: opencode.Agent, Hint: hint, Model: request.Model.ID,
			Messages: opencode.FromLiveHook(request.Messages), Live: true, FreshOnly: true, ReplayOnly: !fresh})
		pending.setThread(request.Session)
		if _, ok := pending.Rewritten(); ok && len(pending.plan.Applied) > 0 {
			if encoder.Encode(stdioResponse{ID: request.ID, OK: true, Mode: ModeLive, Edits: pending.plan.Applied}) == nil {
				return pending
			}
		} else {
			_ = encoder.Encode(stdioResponse{ID: request.ID, OK: pending.record.Error == "", Mode: ModeLive, Error: pending.record.Error})
		}
		pending.Abandon()
		pending.Complete(nil, time.Now())
	case "pi_context", "pi_live_context":
		return e.servePiRequest(request, encoder)
	default:
		_ = encoder.Encode(stdioResponse{ID: request.ID, Error: "unknown_op"})
	}
	return nil
}
