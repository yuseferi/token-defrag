// Package pi reads Pi's local session trees without modifying them.
package pi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yuseferi/token-defrag/internal/jsonl"
	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/transcript"
)

const Agent = "pi"

func DefaultDir() string {
	if h := os.Getenv("PI_CODING_AGENT_DIR"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".pi", "agent")
}
func Discover(dir string, since *time.Time, project string) ([]transcript.File, error) {
	files, err := transcript.LocalFiles(filepath.Join(dir, "sessions"), Agent, "", since)
	if err != nil {
		return nil, err
	}
	var out []transcript.File
	for _, f := range files {
		h, err := os.Open(f.Path)
		if err != nil {
			continue
		}
		s := jsonl.NewReader(h, jsonl.MaxLine)
		var cwd string
		for s.Scan() {
			var x struct {
				Type string `json:"type"`
				Cwd  string `json:"cwd"`
			}
			if json.Unmarshal(s.Bytes(), &x) == nil && x.Type == "session" {
				cwd = x.Cwd
				break
			}
		}
		h.Close()
		if project != "" && !strings.Contains(strings.ToLower(cwd), strings.ToLower(project)) {
			continue
		}
		f.Project = transcript.Hash(cwd)
		out = append(out, f)
	}
	return out, nil
}

type usage struct {
	Input   int64 `json:"input"`
	Output  int64 `json:"output"`
	Read    int64 `json:"cacheRead"`
	Write   int64 `json:"cacheWrite"`
	Write1h int64 `json:"cacheWrite1h"`
	Cost    *struct {
		Total float64 `json:"total"`
	} `json:"cost"`
}
type entry struct {
	Type, ID, ParentID, Timestamp string
	Summary                       string          `json:"summary"`
	FirstKept                     string          `json:"firstKeptEntryId"`
	TargetID                      string          `json:"targetId"`
	Replacement                   json.RawMessage `json:"replacement"`
	Content                       json.RawMessage `json:"content"`
	Provider, Model               string
	ModelID                       string `json:"modelId"`
	Usage                         *usage `json:"usage"`
	Message                       struct {
		Role, Model, Provider string
		Content               json.RawMessage `json:"content"`
		ToolCallID            string          `json:"toolCallId"`
		Usage                 *usage          `json:"usage"`
	} `json:"message"`
}

func Read(file transcript.File) ([]transcript.Call, int, error) {
	calls, missing, _, err := ReadWithStats(file)
	return calls, missing, err
}

// ReadWithStats also returns the number of oversized records skipped.
func ReadWithStats(file transcript.File) ([]transcript.Call, int, int, error) {
	return readWithLimit(file, jsonl.MaxLine)
}

