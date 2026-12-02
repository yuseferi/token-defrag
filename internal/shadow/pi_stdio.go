package shadow

import (
	"encoding/json"
	"os"
	"time"

	"github.com/yuseferi/token-defrag/internal/opencode"
	"github.com/yuseferi/token-defrag/internal/rules"
)

// servePiRequest uses the shared hook wire format, but keeps Pi's identity,
// policy, and conversation state separate from OpenCode's. Pi's context hook
// cannot reliably identify a provider attempt or its retries, so usage is not
// attributed; the ledger contains bounded, approximate rule counts only.
func (e *Engine) servePiRequest(request stdioRequest, encoder *json.Encoder) *Pending {
	mode := ReadMode()
	if mode == ModeOff {
		_ = encoder.Encode(stdioResponse{ID: request.ID, OK: true, Mode: ModeOff})
		return nil
	}
	live := request.Op == "pi_live_context" && os.Getenv("TOKENDEFRAG_PI_MODE") == ModeLive && e.live
	if request.Op == "pi_live_context" && !live {
		_ = encoder.Encode(stdioResponse{ID: request.ID, OK: true, Mode: ModeShadow})
		return nil
	}
	if request.Session == "" {
		_ = encoder.Encode(stdioResponse{ID: request.ID, Error: "missing_session"})
		return nil
	}
	messages := opencode.FromLiveHook(request.Messages)
	if live && rules.Validate(messages) != nil {
		_ = encoder.Encode(stdioResponse{ID: request.ID, OK: false, Mode: ModeLive, Error: "invalid_original"})
		return nil
	}
	fresh := len(request.Messages) > 0 && request.Messages[len(request.Messages)-1].Role == "tool"
	pending := e.PlanRequest(PlanRequest{Agent: "pi", Hint: request.Model.ProviderID + "/" + request.Model.ID + ":" + request.Session,
		Model: request.Model.ID, Messages: messages, Approximate: true, Live: live, FreshOnly: true, ReplayOnly: !fresh})
	if !live {
		pending.Complete(nil, time.Now())
		_ = encoder.Encode(stdioResponse{ID: request.ID, OK: pending.record.Error == "", Mode: ModeShadow,
			Saved: pending.record.Saved, Rules: pending.record.Rules, Error: pending.record.Error})
		return nil
	}
	if _, ok := pending.Rewritten(); ok && len(pending.plan.Applied) > 0 {
		if encoder.Encode(stdioResponse{ID: request.ID, OK: true, Mode: ModeLive, Edits: pending.plan.Applied}) == nil {
			return pending
		}
	} else {
		_ = encoder.Encode(stdioResponse{ID: request.ID, OK: pending.record.Error == "", Mode: ModeLive, Error: pending.record.Error})
	}
	pending.Abandon()
	pending.Complete(nil, time.Now())
	return nil
}
