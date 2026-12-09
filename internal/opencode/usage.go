package opencode

import (
	"fmt"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
)

// Step is the usage OpenCode recorded for one model call.
type Step struct {
	At       time.Time
	Provider string
	Model    string
	Usage    pricing.Usage
}

// SessionKey is the pseudonym the ledger stores for an OpenCode session ID,
// so ledger records can be joined to the database without keeping the ID.
func SessionKey(id string) string { return pseudonym(id) }

// Steps returns the recorded calls created at or after since for the
// sessions whose SessionKey is in keys, ordered by sequence within each
// session. Only token counts, models, and timestamps are read.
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
	rows, err := db.Query(`SELECT session_id, time_created,
		json_extract(data, '$.model.providerID'), json_extract(data, '$.model.id'),
		json_extract(data, '$.tokens.input'), json_extract(data, '$.tokens.output') + IFNULL(json_extract(data, '$.tokens.reasoning'), 0),
		json_extract(data, '$.tokens.cache.read'), json_extract(data, '$.tokens.cache.write')
		FROM session_message
		WHERE type = 'assistant' AND time_created >= ? AND json_valid(data) AND json_type(data, '$.tokens') = 'object'
		ORDER BY session_id, seq`, since.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("opencode usage: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var session string
		var created int64
		var provider, model *string
		var input, output, read, write *float64
		if err := rows.Scan(&session, &created, &provider, &model, &input, &output, &read, &write); err != nil {
			return nil, err
		}
		key := pseudonym(session)
		if !keys[key] || model == nil {
			continue
		}
		usage := pricing.Usage{Input: count(input), Output: count(output), CacheRead: count(read), Cache5m: count(write)}
		if usage.PromptTokens() == 0 && usage.Output == 0 {
			// Aborted or failed calls carry no usage.
			continue
		}
		step := Step{At: time.UnixMilli(created), Model: *model, Usage: usage}
		if provider != nil {
			step.Provider = *provider
		}
		out[key] = append(out[key], step)
	}
	return out, rows.Err()
}

func count(value *float64) int64 {
	if value == nil || *value < 0 {
		return 0
	}
	return int64(*value)
}
