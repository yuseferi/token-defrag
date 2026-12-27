package pricing

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestLoadRejectsInvalidRates(t *testing.T) {
	fields := []string{"input", "output", "cache_read", "cache_write", "cache_write_extended", "long_context.input", "long_context.output", "long_context.cache_read", "long_context.cache_write", "long_context.cache_write_extended", "cache_write.five_minute_multiplier", "cache_write.one_hour_multiplier"}
	for _, field := range fields {
		for _, invalid := range []string{"-1", ".nan", ".inf", "-.inf"} {
			t.Run(field+"/"+invalid, func(t *testing.T) {
				values := map[string]string{}
				for _, name := range fields {
					values[name] = "1"
				}
				values[field] = invalid
				yaml := fmt.Sprintf(`version: 1
provider: anthropic
as_of: "2026-11-26"
currency: USD
cache_write: {five_minute_multiplier: %s, one_hour_multiplier: %s}
models:
  synthetic:
    input: %s
    output: %s
    cache_read: %s
    cache_write: %s
    cache_write_extended: %s
    long_context: {over: 1, input: %s, output: %s, cache_read: %s, cache_write: %s, cache_write_extended: %s}
`, values[fields[10]], values[fields[11]], values[fields[0]], values[fields[1]], values[fields[2]], values[fields[3]], values[fields[4]], values[fields[5]], values[fields[6]], values[fields[7]], values[fields[8]], values[fields[9]])
				_, err := Load(strings.NewReader(yaml))
				if err == nil || !strings.Contains(err.Error(), field) || (!strings.HasPrefix(field, "cache_write.") && !strings.Contains(err.Error(), "synthetic")) {
					t.Fatalf("expected error identifying model and field %s: %v", field, err)
				}
			})
		}
	}
	for _, field := range []string{"five_minute_multiplier: 1.25", "one_hour_multiplier: 2.0"} {
		name := strings.Split(field, ":")[0]
		for _, replacement := range []string{name + ": 0", ""} {
			yaml := strings.Replace(testTable, field, replacement, 1)
			if _, err := Load(strings.NewReader(yaml)); err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("missing or zero %s should be rejected: %v", name, err)
			}
		}
	}
	zeroModelWrites := strings.Replace(testTable, "input: 3", "input: 3\n    cache_write: 0\n    cache_write_extended: 0", 1)
	if _, err := Load(strings.NewReader(zeroModelWrites)); err != nil {
		t.Fatalf("zero absolute model write rates should be valid: %v", err)
	}
}

func TestZeroInputLongContextWritePrices(t *testing.T) {
	table, err := Load(strings.NewReader(`version: 1
provider: anthropic
as_of: "2026-11-26"
currency: USD
cache_write: {five_minute_multiplier: 1.25, one_hour_multiplier: 2}
models:
  synthetic:
    input: 0
    cache_write: 3
    cache_write_extended: 6
    long_context: {over: 10, input: 2, output: 0, cache_read: 0}
`))
	if err != nil {
		t.Fatal(err)
	}
	cost, ok := table.Price("synthetic", Usage{Cache5m: 1000000, Cache1h: 1000000})
	if !ok || cost.Cache5m != 3 || cost.Cache1h != 6 {
		t.Fatalf("expected retained absolute write rates, got %+v, priced=%v", cost, ok)
	}
	if _, err := json.Marshal(cost); err != nil {
		t.Fatal(err)
	}
}

func TestPriceRejectsNonFiniteCalculatedCosts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		model Model
		usage Usage
	}{
		{"input overflow", Model{Input: math.MaxFloat64}, Usage{Input: math.MaxInt64}},
		{"total overflow", Model{Input: math.MaxFloat64, Output: math.MaxFloat64}, Usage{Input: 1000000, Output: 1000000}},
		{"invalid inferred rate", Model{Input: math.NaN()}, Usage{Input: 1}},
		{"long tier ratio overflow", Model{Input: math.SmallestNonzeroFloat64, CacheWrite: ptr(1), LongContext: &LongContext{Input: 1}}, Usage{Input: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := loadTestTable(t)
			table.AddInferred("synthetic", tc.model)
			cost, ok := table.Price("synthetic", tc.usage)
			if ok || cost != (Costs{}) {
				t.Fatalf("unsafe price must be unpriced: %+v, %v", cost, ok)
			}
		})
	}
}

func ptr(value float64) *float64 { return &value }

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

