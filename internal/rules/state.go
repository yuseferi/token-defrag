package rules

import (
	"encoding/json"
	"fmt"
	"time"
)

// stateVersion changes when the saved form stops being readable.
const stateVersion = 1

type savedSession struct {
	Version        int                `json:"v"`
	Rewrites       map[string]rewrite `json:"rewrites,omitempty"`
	Prunes         []prune            `json:"prunes,omitempty"`
	FloorTokens    int64              `json:"floor_tokens"`
	PreviousPrompt int64              `json:"previous_prompt"`
	LastRequest    time.Time          `json:"last_request"`
	NextSeq        uint64             `json:"next_seq"`
}

// Snapshot serializes the frozen rewrites and summaries, so a restart keeps
// replaying the same bytes and the provider's prompt cache stays valid.
func (s *Session) Snapshot() ([]byte, error) {
	return json.Marshal(savedSession{Version: stateVersion, Rewrites: s.Rewrites, Prunes: s.Prunes, FloorTokens: s.FloorTokens,
		PreviousPrompt: s.PreviousPrompt, LastRequest: s.LastRequest, NextSeq: s.nextSeq})
}

// RestoreSession reads a Snapshot. Unknown versions are an error: replaying
// rewrites that were saved differently could change the conversation.
func RestoreSession(data []byte) (*Session, error) {
	var saved savedSession
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, err
	}
	if saved.Version != stateVersion {
		return nil, fmt.Errorf("unsupported saved state version %d", saved.Version)
	}
	if saved.Rewrites == nil {
		saved.Rewrites = map[string]rewrite{}
	}
	return &Session{Rewrites: saved.Rewrites, Prunes: saved.Prunes, FloorTokens: saved.FloorTokens,
		PreviousPrompt: saved.PreviousPrompt, LastRequest: saved.LastRequest, nextSeq: saved.NextSeq}, nil
}

// Mark remembers which rewrites and summaries exist, so a plan that the
// provider rejected can be undone without touching earlier, accepted ones.
type Mark struct {
	seq    uint64
	prunes []prune
}

// Mark captures the current frozen state.
func (s *Session) Mark() Mark {
	return Mark{seq: s.nextSeq, prunes: append([]prune(nil), s.Prunes...)}
}

// Rollback forgets what a plan created: the listed rewrites, made since the
// mark, and any summary added since it. Rewrites made by concurrent requests
// in the same conversation are left alone.
func (s *Session) Rollback(mark Mark, created []string) {
	for _, id := range created {
		if stored, ok := s.Rewrites[id]; ok && stored.Seq > mark.seq {
			delete(s.Rewrites, id)
		}
	}
	if len(s.Prunes) > len(mark.prunes) {
		s.Prunes = mark.prunes
		s.recall = nil
	}
}
