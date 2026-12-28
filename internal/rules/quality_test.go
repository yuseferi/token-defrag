package rules

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

// Require a real saving and stable replay. A no-op must not pass a quality test.
func checkQuality(t *testing.T, m []transcript.Message, cfg Config, rule string) string {
	t.Helper()
	cfg.CollectRecovery = true
	s := &Session{}
	before := encode(t, m)
	last := len(m) - 1
	original, _ := resultText(m[last].Content[0])
	req := Request{Messages: m, FreshOnly: true}
	p := ApplyRequest(s, req, cfg)
	if len(p.Changes) != 1 || p.Changes[0].Rule != rule || !p.Changes[0].Fresh || len(p.Applied) != 1 || p.HistoryEdit || Validate(p.Messages) != nil {
		t.Fatalf("expected valid fresh %s, got %+v", rule, p.Changes)
	}
	out, _ := resultText(p.Messages[last].Content[0])
	if p.FreshSaved <= 0 || p.FreshSaved != tokens(original)-tokens(out) || encode(t, m) != before || encode(t, m[:last]) != encode(t, p.Messages[:last]) {
		t.Fatal("incorrect savings or original prefix changed")
	}
	if len(p.Recovery) != 1 || string(p.Recovery[0].Data) != original || !strings.Contains(out, p.Recovery[0].Path) {
		t.Fatal("missing exact recovery data or pointer")
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreSession(data)
	if err != nil {
		t.Fatal(err)
	}
	req.ReplayOnly = true
	replay := ApplyRequest(restored, req, cfg)
	if encode(t, replay.Messages) != encode(t, p.Messages) || replay.ReplaySaved != p.FreshSaved || len(replay.Recovery) != 1 || replay.Recovery[0].Path != p.Recovery[0].Path {
		t.Fatal("replay or recovery changed after restart")
	}
	t.Logf("%s: %d -> %d estimated tokens including recovery note", rule, tokens(original), tokens(out))
	return out
}

func qualityFixture(tool, text string) []transcript.Message {
	return []transcript.Message{textMessage("user", "Find the middle record"), callMessage("result", tool, "src/main.go"), resultMessage("result", text)}
}

func TestQualityUnmarkedFactsInProgressLog(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 600; i++ {
		fmt.Fprintf(&b, "compiling services for routing package number %05d\n", i)
		if i == 300 {
			b.WriteString("selected routing identifier: F9J2-KL71\n")
		}
		if i == 401 {
			b.WriteString("default storage tier: silver\nregion: eu-west-2\n")
		}
	}
	log := b.String()
	request := checkQuality(t, qualityFixture("shell", log), DefaultConfig(), LargeOutputs)
	hook, _ := TrimStandalone(log, "test", "make", "/tmp/test", true)
	for _, text := range []string{request, hook} {
		for _, want := range []string{"F9J2-KL71", "default storage tier: silver\nregion: eu-west-2", "number 00299", "number 00301"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q", want)
			}
		}
	}
}

func TestQualityBuriedDiagnostic(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 600; i++ {
		fmt.Fprintf(&b, "compiling module %d into the build directory\n", i)
		if i == 300 {
			b.WriteString("src/main.go:87: error: missing account REF-849\n")
		}
	}
	out := checkQuality(t, qualityFixture("shell", b.String()), DefaultConfig(), LargeOutputs)
	for _, required := range []string{"module 300 ", "REF-849", "module 301 "} {
		if !strings.Contains(out, required) {
			t.Fatalf("lost %q", required)
		}
	}
}
