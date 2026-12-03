// Package opencode reads OpenCode session history from its local SQLite
// database, read-only, and converts each model call into the same
// Messages-API shape the estimator uses for Claude Code transcripts.
//
// Only the session_v2 and session_message tables are queried. Credential,
// account, and other tables in the same database are never read.
package opencode

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/transcript"

	_ "modernc.org/sqlite" // pure-Go driver keeps the binary static
)

// Agent is the transcript.File agent label for OpenCode sessions.
const Agent = "opencode"

// DefaultDB returns OpenCode's database path, honouring XDG_DATA_HOME.
func DefaultDB() string {
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		return filepath.Join(dir, "opencode", "opencode.db")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "opencode", "opencode.db")
}

func open(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("opencode database: %w", err)
	}
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Discover lists sessions updated since the cutoff whose directory contains
// the project filter. File.Path carries the database path and session ID.
func Discover(path string, since *time.Time, project string) ([]transcript.File, error) {
	db, err := open(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	cutoff := int64(0)
	if since != nil {
		cutoff = since.UnixMilli()
	}
	rows, err := db.Query(`SELECT id, directory FROM session_v2 WHERE time_updated >= ? ORDER BY time_created, id`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("opencode sessions: %w", err)
	}
	defer rows.Close()
	var files []transcript.File
	for rows.Next() {
		var id, directory string
		if err := rows.Scan(&id, &directory); err != nil {
			return nil, err
		}
		if project != "" && !strings.Contains(strings.ToLower(directory), strings.ToLower(project)) {
			continue
		}
		files = append(files, transcript.File{Path: path + "#" + id, ID: pseudonym(id), Project: pseudonym(directory), Agent: Agent})
	}
	return files, rows.Err()
}

type assistantData struct {
	Model struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
	} `json:"model"`
	Content []json.RawMessage `json:"content"`
	Cost    *float64          `json:"cost"`
	Tokens  *struct {
		Input     int64 `json:"input"`
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		Cache     struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
}

type contentPart struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Text  string `json:"text"`
	State struct {
		Status  string          `json:"status"`
		Input   any             `json:"input"`
		Content []contentPart   `json:"content"`
		Error   json.RawMessage `json:"error"`
	} `json:"state"`
}

// Read rebuilds the request history before every assistant message of one
// session. A compaction resets the history to its summary, as OpenCode does.
func Read(file transcript.File) ([]transcript.Call, error) {
	i := strings.LastIndex(file.Path, "#")
	if i < 0 {
		return nil, fmt.Errorf("not an opencode session reference")
	}
	path, sessionID := file.Path[:i], file.Path[i+1:]
	db, err := open(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT id, type, time_created, data FROM session_message WHERE session_id = ? ORDER BY seq`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("opencode messages: %w", err)
	}
	defer rows.Close()
	var calls []transcript.Call
	var messages []transcript.Message
	for rows.Next() {
		var id, kind string
		var created int64
		var raw []byte
		if err := rows.Scan(&id, &kind, &created, &raw); err != nil {
			return nil, err
		}
		switch kind {
		case "user":
			var data struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(raw, &data) == nil && data.Text != "" {
				messages = appendUser(messages, transcript.Block{"type": "text", "text": data.Text})
			}
		case "synthetic", "system":
			// Injected notes are context, not the user's prompt; the reminder
			// wrapper keeps them from counting as a prompt boundary.
			var data struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(raw, &data) == nil && data.Text != "" {
				messages = appendUser(messages, transcript.Block{"type": "text", "text": "<system-reminder>" + data.Text + "</system-reminder>"})
			}
		case "compaction":
			var data struct {
				Summary string `json:"summary"`
				Recent  string `json:"recent"`
			}
			if json.Unmarshal(raw, &data) == nil && data.Summary != "" {
				text := strings.TrimSpace(data.Summary + "\n\n" + data.Recent)
				messages = []transcript.Message{{Role: "user", Content: []transcript.Block{{"type": "text", "text": text}}}}
			}
		case "assistant":
			var data assistantData
			if json.Unmarshal(raw, &data) != nil {
				continue
			}
			if call, ok := callFor(id, created, data, messages, sessionID); ok {
				calls = append(calls, call)
			}
			messages = appendAssistant(messages, data.Content)
		}
	}
	return calls, rows.Err()
}

func callFor(id string, created int64, data assistantData, messages []transcript.Message, sessionID string) (transcript.Call, bool) {
	if data.Tokens == nil || len(messages) == 0 || messages[len(messages)-1].Role != "user" {
		return transcript.Call{}, false
	}
	t := data.Tokens
	usage := pricing.Usage{Input: t.Input, Output: t.Output + t.Reasoning, Cache5m: t.Cache.Write, CacheRead: t.Cache.Read}
	if usage.PromptTokens() == 0 && usage.Output == 0 {
		return transcript.Call{}, false
	}
	call := transcript.Call{ID: id, Model: data.Model.ID, Provider: data.Model.ProviderID, At: time.UnixMilli(created),
		Usage: usage, Root: sessionID, Messages: share(messages)}
	if data.Cost != nil {
		call.RecordedCost = *data.Cost
		call.HasRecordedCost = true
	}
	return call, true
}

func share(messages []transcript.Message) []transcript.Message {
	out := make([]transcript.Message, len(messages))
	for i, message := range messages {
		out[i] = transcript.Message{Role: message.Role, Content: append([]transcript.Block(nil), message.Content...)}
	}
	return out
}

func appendUser(messages []transcript.Message, block transcript.Block) []transcript.Message {
	if n := len(messages); n > 0 && messages[n-1].Role == "user" {
		messages[n-1].Content = append(append([]transcript.Block(nil), messages[n-1].Content...), block)
		return messages
	}
	return append(messages, transcript.Message{Role: "user", Content: []transcript.Block{block}})
}

func appendAssistant(messages []transcript.Message, parts []json.RawMessage) []transcript.Message {
	var blocks, results []transcript.Block
	for _, raw := range parts {
		var part contentPart
		if json.Unmarshal(raw, &part) != nil {
			continue
		}
		switch part.Type {
		case "text":
			if part.Text != "" {
				blocks = append(blocks, transcript.Block{"type": "text", "text": part.Text})
			}
		case "reasoning":
			if part.Text != "" {
				blocks = append(blocks, transcript.Block{"type": "thinking", "thinking": part.Text})
			}
		case "tool":
			if part.ID == "" {
				continue
			}
			input := part.State.Input
			if input == nil {
				input = map[string]any{}
			}
			blocks = append(blocks, transcript.Block{"type": "tool_use", "id": part.ID, "name": part.Name, "input": input})
			results = append(results, toolResult(part))
		}
	}
	if len(blocks) == 0 {
		return messages
	}
	messages = append(messages, transcript.Message{Role: "assistant", Content: blocks})
	if len(results) > 0 {
		messages = append(messages, transcript.Message{Role: "user", Content: results})
	}
	return messages
}

func toolResult(part contentPart) transcript.Block {
	var texts []string
	for _, item := range part.State.Content {
		if item.Type == "text" {
			texts = append(texts, item.Text)
		}
	}
	text := strings.Join(texts, "\n")
	block := transcript.Block{"type": "tool_result", "tool_use_id": part.ID, "content": text}
	if part.State.Status == "error" {
		block["is_error"] = true
		if text == "" && len(part.State.Error) > 0 {
			var message string
			if json.Unmarshal(part.State.Error, &message) != nil {
				var structured struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(part.State.Error, &structured)
				message = structured.Message
			}
			block["content"] = message
		}
	}
	return block
}

func pseudonym(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:12]
}
