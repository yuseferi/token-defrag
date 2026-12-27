// Package pricing prices recorded token usage from a pinned local table.
package pricing

import (
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Usage is one response's reported API usage. Output is never part of prompt size.
type Usage struct {
	Input     int64 `json:"input"`
	Output    int64 `json:"output"`
	Cache5m   int64 `json:"cache_write_5m"`
	Cache1h   int64 `json:"cache_write_1h"`
	CacheRead int64 `json:"cache_read"`
}

// PromptTokens is the reported prompt size across all cache classes.
func (u Usage) PromptTokens() int64 { return u.Input + u.Cache5m + u.Cache1h + u.CacheRead }

// LongContext optionally replaces all rates when a prompt passes a threshold.
type LongContext struct {
	Over               int64    `yaml:"over" json:"over"`
	Input              float64  `yaml:"input" json:"input"`
	Output             float64  `yaml:"output" json:"output"`
	CacheRead          float64  `yaml:"cache_read" json:"cache_read"`
	CacheWrite         *float64 `yaml:"cache_write,omitempty" json:"cache_write,omitempty"`
	CacheWriteExtended *float64 `yaml:"cache_write_extended,omitempty" json:"cache_write_extended,omitempty"`
}

// Model contains prices in USD per million tokens.
type Model struct {
	Input       float64      `yaml:"input" json:"input"`
	Output      float64      `yaml:"output" json:"output"`
	CacheRead   float64      `yaml:"cache_read" json:"cache_read"`
	LongContext *LongContext `yaml:"long_context" json:"long_context,omitempty"`
	// CacheWrite, when set, is the absolute cache-write price for both cache
	// lifetimes and replaces the provider's multipliers.
	CacheWrite         *float64 `yaml:"cache_write,omitempty" json:"cache_write,omitempty"`
	CacheWriteExtended *float64 `yaml:"cache_write_extended,omitempty" json:"cache_write_extended,omitempty"`
}

// IsAstra63 identifies canonical lookup IDs with 30-minute default writes.
func IsAstra63(id string) bool {
	switch id {
	case "codex/gpt-6.3-astra", "openai/gpt-6.3-astra", "global.openai.gpt-6.3-astra", "us.openai.gpt-6.3-astra", "openai.gpt-6.3-astra":
		return true
	}
	return false
}

// WriteMultipliers returns this model's cache-write cost relative to input.
func (t *Table) WriteMultipliers(model Model) (fiveMinute, oneHour float64) {
	if model.CacheWrite != nil {
		if model.Input <= 0 {
			return 1, 1
		}
		oneHour := *model.CacheWrite
		if model.CacheWriteExtended != nil {
			oneHour = *model.CacheWriteExtended
		}
		return *model.CacheWrite / model.Input, oneHour / model.Input
	}
	return t.CacheWrite.FiveMinute, t.CacheWrite.OneHour
}

// AddInferred prices a model the table does not know. It returns false and
// leaves the table unchanged when the model is already priced.
func (t *Table) AddInferred(model string, price Model) bool {
	if _, _, found := t.Lookup(model); found {
		return false
	}
	id := normalize(model)
	if id == "" {
		return false
	}
	if t.Models == nil {
		t.Models = map[string]Model{}
	}
	t.Models[id] = price
	t.ids = append(t.ids, id)
	sort.SliceStable(t.ids, func(i, j int) bool { return len(t.ids[i]) > len(t.ids[j]) })
	return true
}

// Clone returns an independent copy, so inferred prices never leak into the
// caller's table.
func (t *Table) Clone() *Table {
	out := *t
	out.Models = make(map[string]Model, len(t.Models))
	for id, model := range t.Models {
		out.Models[id] = model
	}
	out.ids = append([]string(nil), t.ids...)
	return &out
}

// Table is one provider's immutable price table.
type Table struct {
	Version    int              `yaml:"version" json:"version"`
	Provider   string           `yaml:"provider" json:"provider"`
	AsOf       string           `yaml:"as_of" json:"as_of"`
	Currency   string           `yaml:"currency" json:"currency"`
	CacheWrite CacheMultipliers `yaml:"cache_write" json:"cache_write"`
	Models     map[string]Model `yaml:"models" json:"models"`
	ids        []string
}

// CacheMultipliers are relative to the base input rate.
type CacheMultipliers struct {
	FiveMinute float64 `yaml:"five_minute_multiplier" json:"five_minute_multiplier"`
	OneHour    float64 `yaml:"one_hour_multiplier" json:"one_hour_multiplier"`
}

// Costs separates the four token-price classes.
type Costs struct {
	Input     float64 `json:"input"`
	Output    float64 `json:"output"`
	Cache5m   float64 `json:"cache_write_5m"`
	Cache1h   float64 `json:"cache_write_1h"`
	CacheRead float64 `json:"cache_read"`
}

// Total returns the API-equivalent cost in USD.
func (c Costs) Total() float64 { return c.Input + c.Output + c.Cache5m + c.Cache1h + c.CacheRead }

// Add accumulates costs.
func (c *Costs) Add(other Costs) {
	c.Input += other.Input
	c.Output += other.Output
	c.Cache5m += other.Cache5m
	c.Cache1h += other.Cache1h
	c.CacheRead += other.CacheRead
}

// Load reads a table from a reader without performing network access.
func Load(r io.Reader) (*Table, error) {
	var table Table
	decoder := yaml.NewDecoder(r)
	decoder.KnownFields(true)
	if err := decoder.Decode(&table); err != nil {
		return nil, fmt.Errorf("read price table: %w", err)
	}
	if table.Version != 1 || table.Provider != "anthropic" || table.Currency != "USD" || table.AsOf == "" {
		return nil, fmt.Errorf("price table must be version 1 for anthropic in USD with an as_of date")
	}
	for _, rate := range []struct {
		field string
		value float64
	}{
		{"cache_write.five_minute_multiplier", table.CacheWrite.FiveMinute},
		{"cache_write.one_hour_multiplier", table.CacheWrite.OneHour},
	} {
		if !finite(rate.value) || rate.value <= 0 {
			return nil, fmt.Errorf("price table field %s must be finite and positive", rate.field)
		}
	}
	for id, model := range table.Models {
		if id == "" {
			return nil, fmt.Errorf("invalid empty model ID")
		}
		type namedRate struct {
			field string
			value *float64
		}
		rates := []namedRate{
			{"input", &model.Input}, {"output", &model.Output}, {"cache_read", &model.CacheRead},
			{"cache_write", model.CacheWrite}, {"cache_write_extended", model.CacheWriteExtended},
		}
		if tier := model.LongContext; tier != nil {
			rates = append(rates,
				namedRate{"long_context.input", &tier.Input},
				namedRate{"long_context.output", &tier.Output},
				namedRate{"long_context.cache_read", &tier.CacheRead},
				namedRate{"long_context.cache_write", tier.CacheWrite},
				namedRate{"long_context.cache_write_extended", tier.CacheWriteExtended},
			)
		}
		for _, rate := range rates {
			if rate.value != nil && !validRate(*rate.value) {
				return nil, fmt.Errorf("price for model %q field %s must be finite and non-negative", id, rate.field)
			}
		}
		table.ids = append(table.ids, id)
	}
	if len(table.ids) == 0 {
		return nil, fmt.Errorf("price table contains no models")
	}
	sort.Slice(table.ids, func(i, j int) bool { return len(table.ids[i]) > len(table.ids[j]) })
	return &table, nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func validRate(value float64) bool { return finite(value) && value >= 0 }

// LoadFile reads a local YAML price table.
func LoadFile(path string) (*Table, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open price table: %w", err)
	}
	defer file.Close()
	return Load(file)
}

func normalize(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	if index := strings.IndexByte(model, '['); index >= 0 {
		model = model[:index]
	}
	if index := strings.Index(model, "anthropic."); index >= 0 {
		model = model[index+len("anthropic."):]
	}
	model = strings.TrimSuffix(model, "-v1:0")
	return model
}

// Lookup finds exact IDs and dated/snapshot variants, longest prefixes first.
// Unknown model IDs are unpriced rather than silently assigned another model's price.
func (t *Table) Lookup(model string) (Model, string, bool) {
	name := normalize(model)
	// Preserve the routing prefix: Global and US geographic Bedrock
	// inference have different prices. Prefer any explicit scoped rate.
	if strings.HasPrefix(name, "amazon-bedrock/") {
		if _, explicit := t.Models[name]; !explicit {
			id := strings.TrimPrefix(name, "amazon-bedrock/")
			if strings.HasPrefix(id, "global.openai.") || strings.HasPrefix(id, "us.openai.") || strings.HasPrefix(id, "openai.") {
				name = id
			}
		}
	}
	// Only normalize provider-scoped OpenAI IDs, and require an exact priced
	// target after removing a recognized reasoning-effort suffix.
	if strings.HasPrefix(name, "codex/gpt-") || strings.HasPrefix(name, "openai/gpt-") {
		candidate := name
		for _, effort := range []string{"-minimal", "-low", "-medium", "-high", "-xhigh"} {
			if strings.HasSuffix(candidate, effort) {
				candidate = strings.TrimSuffix(candidate, effort)
				break
			}
		}
		parts := strings.Split(candidate, "-")
		if len(parts) >= 3 && len(parts[1]) == 1 && parts[1][0] >= '0' && parts[1][0] <= '9' && len(parts[2]) == 1 && parts[2][0] >= '0' && parts[2][0] <= '9' {
			parts[1] += "." + parts[2]
			parts = append(parts[:2], parts[3:]...)
			candidate = strings.Join(parts, "-")
		}
		if price, ok := t.Models[candidate]; ok {
			return price, candidate, true
		}
	}
	for _, id := range t.ids {
		if name != id && !strings.HasPrefix(name, id+"-") && !strings.HasPrefix(name, id+"@") {
			continue
		}
		suffix := strings.TrimLeft(strings.TrimPrefix(name, id), "-@")
		if suffix == "" || suffix == "latest" || suffix == "preview" || dateSuffix(suffix) {
			return t.Models[id], id, true
		}
	}
	return Model{}, "", false
}

func dateSuffix(s string) bool {
	if len(s) == 10 {
		if s[4] != '-' || s[7] != '-' {
			return false
		}
		s = s[:4] + s[5:7] + s[8:]
	}
	if len(s) != 8 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Price prices one usage record. The bool is false when the model is unpriced
// or a calculated rate or cost cannot be represented as a finite number.
func (t *Table) Price(model string, usage Usage) (Costs, bool) {
	price, _, ok := t.Lookup(model)
	if !ok {
		return Costs{}, false
	}
	input, output, cacheRead := price.Input, price.Output, price.CacheRead
	write, writeExtended := price.CacheWrite, price.CacheWriteExtended
	if price.LongContext != nil && usage.PromptTokens() > price.LongContext.Over {
		input = price.LongContext.Input
		output = price.LongContext.Output
		cacheRead = price.LongContext.CacheRead
		write, writeExtended = price.LongContext.CacheWrite, price.LongContext.CacheWriteExtended
		// Older entries without tier-specific write prices retain their original
		// multipliers, including the no-premium automatic-cache case. A zero
		// base input has no defined ratio, so retain the absolute write rate.
		if write == nil && price.CacheWrite != nil {
			w := *price.CacheWrite
			if price.Input > 0 {
				w = input * (w / price.Input)
			}
			write = &w
		}
		if writeExtended == nil && price.CacheWriteExtended != nil {
			w := *price.CacheWriteExtended
			if price.Input > 0 {
				w = input * (w / price.Input)
			}
			writeExtended = &w
		}
	}
	var write5m, write1h float64
	if write != nil {
		write5m, write1h = *write, *write
		if writeExtended != nil {
			write1h = *writeExtended
		}
	} else {
		write5m, write1h = input*t.CacheWrite.FiveMinute, input*t.CacheWrite.OneHour
	}
	for _, rate := range []float64{input, output, cacheRead, write5m, write1h} {
		if !validRate(rate) {
			return Costs{}, false
		}
	}
	costs := Costs{
		Input:     input * (float64(usage.Input) / 1e6),
		Output:    output * (float64(usage.Output) / 1e6),
		Cache5m:   write5m * (float64(usage.Cache5m) / 1e6),
		Cache1h:   write1h * (float64(usage.Cache1h) / 1e6),
		CacheRead: cacheRead * (float64(usage.CacheRead) / 1e6),
	}
	if !finite(costs.Input) || !finite(costs.Output) || !finite(costs.Cache5m) || !finite(costs.Cache1h) || !finite(costs.CacheRead) || !finite(costs.Total()) {
		return Costs{}, false
	}
	return costs, true
}

// WriteSplits replaces cache-write tokens while preserving the original 5m/1h share.
func WriteSplits(original Usage, total int64) (int64, int64) {
	if total < 0 {
		total = 0
	}
	written := original.Cache5m + original.Cache1h
	if written == 0 {
		return total, 0
	}
	oneHour := (total*original.Cache1h + written/2) / written
	return total - oneHour, oneHour
}
