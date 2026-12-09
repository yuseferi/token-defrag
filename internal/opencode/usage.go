package opencode

import (
	"fmt"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
)

// Step is the usage OpenCode recorded for one model call, or, when Reset is
// set, a compaction: the history restarts from its summary, so the next
// call's prefix is new. An aborted or failed call has a zero Usage; it is
// kept so the plan made for it cannot be credited to a later call.
type Step struct {
	At time.Time
	// Completed is when the call finished; zero when OpenCode did not record it.
	Completed time.Time
	Provider  string
	Model     string
	Usage     pricing.Usage
	Reset     bool
}

// SessionKey is the pseudonym the ledger stores for an OpenCode session ID,
// so ledger records can be joined to the database without keeping the ID.
func SessionKey(id string) string { return pseudonym(id) }

// Steps returns the recorded calls and compactions created at or after since
// for the sessions whose SessionKey is in keys, ordered by sequence within
// each session. Only token counts, models, and timestamps are read; values
// of the wrong type read as zero or empty rather than failing the scan.
func Steps(path string, since time.Time, keys map[string]bool) (map[string][]Step, error) {
	out := map[string][]Step{}
	if len(keys) == 0 {
		return out, nil
	}
	db, err := open(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	// CASE evaluates lazily, so compaction rows never reach json_extract.
	rows, err := db.Query(`SELECT session_id, time_created, type = 'compaction',
		CASE WHEN type = 'assistant' THEN CAST(json_extract(data, '$.model.providerID') AS TEXT) END,
		CASE WHEN type = 'assistant' THEN CAST(json_extract(data, '$.model.id') AS TEXT) END,
		CASE WHEN type = 'assistant' THEN CAST(json_extract(data, '$.tokens.input') AS REAL) END,
		CASE WHEN type = 'assistant' THEN CAST(json_extract(data, '$.tokens.output') AS REAL) + IFNULL(CAST(json_extract(data, '$.tokens.reasoning') AS REAL), 0) END,
		CASE WHEN type = 'assistant' THEN CAST(json_extract(data, '$.tokens.cache.read') AS REAL) END,
		CASE WHEN type = 'assistant' THEN CAST(json_extract(data, '$.tokens.cache.write') AS REAL) END,
		CASE WHEN type = 'assistant' THEN CAST(json_extract(data, '$.time.completed') AS REAL) END
		FROM session_message
		WHERE time_created >= ? AND (type = 'compaction' OR (type = 'assistant' AND json_valid(data) AND json_type(data, '$.tokens') = 'object'))
		ORDER BY session_id, seq`, since.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("opencode usage: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var session string
		var created int64
		var reset bool
		var provider, model *string
		var input, output, read, write, completed *float64
		if err := rows.Scan(&session, &created, &reset, &provider, &model, &input, &output, &read, &write, &completed); err != nil {
			return nil, err
		}
		key := pseudonym(session)
		if !keys[key] {
			continue
		}
		if reset {
			out[key] = append(out[key], Step{At: time.UnixMilli(created), Reset: true})
			continue
		}
		if model == nil || *model == "" {
			continue
		}
		usage := pricing.Usage{Input: count(input), Output: count(output), CacheRead: count(read), Cache5m: count(write)}
		step := Step{At: time.UnixMilli(created), Model: *model, Usage: usage}
		if ms := count(completed); ms > 0 {
			step.Completed = time.UnixMilli(ms)
		}
		if provider != nil {
			step.Provider = *provider
		}
		out[key] = append(out[key], step)
	}
	return out, rows.Err()
}

// NoUsage reports an aborted or failed call.
func (s Step) NoUsage() bool { return s.Usage.PromptTokens() == 0 && s.Usage.Output == 0 }

func count(value *float64) int64 {
	if value == nil || *value < 0 {
		return 0
	}
	return int64(*value)
}
