// Package transcript reads Claude Code JSONL journals without modifying them.
package transcript

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yuseferi/token-defrag/internal/jsonl"
	"github.com/yuseferi/token-defrag/internal/pricing"
)

// Block retains every message field, including thinking signatures and image data.
type Block map[string]any

// Message is one Messages-API conversation turn.
type Message struct {
	Role         string          `json:"role"`
	Content      []Block         `json:"content"`
	ClearAt      string          `json:"clear_at,omitempty"`
	OutputConfig json.RawMessage `json:"output_config,omitempty"`
	// Origin is 1 plus the message's index in the request it was read from,
	// or 0 for a message TokenDefrag created. Edited is set once its content
	// differs from that original. Live mode re-sends unedited messages with
	// their original bytes.
	Origin int  `json:"-"`
	Edited bool `json:"-"`
}

// Call is one assistant API response and its reconstructed request history.
type Call struct {
	ID       string
	Model    string
	At       time.Time
	Usage    pricing.Usage
	Messages []Message
	Root     string
	ParentID string
	// Provider is the serving provider or price namespace recorded by the reader.
	Provider string
	// RecordedCost is the agent's own cost for this call, when it records one.
	RecordedCost    float64
	HasRecordedCost bool
	// Auxiliary usage is billed but not a conversational request eligible for rewrites.
	Auxiliary bool
}

// File describes one JSONL transcript without exposing its project path.
type File struct {
	Path    string
	ID      string
	Project string
	// Agent names the harness that wrote the file.
	Agent string
}

// AgentClaude labels Claude Code transcripts.
const AgentClaude = "claude"

