package shadow

import (
	"path/filepath"
	"sort"
	"time"
)

// ActivityBucket separates request-level activity from Pi context observations
// and individual Claude Bash outputs. Only fixed integration names are exposed.
type ActivityBucket struct {
	Priced      int              `json:"priced"`
	Savings     float64          `json:"savings"`
	Rules       map[string]int64 `json:"rules,omitempty"`
	Start       time.Time        `json:"start"`
	ClaudeHook  HookStats        `json:"claude_hook"`
	ClaudeProxy ActivityCounts   `json:"claude_proxy"`
	OpenCode    ActivityCounts   `json:"opencode"`
	Pi          ActivityCounts   `json:"pi"`
}

type ActivityCounts struct {
	Observed  int   `json:"observed"`
	Rewritten int   `json:"rewritten"`
	Removed   int64 `json:"estimated_tokens_removed"`
	// V1 doesn't distinguish shadow from an unapplied live plan.
	Unapplied int64 `json:"estimated_tokens_unapplied"`
}

type timeSeries struct {
	daily   bool
	buckets map[time.Time]*ActivityBucket
}

func (s *timeSeries) bucket(t time.Time) *ActivityBucket {
	unit := time.Hour
	if s.daily {
		unit = 24 * time.Hour
	}
	start := t.UTC().Truncate(unit)
	if s.buckets[start] == nil {
		s.buckets[start] = &ActivityBucket{Start: start}
	}
	return s.buckets[start]
}

func (s *timeSeries) add(r Record) {
	if r.Time.IsZero() {
		return
	}
	var c *ActivityCounts
	switch r.Agent {
	case "claude":
		c = &s.bucket(r.Time).ClaudeProxy
	case "opencode":
		c = &s.bucket(r.Time).OpenCode
	case "pi":
		c = &s.bucket(r.Time).Pi
	default:
		return
	}
	c.Observed++
	if r.Fallback || r.Error != "" {
		return
	}
	if r.Live {
		c.Rewritten++
		c.Removed += max(0, r.Saved)
	} else {
		c.Unapplied += max(0, r.Saved)
	}
}

// ReadActivity returns totals and nonempty UTC hours (or UTC days) in one pass.
func ReadActivity(home string, since time.Time, daily bool) (Stats, []ActivityBucket, error) {
	s := timeSeries{daily: daily, buckets: make(map[time.Time]*ActivityBucket)}
	stats, err := readStats(filepath.Join(home, "stats", "ledger.jsonl"), since, &s)
	if err != nil {
		return Stats{}, nil, err
	}
	rows := make([]ActivityBucket, 0, len(s.buckets))
	for _, bucket := range s.buckets {
		rows = append(rows, *bucket)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Start.Before(rows[j].Start) })
	return stats, rows, nil
}
