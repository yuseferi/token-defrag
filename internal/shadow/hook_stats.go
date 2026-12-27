package shadow

import (
	"bufio"
	"encoding/json"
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
	Version int       `json:"v"`
	Time    time.Time `json:"t"`
	Live    bool      `json:"live"`
	Before  int64     `json:"estimated_before"`
	After   int64     `json:"estimated_after"`
	Failed  bool      `json:"failed,omitempty"`
	Micros  int64     `json:"duration_us"`
}

type HookCounts struct {
	Before  int64 `json:"estimated_before"`
	Outputs int   `json:"outputs"`
	Shorter int   `json:"shorter"`
	Tokens  int64 `json:"estimated_token_reduction"`
	Failed  int   `json:"failed"`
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

func readHooks(dir string, since time.Time, visit func(HookEvent)) error {
	f, err := os.Open(filepath.Join(dir, hookLedger))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var event HookEvent
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Version != 1 || event.Time.IsZero() ||
			event.Time.Before(since) || event.Before < event.After || event.After < 0 || event.Micros < 0 {
			continue
		}
		visit(event)
	}
	return scanner.Err()
}