// entry covers journal fields needed to rebuild a parent-linked branch.
type entry struct {
	UUID       string `json:"uuid"`
	ParentUUID string `json:"parentUuid"`
	Type       string `json:"type"`
	Timestamp  string `json:"timestamp"`
	SessionID  string `json:"sessionId"`
	Message    struct {
		ID      string          `json:"id"`
		Role    string          `json:"role"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   struct {
			InputTokens   int64 `json:"input_tokens"`
			OutputTokens  int64 `json:"output_tokens"`
			CacheCreation struct {
				Five int64 `json:"ephemeral_5m_input_tokens"`
				One  int64 `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
			CacheCreationTotal int64 `json:"cache_creation_input_tokens"`
			CacheRead          int64 `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// Discover finds JSONL transcripts below root, which may itself be a file.
// File modification times are used only for the documented --since prefilter.
func Discover(root string, since *time.Time, project string) ([]File, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("transcript root: %w", err)
	}
	var paths []string
	if !info.IsDir() {
		paths = []string{root}
	} else {
		err = filepath.WalkDir(root, func(path string, item os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if item.IsDir() {
				return nil
			}
			if strings.EqualFold(filepath.Ext(item.Name()), ".jsonl") {
				paths = append(paths, path)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("discover transcripts: %w", err)
		}
	}
	sort.Strings(paths)
	files := make([]File, 0, len(paths))
	for _, path := range paths {
		stat, statErr := os.Stat(path)
		if statErr != nil {
			return nil, statErr
		}
		if since != nil && stat.ModTime().Before(*since) {
			continue
		}
		projectDir := filepath.Base(filepath.Dir(path))
		if info.IsDir() {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return nil, relErr
			}
			if i := strings.IndexRune(rel, filepath.Separator); i >= 0 {
				projectDir = rel[:i]
			}
		}
		if project != "" && !strings.Contains(strings.ToLower(projectDir), strings.ToLower(project)) {
			continue
		}
		files = append(files, File{Path: path, ID: pseudonym(strings.TrimSuffix(filepath.Base(path), ".jsonl")), Project: pseudonym(projectDir), Agent: AgentClaude})
	}
	return files, nil
}

func pseudonym(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])[:12]
}

// Read reconstructs each assistant call's actual parent chain, then normalizes
// streaming fragments. Repeated message IDs are deduplicated by the caller.
func Read(file File) ([]Call, error) {
	calls, _, err := ReadWithStats(file)
	return calls, err
}

// ReadWithStats also returns the number of oversized records skipped.
func ReadWithStats(file File) ([]Call, int, error) {
	return readWithLimit(file, jsonl.MaxLine)
}

func readWithLimit(file File, limit int) ([]Call, int, error) {
	handle, err := os.Open(file.Path)
	if err != nil {
		return nil, 0, err
	}
	defer handle.Close()
	entries := make(map[string]entry)
	var order []entry
	scanner := jsonl.NewReader(handle, limit)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var item entry
		if json.Unmarshal(line, &item) != nil || item.UUID == "" {
			continue
		}
		entries[item.UUID] = item
		order = append(order, item)
	}
	if err := scanner.Err(); err != nil {
		return nil, scanner.Skipped(), fmt.Errorf("read transcript: %w", err)
	}
	// Each journal entry is decoded once and shared by every call whose parent
	// chain contains it. Rules clone blocks before rewriting them.
	decoded := make(map[string][]Block, len(entries))
	blocksOf := func(item entry) []Block {
		blocks, ok := decoded[item.UUID]
		if !ok {
			blocks = decodeBlocks(item.Message.Content)
			decoded[item.UUID] = blocks
		}
		return blocks
	}
	var calls []Call
	seen := make(map[string]bool)
	for _, item := range order {
		if item.Type != "assistant" || item.Message.ID == "" || seen[item.Message.ID] || item.Message.Model == "<synthetic>" {
			continue
		}
		usage := item.Message.Usage
		if usage.OutputTokens == 0 && usage.InputTokens == 0 && usage.CacheCreationTotal == 0 && usage.CacheRead == 0 && usage.CacheCreation.Five+usage.CacheCreation.One == 0 {
			continue
		}
		seen[item.Message.ID] = true
		var chain []entry
		node, exists := entries[item.ParentUUID]
		for steps := 0; exists && steps < 100000; steps++ {
			chain = append(chain, node)
			node, exists = entries[node.ParentUUID]
		}
		if exists {
			return nil, scanner.Skipped(), fmt.Errorf("parent chain exceeds safety limit")
		}
		for left, right := 0, len(chain)-1; left < right; left, right = left+1, right-1 {
			chain[left], chain[right] = chain[right], chain[left]
		}
		messages := make([]Message, 0, len(chain))
		lastAssistant := ""
		for _, current := range chain {
			if current.Type != "user" && current.Type != "assistant" {
				continue
			}
			blocks := blocksOf(current)
			if len(blocks) == 0 {
				continue
			}
			role := current.Message.Role
			if role != "user" && role != "assistant" {
				role = current.Type
			}
			if len(messages) > 0 && messages[len(messages)-1].Role == role && (role == "user" || current.Message.ID == lastAssistant || current.Message.ID == "") {
				messages[len(messages)-1].Content = append(messages[len(messages)-1].Content, blocks...)
			} else {
				// Copy so later merges never write into the shared decoded slice.
				messages = append(messages, Message{Role: role, Content: append([]Block(nil), blocks...)})
			}
			if role == "assistant" {
				lastAssistant = current.Message.ID
			}
		}
		for len(messages) > 0 && messages[0].Role != "user" {
			messages = messages[1:]
		}
		if len(messages) == 0 || messages[len(messages)-1].Role != "user" {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, item.Timestamp)
		cache5m, cache1h := usage.CacheCreation.Five, usage.CacheCreation.One
		if cache5m+cache1h == 0 {
			cache5m = usage.CacheCreationTotal
		}
		root := item.UUID
		if len(chain) > 0 {
			root = chain[0].UUID
			// The first user turn plus system prompt identifies a request sequence.
			// Sidechain UUIDs are not a separate rewrite key.
		}
		calls = append(calls, Call{
			ID: item.Message.ID, Model: item.Message.Model, At: at, Root: root, ParentID: item.ParentUUID,
			Messages: messages,
			Usage:    pricing.Usage{Input: usage.InputTokens, Output: usage.OutputTokens, Cache5m: cache5m, Cache1h: cache1h, CacheRead: usage.CacheRead},
		})
	}
	return calls, scanner.Skipped(), nil
}

func decodeBlocks(raw json.RawMessage) []Block {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	var blocks []Block
	if json.Unmarshal(raw, &blocks) == nil {
		return blocks
	}
	var text string
	if json.Unmarshal(raw, &text) == nil && text != "" {
		return []Block{{"type": "text", "text": text}}
	}
	return nil
}

// ReadAll streams Claude Code files through a callback.
func ReadAll(files []File, visit func(File, Call) error) (int, map[string]int, error) {
	return ReadAllWith(files, Read, visit)
}

// ReadAllWith streams files through a callback to bound peak memory, using
// read to parse each one. The next file is parsed while the callback
// processes the current one.
func ReadAllWith(files []File, read func(File) ([]Call, error), visit func(File, Call) error) (int, map[string]int, error) {
	type parsed struct {
		calls []Call
		err   error
	}
	queue := make(chan parsed, 1)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(queue)
		for _, file := range files {
			items, err := read(file)
			select {
			case queue <- parsed{items, err}:
			case <-done:
				return
			}
		}
	}()
	calls := 0
	problems := make(map[string]int)
	for _, file := range files {
		next := <-queue
		if next.err != nil {
			problems["unreadable_transcripts"]++
			continue
		}
		for _, call := range next.calls {
			if err := visit(file, call); err != nil {
				return calls, problems, err
			}
			calls++
		}
	}
	return calls, problems, nil
}

// DiscardCloser is an io.Closer for sinks that require no resources.
type DiscardCloser struct{ io.Writer }

func (DiscardCloser) Close() error { return nil }
