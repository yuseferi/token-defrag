package rules

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

func lineRange(start, count int) string {
	var b strings.Builder
	for i := start; i < start+count; i++ {
		fmt.Fprintf(&b, "%6d\tvalidatePayment(account, amount, %d)\n", i, i)
	}
	return b.String()
}

func overlapFixture(first, n, second, m int) []transcript.Message {
	input := func(start, count int) map[string]any {
		return map[string]any{"file_path": "payments.go", "offset": start, "limit": count}
	}
	msgs := historyFixture("Read", input(first, n), input(second, m), lineRange(first, n))[:5]
	msgs[4].Content[0]["content"] = lineRange(second, m)
	return msgs
}

func TestQualityReadOverlap(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Structured = "overlap"
	for _, tc := range []struct{ a, n, b, m, start, end int }{
		{1, 100, 51, 100, 51, 100}, {51, 100, 1, 100, 51, 100}, {21, 50, 1, 100, 21, 70}, {1, 100, 21, 50, 21, 70},
	} {
		msgs := overlapFixture(tc.a, tc.n, tc.b, tc.m)
		out := checkQuality(t, msgs, cfg, ReadOverlap)
		body, _, _ := strings.Cut(out, "\n[TokenDefrag: full output")
		marker := fmt.Sprintf("[TokenDefrag: lines %d-%d unchanged; see full tool result \"old\".]\n", tc.start, tc.end)
		if strings.Count(body, marker) != 1 || strings.Replace(body, marker, lineRange(tc.start, tc.end-tc.start+1), 1) != lineRange(tc.b, tc.m) {
			t.Fatal("could not restore read")
		}
	}
}

func TestQualityOverlapFallback(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Structured = "1"
	for name, mutate := range map[string]func([]transcript.Message){
		"edited": func(m []transcript.Message) {
			m[2].Content[0]["content"] = strings.Replace(lineRange(1, 100), "amount, 73", "balance, 73", 1)
		},
		"failed":          func(m []transcript.Message) { m[2].Content[0]["is_error"] = true },
		"missing lines":   func(m []transcript.Message) { m[2].Content[0]["content"] = lineRange(1, 90) },
		"numbers":         func(m []transcript.Message) { m[2].Content[0]["content"] = lineRange(2, 100) },
		"changed path":    func(m []transcript.Message) { m[1].Content[0]["input"].(map[string]any)["file_path"] = "other.go" },
		"changed options": func(m []transcript.Message) { m[1].Content[0]["input"].(map[string]any)["ref"] = "another" },
		"missing anchor":  func(m []transcript.Message) { m[2].Content = nil },
	} {
		t.Run(name, func(t *testing.T) {
			m := overlapFixture(1, 100, 51, 100)
			s := &Session{}
			if p := Apply(s, m, 10000, cfg); len(p.Applied) != 1 {
				t.Fatal("fixture did not fire")
			}
			mutate(m)
			for _, state := range []*Session{s, {}} {
				if p := Apply(state, m, 10000, cfg); len(p.Applied) != 0 || p.TotalSaved() != 0 {
					t.Fatalf("unsafe reference: %+v", p.Changes)
				}
			}
		})
	}
}