func readWithLimit(file transcript.File, limit int) ([]transcript.Call, int, int, error) {
	h, err := os.Open(file.Path)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("cannot read session")
	}
	defer h.Close()
	s := jsonl.NewReader(h, limit)
	version := 1
	last := ""
	index := map[string]entry{}
	n := 0
	for s.Scan() {
		n++
		var e entry
		if json.Unmarshal(s.Bytes(), &e) != nil {
			continue
		}
		if e.Type == "session" {
			var hdr struct {
				Version int `json:"version"`
			}
			_ = json.Unmarshal(s.Bytes(), &hdr)
			if hdr.Version > 0 {
				version = hdr.Version
			}
			continue
		}
		if version == 1 && e.ID == "" {
			e.ID = fmt.Sprint(n)
			e.ParentID = last
		}
		if e.ID == "" {
			continue
		}
		index[e.ID] = e
		last = e.ID
	}
	if s.Err() != nil {
		return nil, 0, s.Skipped(), fmt.Errorf("cannot read session")
	}
	var path []entry
	seen := map[string]bool{}
	for last != "" {
		e, ok := index[last]
		if !ok || seen[last] {
			break
		}
		seen[last] = true
		path = append(path, e)
		last = e.ParentID
	}
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	var calls []transcript.Call
	missing := 0
	var model, provider string
	for i, e := range path {
		if e.Type == "model_change" {
			model = e.ModelID
			provider = e.Provider
		}
		if e.Type == "message" && e.Message.Role == "assistant" {
			model = e.Message.Model
			provider = e.Message.Provider
		}
		toolUsage := e.Type == "message" && e.Message.Role == "toolResult" && e.Message.Usage != nil
		aux := toolUsage || e.Type == "usage" || ((e.Type == "compaction" || e.Type == "branch_summary") && e.Usage != nil)
		if !aux && (e.Type != "message" || e.Message.Role != "assistant") {
			continue
		}
		u := e.Message.Usage
		if aux && !toolUsage {
			u = e.Usage
			if e.Model != "" {
				model = e.Model
				provider = e.Provider
			}
		}
		if u == nil || u.Input < 0 || u.Output < 0 || u.Read < 0 || u.Write < 0 || u.Write1h < 0 || u.Write1h > u.Write || u.Input+u.Output+u.Read+u.Write == 0 {
			missing++
			continue
		}
		messages := context(path[:i])
		if len(messages) == 0 {
			messages = []transcript.Message{{Role: "user", Content: []transcript.Block{{"type": "text", "text": ""}}}}
		}
		at, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
		c := transcript.Call{ID: file.ID + ":" + e.ID, Root: file.ID, Model: model, Provider: provider, At: at, Usage: pricing.Usage{Input: u.Input, Output: u.Output, CacheRead: u.Read, Cache5m: u.Write - u.Write1h, Cache1h: u.Write1h}, Messages: messages, Auxiliary: aux}
		if u.Cost != nil {
			c.RecordedCost = u.Cost.Total
			c.HasRecordedCost = true
		}
		calls = append(calls, c)
	}
	return calls, missing, s.Skipped(), nil
}

func context(path []entry) []transcript.Message {
	selected := path
	comp := -1
	for i, e := range path {
		if e.Type == "compaction" {
			comp = i
		}
	}
	if comp >= 0 {
		e := path[comp]
		selected = []entry{e}
		found := false
		for _, p := range path[:comp] {
			if p.ID == e.FirstKept {
				found = true
			}
			if found && !(p.Type == "message" && p.Message.Role == "system") {
				selected = append(selected, p)
			}
		}
		selected = append(selected, path[comp+1:]...)
	}
	edits := map[string]json.RawMessage{}
	for _, e := range selected {
		if e.Type == "context_edit" {
			edits[e.TargetID] = e.Replacement
		}
	}
	var out []transcript.Message
	for i, e := range selected {
		if e.Type == "compaction" && i == 0 {
			out = transcript.AddMessage(out, "user", []transcript.Block{{"type": "text", "text": e.Summary}})
			continue
		}
		if e.Type == "branch_summary" {
			out = transcript.AddMessage(out, "user", []transcript.Block{{"type": "text", "text": e.Summary}})
			continue
		}
		raw := e.Message.Content
		role := e.Message.Role
		if e.Type == "custom_message" {
			raw = e.Content
			role = "user"
		}
		if e.Type != "message" && e.Type != "custom_message" {
			continue
		}
		if replacement, ok := edits[e.ID]; ok {
			if string(replacement) == "null" {
				continue
			}
			var v struct {
				Content json.RawMessage `json:"content"`
			}
			if json.Unmarshal(replacement, &v) == nil {
				raw = v.Content
			}
		}
		switch role {
		case "user", "assistant":
			out = transcript.AddMessage(out, role, transcript.TextBlocks(raw))
		case "toolResult":
			var v any
			_ = json.Unmarshal(raw, &v)
			out = transcript.AddMessage(out, "user", []transcript.Block{{"type": "tool_result", "tool_use_id": e.Message.ToolCallID, "content": v}})
		case "custom", "hookMessage":
			out = transcript.AddMessage(out, "user", transcript.TextBlocks(raw))
		}
	}
	return out
}
