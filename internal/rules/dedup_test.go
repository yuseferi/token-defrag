package rules

import (
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func duplicateFixture(name string) []transcript.Message {
	input := map[string]any{"file_path": "fixture.txt", "pattern": "needle"}
	return historyFixture(name, input, input, strings.Repeat("some useful text ", 80))
}

func TestDuplicateFreshAndRestored(t *testing.T) {
	for _, name := range []string{"Read", "grep", "Glob", "NotebookRead"} {
		t.Run(name, func(t *testing.T) {
			messages := duplicateFixture(name)[:5]
			s := &Session{}
			mark := s.Mark()
			req := Request{Messages: messages, FreshOnly: true}
			p := ApplyRequest(s, req, DefaultConfig())
			if len(p.Changes) != 1 || p.Changes[0].Rule != DuplicateResult || !p.Changes[0].Fresh || p.HistoryEdit || !p.Changes[0].Created {
				t.Fatalf("expected one fresh rewrite: %+v", p.Changes)
			}
			text, _ := resultText(messages[4].Content[0])
			if p.Messages[2].Content[0]["content"] != text || p.Messages[4].Content[0]["content"] != referenceText("old") || p.FreshSaved != tokens(text)-tokens(referenceText("old")) {
				t.Fatal("original, reference or savings changed")
			}
			data, err := s.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			s.Rollback(mark)
			if len(s.Rewrites) != 0 {
				t.Fatal("rollback kept reference")
			}
			restored, err := RestoreSession(data)
			if err != nil {
				t.Fatal(err)
			}
			req.ReplayOnly = true
			replay := ApplyRequest(restored, req, DefaultConfig())
			if replay.ReplaySaved != p.FreshSaved || replay.FreshSaved != 0 || encode(t, replay.Messages) != encode(t, p.Messages) {
				t.Fatal("replay drift")
			}
			req.Messages = messages[3:]
			if next := ApplyRequest(restored, req, DefaultConfig()); len(next.Applied) != 0 {
				t.Fatal("dangling reference after original disappeared")
			}
		})
	}
}

func TestReferenceRequiresSuccessfulIdenticalResults(t *testing.T) {
	for _, name := range []string{"Read", "Grep"} {
		for label, mutate := range map[string]func([]transcript.Message){
			"failed old":  func(m []transcript.Message) { m[2].Content[0]["is_error"] = true },
			"failed new":  func(m []transcript.Message) { m[4].Content[0]["is_error"] = true },
			"changed old": func(m []transcript.Message) { m[2].Content[0]["content"] = "old version" },
			"changed new": func(m []transcript.Message) { m[4].Content[0]["content"] = "new version" },
			"missing":     func(m []transcript.Message) { m[4].Content = nil },
			"different input": func(m []transcript.Message) {
				m[3].Content[0]["input"] = map[string]any{"file_path": "other.txt", "pattern": "other"}
			},
			"mixed media": func(m []transcript.Message) {
				m[4].Content[0]["content"] = []any{map[string]any{"type": "text", "text": m[2].Content[0]["content"]}, map[string]any{"type": "image"}}
			},
		} {
			for _, fresh := range []bool{true, false} {
				t.Run(name+"/"+label, func(t *testing.T) {
					m := duplicateFixture(name)
					if fresh {
						m = m[:5]
					}
					s := &Session{}
					if p := Apply(s, m, 10000, safetyConfig()); len(p.Applied) != 1 {
						t.Fatal("fixture didn't rewrite")
					}
					mutate(m)
					for _, state := range []*Session{{}, s} {
						if p := Apply(state, m, 10000, safetyConfig()); len(p.Applied) != 0 || p.TotalSaved() != 0 {
							t.Fatalf("unsafe fresh=%v change: %+v", fresh, p.Changes)
						}
					}
				})
			}
		}
	}
}

func TestDuplicateWindowAndNoChains(t *testing.T) {
	m := duplicateFixture("Read")[:5]
	s := &Session{}
	Apply(s, m, 10000, DefaultConfig())
	m = append(m, callMessage("third", "Read", "fixture.txt"), resultMessage("third", m[2].Content[0]["content"].(string)))
	Apply(s, m, 10000, DefaultConfig())
	if s.Rewrites["third"].AnchorID != "old" {
		t.Fatal("expected direct reference to full result")
	}
	m = append(m, textMessage("user", "a"), textMessage("user", "b"), textMessage("user", "c"))
	if p := Apply(s, m, 10000, safetyConfig()); p.HistoryEdit || len(p.Changes) != 2 {
		t.Fatal("historical edit removed original")
	}
	for _, n := range []int{9, 10} {
		pair := duplicateFixture("Read")
		history := pair[:3:3]
		for range n {
			history = append(history, textMessage("assistant", "working"))
		}
		history = append(history, pair[3:5]...)
		if p := Apply(&Session{}, history, 10000, DefaultConfig()); (len(p.Changes) == 1) != (n == 9) {
			t.Fatalf("unexpected window with %d intervening turns", n)
		}
	}
}

func TestSummaryRestoresDuplicateWhenOriginalRemoved(t *testing.T) {
	pair := duplicateFixture("Read")
	m := append(pair[:3:3], textMessage("assistant", strings.Repeat("x", 120000)), textMessage("user", "next"))
	m = append(m, pair[3:5]...)
	s := &Session{}
	if p := Apply(s, m, 40000, DefaultConfig()); len(p.Applied) != 1 {
		t.Fatal("missing initial duplicate")
	}
	m = append(m, textMessage("assistant", "done"), textMessage("user", "finish"))
	cfg := DefaultConfig()
	cfg.MinKeptPrompts = 2
	for i := range 2 {
		p := Apply(s, m, 250000, cfg)
		if p.Prune == nil || p.Prune.Boundary != 4 || len(p.Applied) != 0 || len(p.Changes) != 1 || p.Messages[4].Content[0]["content"] != pair[4].Content[0]["content"] {
			t.Fatalf("iteration %d: invalid suffix after summary: %+v", i, p.Changes)
		}
	}
}

func TestInstructionsAndRecoveryBypassToolRewrites(t *testing.T) {
	for _, tc := range []struct{ name, key, path string }{
		{"skill", "id", "graphify"}, {"Read", "file_path", "AGENTS.md"}, {"read", "filePath", "src/CLAUDE.md"}, {"Read", "path", `C:\dir\SKILL.md`},
		{"read", "filePath", "/home/user/.tokendefrag/condensed/0123456789abcdef.txt"}, {"shell", "command", "cat ~/.tokendefrag/history/0123456789abcdef.jsonl"},
	} {
		in := map[string]any{tc.key: tc.path}
		m := historyFixture(tc.name, in, in, strings.Repeat("preserve this instruction\n", 2000))
		for _, size := range []int{5, len(m)} {
			if p := Apply(&Session{}, m[:size], 50000, DefaultConfig()); len(p.Applied) != 0 {
				t.Fatalf("%s was rewritten: %+v", tc.path, p.Changes)
			}
		}
	}
}