func TestDecemberModelPrices(t *testing.T) {
	table, err := LoadFile("../../prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// USD per million: 1000 input, 200 output, 2000 short writes,
	// 3000 extended writes, 100000 cache hits.
	u := Usage{Input: 1000, Output: 200, Cache5m: 2000, Cache1h: 3000, CacheRead: 100000}
	for model, want := range map[string]float64{
		"claude-opus-5-6": 0.062, "global.anthropic.claude-opus-5-6": 0.062,
		"claude-sonnet-5-6": 0.031, "claude-opus-5-6[1m]": 0.062,
		"codex/gpt-6-3-astra-xhigh": 0.136, "openai/gpt-6.3-astra": 0.136,
	} {
		cost, ok := table.Price(model, u)
		if !ok || math.Abs(cost.Total()-want) > 1e-9 {
			t.Errorf("%s: got %v (priced %t), want %v", model, cost.Total(), ok, want)
		}
	}
	for model, multiplier := range map[string]float64{"global.openai.gpt-6.3-astra": 1, "amazon-bedrock/global.openai.gpt-6.3-astra": 1, "amazon-bedrock/us.openai.gpt-6.3-astra": 1.1, "openai.gpt-6.3-astra": 1.1} {
		for _, n := range []int64{270000, 270001} {
			cost, ok := table.Price(model, Usage{Input: n, CacheRead: 1000, Cache5m: 1000, Output: 1000})
			want := 2.2104 // 2.16 + 0.0004 + 0.01 + 0.04
			if n == 270001 {
				want = 4.400816
			} // 4.320016 + 0.0008 + 0.02 + 0.06
			if !ok || math.Abs(cost.Total()-want*multiplier) > 1e-9 {
				t.Errorf("%s %d: got %v, want %v", model, n, cost.Total(), want*multiplier)
			}
		}
	}
	for _, unknown := range []string{"claude-opus-5-7", "codex/gpt-6.4-astra", "amazon-bedrock/eu.openai.gpt-6.3-astra", "other/gpt-6.3-astra"} {
		if _, _, ok := table.Lookup(unknown); ok {
			t.Errorf("unexpected rate for %s", unknown)
		}
	}
}

func TestOpenAIPrices(t *testing.T) {
	table, err := LoadFile("../../prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Standard short and long context rates: input, output, read, 30m, 12h.
	rows := []struct {
		name        string
		short, long [5]float64
	}{
		{"gpt-6.3-astra", [5]float64{8, 40, .4, 10, 20}, [5]float64{16, 60, .8, 20, 40}},
		{"gpt-6.2-astra", [5]float64{8, 40, .4, 10, 20}, [5]float64{16, 60, .8, 20, 40}},
		{"gpt-6.2-sol", [5]float64{2, 10, .1, 2.5, 5}, [5]float64{4, 15, .2, 5, 10}},
		{"gpt-6-astra", [5]float64{10, 50, 1, 12.5, 25}, [5]float64{20, 75, 2, 25, 50}},
		{"gpt-6.1-sol", [5]float64{2, 10, .1, 2.5, 5}, [5]float64{4, 15, .2, 5, 10}},
		{"gpt-6.1-terra", [5]float64{1, 5, .05, 1.25, 2.5}, [5]float64{2, 7.5, .1, 2.5, 5}},
		{"gpt-6-luna", [5]float64{.1, .5, .01, .125, .25}, [5]float64{.2, .75, .02, .25, .5}},
		{"gpt-6-sol", [5]float64{2, 10, .2, 2.5, 5}, [5]float64{4, 15, .4, 5, 10}},
		{"gpt-5.6-terra", [5]float64{2, 12, .2, 2.5, 5}, [5]float64{4, 18, .4, 5, 10}},
		{"gpt-5.6-luna", [5]float64{.2, 1.2, .02, .25, .5}, [5]float64{.4, 1.8, .04, .5, 1}},
		{"gpt-5.5", [5]float64{5, 30, .5, 5, 5}, [5]float64{10, 45, 1, 10, 10}},
		{"gpt-5.4", [5]float64{2.5, 15, .25, 2.5, 2.5}, [5]float64{5, 22.5, .5, 5, 5}},
		{"gpt-5.4-mini", [5]float64{.75, 4.5, .075, .75, .75}, [5]float64{}},
		{"gpt-5.4-nano", [5]float64{.2, 1.25, .02, .2, .2}, [5]float64{}},
		{"gpt-5.3-codex", [5]float64{1.75, 14, .175, 1.75, 1.75}, [5]float64{}},
		{"gpt-5.2-codex", [5]float64{1.75, 14, .175, 1.75, 1.75}, [5]float64{}},
		{"gpt-5.1-codex", [5]float64{1.25, 10, .125, 1.25, 1.25}, [5]float64{}},
		{"gpt-5.1-codex-max", [5]float64{1.25, 10, .125, 1.25, 1.25}, [5]float64{}},
		{"gpt-5.1-codex-mini", [5]float64{.25, 2, .025, .25, .25}, [5]float64{}},
		{"gpt-5.2", [5]float64{1.75, 14, .175, 1.75, 1.75}, [5]float64{}},
		{"gpt-5.1", [5]float64{1.25, 10, .125, 1.25, 1.25}, [5]float64{}},
		{"gpt-5", [5]float64{1.25, 10, .125, 1.25, 1.25}, [5]float64{}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			for _, input := range []int64{271997, 271998} {
				u := Usage{Input: input, Output: 1, CacheRead: 1, Cache5m: 1, Cache1h: 1}
				got, ok := table.Price("codex/"+row.name, u)
				if !ok {
					t.Fatal("unpriced")
				}
				want := row.short
				if input == 271998 && row.long != [5]float64{} {
					want = row.long
				}
				values := [5]float64{got.Input * 1e6 / float64(input), got.Output * 1e6, got.CacheRead * 1e6, got.Cache5m * 1e6, got.Cache1h * 1e6}
				for i := range values {
					if math.Abs(values[i]-want[i]) > 1e-9 {
						t.Fatalf("input %d rates %v want %v", input, values, want)
					}
				}
			}
		})
	}
	for input, want := range map[string]string{"codex/gpt-5-1-codex-high": "codex/gpt-5.1-codex", "codex/gpt-5-1-codex-max-xhigh": "codex/gpt-5.1-codex-max", "codex/gpt-5-4": "codex/gpt-5.4", "codex/gpt-5.2-codex": "codex/gpt-5.2-codex"} {
		_, id, ok := table.Lookup(input)
		if !ok || id != want {
			t.Errorf("%s => %s, %v", input, id, ok)
		}
	}
	for _, id := range []string{"codex/gpt-5.6-sol", "codex/gpt-5-1-codex-unknown-high", "codex/gpt-6.3-sol", "codex/gpt-5.4-mini-mystery"} {
		if _, _, ok := table.Lookup(id); ok {
			t.Errorf("%s must be unpriced", id)
		}
	}
}
