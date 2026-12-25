package rules

import (
	"fmt"
	"strings"
	"testing"
)

func TestQualityJSONTable(t *testing.T) {
	var rows []string
	for i := 1; i <= 240; i++ {
		state, code := "processed", fmt.Sprintf("R%02d-%03d", i%83, i*37%919)
		if i == 123 {
			state, code = "pending", "R8K-73Q"
		}
		rows = append(rows, fmt.Sprintf(`  {"recordNumber": %d, "processingStatus": "%s", "routingCode": "%s"}`, i, state, code))
	}
	text := "[\n" + strings.Join(rows, ",\n") + "\n]\n"
	cfg := DefaultConfig()
	cfg.Structured = "json"
	out := checkQuality(t, qualityFixture("Bash", text), cfg, JSONTable)
	encoded, _, _ := strings.Cut(out, "\n")
	compact, _ := compactJSON(text)
	if restored, ok := expandTable([]byte(encoded)); !ok || restored != compact || !strings.Contains(encoded, `[123,"pending","R8K-73Q"]`) {
		t.Fatal("lost middle record or changed data")
	}
}

func TestQualityTableEnvelope(t *testing.T) {
	const input = `{"total":2,"items":[{"id":9007199254740993,"name":null,"tags":["\u0061"]},{"id":1.50,"name":"<literal>","tags":[true]}],"next":null}`
	const want = `{"total":2,"items":{"columns":["id","name","tags"],"rows":[[9007199254740993,null,["\u0061"]],[1.50,"<literal>",[true]]]},"next":null}`
	if got, ok := encodeTable(input); !ok || got != want {
		t.Fatalf("bad envelope: %q", got)
	}
	for _, invalid := range []string{`[{"x":1,"x":2},{"x":3,"x":4}]`, `[{"a":1},{"b":1}]`, `[{"a":1,"b":null},{"a":2}]`, `[{},{}]`, `[1,2]`, `{"a":[],"b":[]}`, `[{"a":1,"b":2},{"b":2,"a":1}]`} {
		if _, ok := encodeTable(invalid); ok {
			t.Fatalf("accepted ambiguous data: %s", invalid)
		}
	}
}
