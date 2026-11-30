package transcript

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// LocalFiles discovers only matching files and never exposes filesystem errors.
func LocalFiles(root, agent, prefix string, since *time.Time) ([]File, error) {
	if _, err := os.Stat(root); err != nil {
		return nil, fmt.Errorf("cannot read session directory")
	}
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), prefix) && strings.HasSuffix(entry.Name(), ".jsonl") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("cannot discover sessions")
	}
	sort.Strings(paths)
	var files []File
	for _, path := range paths {
		st, err := os.Stat(path)
		if err != nil || (since != nil && st.ModTime().Before(*since)) {
			continue
		}
		files = append(files, File{Path: path, ID: Hash(agent + ":" + path), Agent: agent})
	}
	return files, nil
}

// Hash returns a pseudonym for an internal identifier.
func Hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:])[:12] }

// AddMessage merges consecutive turns while keeping previously shared calls immutable.
func AddMessage(messages []Message, role string, blocks []Block) []Message {
	if len(blocks) == 0 {
		return messages
	}
	if len(messages) > 0 && messages[len(messages)-1].Role == role {
		last := len(messages) - 1
		messages = append([]Message(nil), messages...)
		messages[last].Content = append(append([]Block(nil), messages[last].Content...), blocks...)
		return messages
	}
	return append(messages, Message{Role: role, Content: blocks})
}

// TextBlocks converts a string or text block array into message blocks.
func TextBlocks(raw json.RawMessage) []Block {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if text != "" {
			return []Block{{"type": "text", "text": text}}
		}
		return nil
	}
	var parts []struct {
		Type      string `json:"type"`
		Text      string `json:"text"`
		Thinking  string `json:"thinking"`
		ID        string `json:"id"`
		Name      string `json:"name"`
		Arguments any    `json:"arguments"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	var out []Block
	for _, p := range parts {
		switch p.Type {
		case "text", "input_text", "output_text":
			if p.Text != "" {
				out = append(out, Block{"type": "text", "text": p.Text})
			}
		case "thinking":
			if p.Thinking != "" {
				out = append(out, Block{"type": "thinking", "thinking": p.Thinking})
			}
		case "toolCall":
			if p.ID != "" {
				out = append(out, Block{"type": "tool_use", "id": p.ID, "name": p.Name, "input": p.Arguments})
			}
		}
	}
	return out
}
