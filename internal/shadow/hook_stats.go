package shadow

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Keep hook observations outside the request ledger: earlier CLI versions
// count every line of that ledger as a provider request.
const hookLedger = "claude-hook.jsonl"

// HookEvent deliberately cannot carry user strings. After is the candidate
// size in shadow mode and the returned size in live mode.
type HookEvent struct {
	NativeFallback bool      `json:"native_fallback,omitempty"`
	Version        int       `json:"v"`
	Time           time.Time `json:"t"`
	Live           bool      `json:"live"`
	Before         int64     `json:"estimated_before"`
	After          int64     `json:"estimated_after"`
	Failed         bool      `json:"failed,omitempty"`
	Micros         int64     `json:"duration_us"`
}

type HookCounts struct {
	NativeFallbacks int   `json:"native_fallbacks,omitempty"`
	Before          int64 `json:"estimated_before"`
	Outputs         int   `json:"outputs"`
	Shorter         int   `json:"shorter"`
	Tokens          int64 `json:"estimated_token_reduction"`
	Failed          int   `json:"failed"`
}

type HookStats struct {
	Live   HookCounts `json:"live"`
	Shadow HookCounts `json:"shadow"`
}

func (s *HookStats) add(e HookEvent) {
	c := &s.Shadow
	if e.Live {
		c = &s.Live
	}
	c.Outputs++
	if e.NativeFallback {
		c.NativeFallbacks++
	}
	c.Before += e.Before
	if e.Failed {
		c.Failed++
	} else if e.Before > e.After {
		c.Shorter++
		c.Tokens += e.Before - e.After
	}
}

// RecordHook is best effort. A single append keeps concurrent local hook
// processes from interleaving the bytes of their JSON records.
func RecordHook(home string, event HookEvent) {
	event.Version = 1
	data, err := json.Marshal(event)
	dir := filepath.Join(home, "stats")
	if err != nil || os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, hookLedger), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
	_ = f.Close()
}

// Require both counts. Treating an absent after count as zero reports the
// entire result as a saving. Keep CLI and dashboard validation identical.
func decodeHook(data []byte) (HookEvent, bool) {
	event := HookEvent{Before: -1, After: -1}
	if json.Unmarshal(data, &event) != nil || event.Version != 1 || event.Time.IsZero() || event.Before < event.After || event.After < 0 || event.Micros < 0 {
		return HookEvent{}, false
	}
	return event, true
}

func readHooks(dir string, since time.Time, visit func(HookEvent)) error {
	f, err := os.Open(filepath.Join(dir, hookLedger))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	for {
		line, tooLong, err := readLine(reader, 64<<10)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if tooLong {
			continue
		}
		if event, ok := decodeHook(line); ok && !event.Time.Before(since) {
			visit(event)
		}
	}
}
