package pricing

import (
	"math"
	"strings"
	"testing"
)

func TestUnknownSuffixIsNotPriced(t *testing.T) {
	table := loadTestTable(t)
	if _, _, ok := table.Lookup("claude-test-surprise"); ok {
		t.Fatal("unknown variant was priced")
	}
	if _, _, ok := table.Lookup("claude-test-20261126"); !ok {
		t.Fatal("dated snapshot not priced")
	}
}

const testTable = `version: 1
provider: anthropic
as_of: "2026-11-26"
currency: USD
cache_write:
  five_minute_multiplier: 1.25
  one_hour_multiplier: 2.0
models:
  claude-test:
    input: 3
    output: 15
    cache_read: 0.30
  claude-haiku-5-5:
    input: 0.10
    output: 0.50
    cache_read: 0.01
    long_context:
      over: 100000
      input: 0.50
      output: 2.50
      cache_read: 0.05
`

func loadTestTable(t *testing.T) *Table {
	t.Helper()
	table, err := Load(strings.NewReader(testTable))
	if err != nil {
		t.Fatal(err)
	}
	return table
}

func TestPriceGoldenHandCalculated(t *testing.T) {
	// 1,000 input = $0.003; 200 output = $0.003;
	// 2,000 5m writes = $0.0075; 3,000 1h writes = $0.018;
	// 100,000 reads = $0.030. Total = $0.0615.
	usage := Usage{Input: 1000, Output: 200, Cache5m: 2000, Cache1h: 3000, CacheRead: 100000}
	got, ok := loadTestTable(t).Price("claude-test-20261126", usage)
	if !ok {
		t.Fatal("dated variant should be priced")
	}
	want := Costs{Input: .003, Output: .003, Cache5m: .0075, Cache1h: .018, CacheRead: .03}
	for name, pair := range map[string][2]float64{
		"input": {got.Input, want.Input}, "output": {got.Output, want.Output},
		"cache5m": {got.Cache5m, want.Cache5m}, "cache1h": {got.Cache1h, want.Cache1h},
		"cacheRead": {got.CacheRead, want.CacheRead}, "total": {got.Total(), want.Total()},
	} {
		if math.Abs(pair[0]-pair[1]) > 1e-12 {
			t.Errorf("%s = %.12f, want %.12f", name, pair[0], pair[1])
		}
	}
}

func TestUnknownModelIsNotFree(t *testing.T) {
	if _, ok := loadTestTable(t).Price("unreleased-private-model", Usage{Input: 100}); ok {
		t.Fatal("unknown models must be reported as unpriced")
	}
}

func TestLongContextAppliesToWholePrompt(t *testing.T) {
	cost, ok := loadTestTable(t).Price("claude-haiku-5-5", Usage{CacheRead: 100001, Output: 1000})
	if !ok {
		t.Fatal("known model unpriced")
	}
	if math.Abs(cost.CacheRead-.00500005) > 1e-12 || math.Abs(cost.Output-.0025) > 1e-12 {
		t.Fatalf("wrong long-context cost: %#v", cost)
	}
}

func TestWriteSplits(t *testing.T) {
	five, one := WriteSplits(Usage{Cache5m: 1000, Cache1h: 3000}, 10000)
	if five != 2500 || one != 7500 {
		t.Fatalf("got %d/%d", five, one)
	}
	if five, one := WriteSplits(Usage{}, 100); five != 100 || one != 0 {
		t.Fatal("default is 5m")
	}
}
