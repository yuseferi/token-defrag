package shadow

import (
	"bytes"
	"strings"
	"testing"
)

func TestWriteTextShowsRejectedRewrites(t *testing.T) {
	for _, live := range []int{0, 1} {
		stats := Stats{Agents: map[string]*AgentStats{
			"claude": {Requests: 2, LiveRequests: live, Rejected: 2},
		}}
		var text bytes.Buffer
		if err := WriteText(&text, stats); err != nil {
			t.Fatal(err)
		}
		const label = "Rejected rewrites (original sent instead)"
		if strings.Count(text.String(), label) != 1 {
			t.Fatalf("live=%d: rejected row missing or duplicated: %s", live, text.String())
		}
		for _, line := range strings.Split(text.String(), "\n") {
			if strings.Contains(line, label) && strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), label)) != "2" {
				t.Errorf("live=%d: incorrect rejected count: %q", live, line)
			}
		}
	}
}
