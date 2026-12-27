package shadow

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/yuseferi/token-defrag/internal/rules"
)

// Saved conversation state lives in home/state, one owner-only file per
// conversation. It holds rewritten text and summaries (content), which is why
// it is private, expires, and is removed by purge.
const (
	stateDir      = "state"
	saveInterval  = 30 * time.Second
	savedVersion  = 1
	maxStateBytes = 64 << 20
)

type savedConversation struct {
	Version      int             `json:"v"`
	Session      json.RawMessage `json:"session"`
	Level        int             `json:"level"`
	LastOriginal int64           `json:"last_original"`
	LastModel    string          `json:"last_model,omitempty"`
}

func (e *Engine) statePath(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(e.home, stateDir, hex.EncodeToString(sum[:16])+".json")
}

// load restores a conversation's frozen state, ignoring anything unreadable:
// a conversation that cannot be restored simply starts fresh.
func (e *Engine) load(conv *conversation) {
	if !e.persist {
		return
	}
	data, err := os.ReadFile(e.statePath(conv.key))
	if err != nil || len(data) > maxStateBytes {
		return
	}
	var saved savedConversation
	if json.Unmarshal(data, &saved) != nil || saved.Version != savedVersion {
		return
	}
	session, err := rules.RestoreSession(saved.Session)
	if err != nil {
		return
	}
	conv.state, conv.level, conv.lastOriginal = session, saved.Level, saved.LastOriginal
	conv.lastModel = saved.LastModel
	conv.savedSeq = uint64(len(session.Rewrites)) + uint64(len(session.Prunes))
	conv.savedAt = time.Now()
}

// saveLocked writes the conversation's state when it changed, or at most
// every saveInterval otherwise. The caller holds conv.mu.
func (e *Engine) saveLocked(conv *conversation, force bool) {
	if !e.persist || !conv.live || conv.state == nil {
		return
	}
	marker := uint64(len(conv.state.Rewrites)) + uint64(len(conv.state.Prunes))
	if !force && marker == conv.savedSeq && time.Since(conv.savedAt) < saveInterval {
		return
	}
	snapshot, err := conv.state.Snapshot()
	if err != nil {
		return
	}
	data, err := json.Marshal(savedConversation{Version: savedVersion, Session: snapshot, Level: conv.level, LastOriginal: conv.lastOriginal, LastModel: conv.lastModel})
	if err != nil || len(data) > maxStateBytes {
		return
	}
	if err := os.MkdirAll(filepath.Dir(e.statePath(conv.key)), 0o700); err != nil {
		return
	}
	if writeFileAtomic(e.statePath(conv.key), data) == nil {
		conv.savedSeq, conv.savedAt = marker, time.Now()
	}
}

// Save writes every conversation's state, for a clean shutdown.
func (e *Engine) Save() {
	e.mu.Lock()
	conversations := make([]*conversation, 0, len(e.sessions))
	for _, conv := range e.sessions {
		conversations = append(conversations, conv)
	}
	e.mu.Unlock()
	for _, conv := range conversations {
		conv.mu.Lock()
		e.saveLocked(conv, true)
		conv.mu.Unlock()
	}
}

// writeFileAtomic writes next to the target and renames, so a crash never
// leaves a half-written file that a later run would read.
func writeFileAtomic(path string, data []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	if err := os.Chmod(name, 0o600); err != nil {
		temporary.Close()
		os.Remove(name)
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		os.Remove(name)
		return err
	}
	if err := temporary.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// Retain deletes saved state and stored originals not touched for maxAge, and
// returns how many files it removed. Prompt caches expire within an hour, so
// old state can no longer keep anything warm.
func Retain(home string, maxAge time.Duration) int {
	removed := 0
	cutoff := time.Now().Add(-maxAge)
	for _, dir := range []string{stateDir, "condensed", "history"} {
		_ = filepath.WalkDir(filepath.Join(home, dir), func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil
			}
			if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
				if os.Remove(path) == nil {
					removed++
				}
			}
			return nil
		})
	}
	return removed
}
