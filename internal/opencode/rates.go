package opencode

import (
	"math"
	"sort"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
)

// InferredRate is a model's per-million-token prices recovered from the cost
// OpenCode recorded for each call.
type InferredRate struct {
	Provider string
	Model    string
	Calls    int
	Price    pricing.Model
	// Residual is the root-mean-square fit error relative to the mean call cost.
	Residual float64
}

// RateSample is a recorded, provider-attributed call used for rate inference.
type RateSample struct {
	Provider, Model string
	Usage           pricing.Usage
	Cost            float64
}

// minInferenceCalls is the fewest calls with a recorded cost needed to infer
// a model's prices.
const minInferenceCalls = 20

// maxResidual is the largest relative fit error accepted; tiered or changing
// prices fit worse and stay unpriced.
const maxResidual = 0.02

// InferRates fits cost = input*I + output*O + read*R + write*W for every
// model whose calls carry a recorded cost, reading numbers only. Models whose
// costs do not fit one linear price, or that have too few calls, are omitted.
// A model that never wrote to the cache gets W = I: providers with automatic
// caching charge an uncached prefix as ordinary input.
func InferRates(path string, since *time.Time) ([]InferredRate, error) {
	db, err := open(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	cutoff := int64(0)
	if since != nil {
		cutoff = since.UnixMilli()
	}
	rows, err := db.Query(`SELECT
		json_extract(data, '$.model.providerID'), json_extract(data, '$.model.id'),
		json_extract(data, '$.cost'),
		json_extract(data, '$.tokens.input'), json_extract(data, '$.tokens.output') + IFNULL(json_extract(data, '$.tokens.reasoning'), 0),
		json_extract(data, '$.tokens.cache.read'), json_extract(data, '$.tokens.cache.write')
		FROM session_message
		WHERE type = 'assistant' AND time_created >= ? AND json_valid(data) AND json_type(data, '$.cost') IS NOT NULL AND json_type(data, '$.tokens') = 'object'`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []RateSample
	for rows.Next() {
		var provider, model *string
		var cost, input, output, read, write *float64
		if err := rows.Scan(&provider, &model, &cost, &input, &output, &read, &write); err != nil {
			return nil, err
		}
		if provider == nil || model == nil || cost == nil || input == nil || output == nil || read == nil || write == nil {
			continue
		}
		records = append(records, RateSample{Provider: *provider, Model: *model, Cost: *cost, Usage: pricing.Usage{Input: int64(*input), Output: int64(*output), CacheRead: int64(*read), Cache5m: int64(*write)}})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return FitRates(records), nil
}

// FitRates fits the same conservative model to samples from any agent.
func FitRates(records []RateSample) []InferredRate {
	type sample struct {
		x [4]float64
		y float64
	}
	samples := map[[2]string][]sample{}
	for _, rec := range records {
		u := rec.Usage
		key := [2]string{rec.Provider, rec.Model}
		samples[key] = append(samples[key], sample{x: [4]float64{float64(u.Input) / 1e6, float64(u.Output) / 1e6, float64(u.CacheRead) / 1e6, float64(u.Cache5m+u.Cache1h) / 1e6}, y: rec.Cost})
	}
	var out []InferredRate
	for key, items := range samples {
		if len(items) < minInferenceCalls {
			continue
		}
		used := [4]bool{}
		var mean float64
		for _, item := range items {
			for i, value := range item.x {
				used[i] = used[i] || value > 0
			}
			mean += item.y
		}
		mean /= float64(len(items))
		var columns []int
		for i := range used {
			if used[i] {
				columns = append(columns, i)
			}
		}
		// Without observed uncached input there is no evidence for the input
		// rate, which also prices cache writes; leave such models unpriced.
		if !used[0] {
			continue
		}
		// All-zero recorded costs are as likely a subscription that records no
		// cost as a free model; neither gives prices to infer.
		if mean == 0 {
			continue
		}
		// Scale each column to [0, 1] so the normal equations stay well
		// conditioned when token counts differ by orders of magnitude.
		scale := make([]float64, len(columns))
		for i, ci := range columns {
			for _, item := range items {
				scale[i] = math.Max(scale[i], item.x[ci])
			}
		}
		n := len(columns)
		ata := make([][]float64, n)
		atb := make([]float64, n)
		for i := range ata {
			ata[i] = make([]float64, n)
		}
		for _, item := range items {
			for i, ci := range columns {
				xi := item.x[ci] / scale[i]
				atb[i] += xi * item.y
				for j, cj := range columns {
					ata[i][j] += xi * item.x[cj] / scale[j]
				}
			}
		}
		solution, ok := solve(ata, atb)
		if !ok {
			continue
		}
		var rates [4]float64
		valid := true
		for i, ci := range columns {
			rate := solution[i] / scale[i]
			if rate < -1e-6 {
				valid = false
			}
			rates[ci] = math.Max(rate, 0)
		}
		if !valid {
			continue
		}
		var squared float64
		for _, item := range items {
			predicted := 0.0
			for i := range rates {
				predicted += rates[i] * item.x[i]
			}
			squared += (predicted - item.y) * (predicted - item.y)
		}
		residual := 0.0
		if mean > 0 {
			residual = math.Sqrt(squared/float64(len(items))) / mean
		} else if squared > 1e-12 {
			residual = math.Inf(1)
		}
		if residual > maxResidual {
			continue
		}
		price := pricing.Model{Input: round(rates[0]), Output: round(rates[1]), CacheRead: round(rates[2])}
		write := round(rates[3])
		if !used[3] {
			write = price.Input
		}
		price.CacheWrite = &write
		out = append(out, InferredRate{Provider: key[0], Model: key[1], Calls: len(items), Price: price, Residual: residual})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].Model < out[j].Model
	})
	return out
}

func round(value float64) float64 { return math.Round(value*1e6) / 1e6 }

// solve runs Gaussian elimination with partial pivoting.
func solve(a [][]float64, b []float64) ([]float64, bool) {
	n := len(b)
	for col := 0; col < n; col++ {
		pivot := col
		for row := col + 1; row < n; row++ {
			if math.Abs(a[row][col]) > math.Abs(a[pivot][col]) {
				pivot = row
			}
		}
		if math.Abs(a[pivot][col]) < 1e-9 {
			return nil, false
		}
		a[col], a[pivot] = a[pivot], a[col]
		b[col], b[pivot] = b[pivot], b[col]
		for row := col + 1; row < n; row++ {
			factor := a[row][col] / a[col][col]
			for k := col; k < n; k++ {
				a[row][k] -= factor * a[col][k]
			}
			b[row] -= factor * b[col]
		}
	}
	x := make([]float64, n)
	for row := n - 1; row >= 0; row-- {
		sum := b[row]
		for k := row + 1; k < n; k++ {
			sum -= a[row][k] * x[k]
		}
		x[row] = sum / a[row][row]
	}
	return x, true
}
