package rules

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/yuseferi/token-defrag/internal/transcript"
)

// This file adapts Lightfoot's MIT-licensed extractive summary algorithm.
// Its behavior is intentionally aligned with the pinned reference, with
// TokenDefrag branding and local recovery paths. See NOTICE.

var (
	definesPattern = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?(?:default[ \t]+)?(?:pub(?:\([\pL\pN_:]+\))?[ \t]+)?(?:async[ \t]+)?(?:def|class|function|func|fn|struct|enum|trait|interface|type|const|let|var|impl)[ \t]+(?:\([^)]*\)[ \t]*)?([A-Za-z_][\pL\pN_]*)|^([A-Z][A-Z0-9_]{3,})[ \t]*[:=]`)
	pathPattern    = regexp.MustCompile(`(?:[A-Za-z]:)?[\pL\pN_.~-]*[\\/][\pL\pN_.\\/~-]+`)
)

type commandSummary struct{ command, status string }
type replySummary struct {
	request int
	text    string
}
type subagentSummary struct{ description, text string }
type errorSummary struct{ tool, text string }
type summaryData struct {
	system                         []string
	prompts                        []string
	replies                        []replySummary
	edited, read                   map[string]int
	commands                       []commandSummary
	searches                       []string
	subagents                      []subagentSummary
	errors                         []errorSummary
	todos                          []any
	other                          map[string]int
	defined                        map[string][]string
	commandPaths                   map[string]struct{}
	editedOrder, readOrder         []string
	definedOrder, commandPathOrder []string
	otherOrder                     []string
}

func collectSummary(messages []transcript.Message, boundary int) summaryData {
	calls := make(map[string]transcript.Block)
	data := summaryData{edited: map[string]int{}, read: map[string]int{}, other: map[string]int{}, defined: map[string][]string{}, commandPaths: map[string]struct{}{}}
	lastReply := ""
	for _, message := range messages[1:boundary] {
		switch message.Role {
		case "assistant":
			for _, block := range message.Content {
				switch kind(block) {
				case "text":
					if text := stringField(block, "text"); strings.TrimSpace(text) != "" {
						lastReply = text
					}
				case "tool_use":
					name := stringField(block, "name")
					input, _ := block["input"].(map[string]any)
					calls[stringField(block, "id")] = block
					kind := toolKind(name)
					path := summaryToolPath(input)
					switch {
					case kind == "edit" && path != "":
						if data.edited[path] == 0 {
							data.editedOrder = append(data.editedOrder, path)
							data.definedOrder = append(data.definedOrder, path)
						}
						data.edited[path]++
						for _, code := range inputStrings(input) {
							for _, match := range definesPattern.FindAllStringSubmatch(code, -1) {
								name := match[1]
								if name == "" {
									name = match[2]
								}
								if !contains(data.defined[path], name) {
									data.defined[path] = append(data.defined[path], name)
								}
							}
						}
					case kind == "read" && path != "":
						if data.read[path] == 0 {
							data.readOrder = append(data.readOrder, path)
						}
						data.read[path]++
					case kind == "shell":
						command := stringField(input, "command")
						data.commands = append(data.commands, commandSummary{command: command})
						for _, token := range pathPattern.FindAllString(command, -1) {
							token = strings.Trim(token, ".")
							if len([]rune(token)) >= 4 && !strings.Contains(token, "//") {
								if _, exists := data.commandPaths[token]; !exists {
									data.commandPaths[token] = struct{}{}
									data.commandPathOrder = append(data.commandPathOrder, token)
								}
							}
						}
					case kind == "search":
						data.searches = append(data.searches, searchText(name, input))
					case (name == "TodoWrite" || name == "todowrite") && isTodoList(input["todos"]):
						data.todos = input["todos"].([]any)
					case kind == "subagent":
					default:
						if data.other[name] == 0 {
							data.otherOrder = append(data.otherOrder, name)
						}
						data.other[name]++
					}
				}
			}
		case "system":
			var parts []string
			for _, block := range message.Content {
				if kind(block) == "text" {
					parts = append(parts, stringField(block, "text"))
				}
			}
			text := strings.TrimSpace(strings.Join(parts, "\n"))
			if text != "" {
				for i, existing := range data.system {
					if existing == text {
						data.system = append(data.system[:i], data.system[i+1:]...)
						break
					}
				}
				data.system = append(data.system, text)
			}
		case "user":
			if userPrompt(message) {
				if lastReply != "" {
					data.replies = append(data.replies, replySummary{request: len(data.prompts), text: lastReply})
				}
				lastReply = ""
				data.prompts = append(data.prompts, promptText(message))
			}
			for _, block := range message.Content {
				if kind(block) != "tool_result" {
					continue
				}
				call := calls[stringField(block, "tool_use_id")]
				name := stringField(call, "name")
				input, _ := call["input"].(map[string]any)
				text, _ := resultText(block)
				kind := toolKind(name)
				if kind == "subagent" {
					description := stringField(input, "description")
					if description == "" {
						description = stringField(input, "subagent_type")
						if description == "" {
							description = "subagent"
						}
					}
					data.subagents = append(data.subagents, subagentSummary{description: description, text: text})
				}
				if kind == "shell" && len(data.commands) > 0 && data.commands[len(data.commands)-1].command == stringField(input, "command") {
					data.commands[len(data.commands)-1].status = "ok"
					if boolField(block, "is_error") {
						data.commands[len(data.commands)-1].status = "error"
					}
				}
				if boolField(block, "is_error") {
					first := ""
					for _, line := range strings.Split(text, "\n") {
						if strings.TrimSpace(line) != "" {
							first = line
							break
						}
					}
					if name == "" {
						name = "tool"
					}
					data.errors = append(data.errors, errorSummary{tool: name, text: first})
				}
			}
		}
	}
	if lastReply != "" {
		data.replies = append(data.replies, replySummary{request: len(data.prompts), text: lastReply})
	}
	return data
}

func buildSummary(messages []transcript.Message, boundary, maxTokens int, digest, recoveryDir string) string {
	data := collectSummary(messages, boundary)
	header := fmt.Sprintf("[TokenDefrag: earlier turns (messages 2-%d of %d) are condensed below. The first message and everything after this summary are unchanged. Full history is stored locally at %s/history/%s.jsonl in live mode. Re-read a file before editing it if its current contents matter.]", boundary, len(messages), recoveryDir, digest)
	limits := map[string]int{"prompt": 4000, "prompt_old": 1500, "recent_prompts": 12, "middle_prompts": 10000, "reply": 2500, "replies": 40, "files": 120, "commands": 60, "subagent": 1500, "subagents": 12, "errors": 25, "defined": 25, "command_paths": 80, "system_notes": 6, "system_note": 2000}
	floors := map[string]int{"prompt": 400, "prompt_old": 120, "recent_prompts": 3, "middle_prompts": 0, "reply": 200, "replies": 4, "files": 20, "commands": 8, "subagent": 200, "subagents": 3, "errors": 5, "defined": 0, "command_paths": 0, "system_notes": 1, "system_note": 300}
	render := func() string { return renderSummary(data, header, limits) }
	text := render()
	order := []string{"subagent", "commands", "errors", "system_notes", "system_note", "command_paths", "defined", "files", "reply", "replies", "subagents", "prompt_old", "middle_prompts", "recent_prompts", "prompt"}
	for _, key := range order {
		if tokens(text) <= int64(maxTokens) {
			break
		}
		if key == "middle_prompts" {
			limits[key] = min(limits[key], len(data.prompts))
		}
		for tokens(text) > int64(maxTokens) && limits[key] > floors[key] {
			limits[key] = max(floors[key], limits[key]/2)
			text = render()
		}
	}
	return text
}

func renderSummary(data summaryData, header string, limits map[string]int) string {
	parts := []string{header}
	if len(data.system) > 0 && limits["system_notes"] > 0 {
		parts = append(parts, "## System messages in this part (verbatim, newest last)")
		for _, text := range last(data.system, limits["system_notes"]) {
			parts = append(parts, "- "+summaryClip(text, limits["system_note"]))
		}
	}
	if len(data.prompts) > 0 {
		parts = append(parts, "## The user's requests in this part (verbatim, oldest first)")
		recent := map[int]bool{0: true}
		for i := max(1, len(data.prompts)-limits["recent_prompts"]); i < len(data.prompts); i++ {
			recent[i] = true
		}
		var middle []int
		for i := range data.prompts {
			if !recent[i] {
				middle = append(middle, i)
			}
		}
		hidden := map[int]bool{}
		for _, i := range middle[:max(0, len(middle)-limits["middle_prompts"])] {
			hidden[i] = true
		}
		for i, prompt := range data.prompts {
			if hidden[i] {
				if i == minHidden(hidden) {
					parts = append(parts, fmt.Sprintf("(requests %d-%d are in the history file)", i+1, maxHidden(hidden)+1))
				}
				continue
			}
			limit := limits["prompt_old"]
			if recent[i] {
				limit = limits["prompt"]
			}
			parts = append(parts, fmt.Sprintf("%d. %s", i+1, summaryClip(prompt, limit)))
		}
	}
	if len(data.replies) > 0 {
		parts = append(parts, "## Your closing replies to those requests")
		for _, reply := range last(data.replies, limits["replies"]) {
			label := "the first message"
			if reply.request > 0 {
				label = fmt.Sprintf("request %d", reply.request)
			}
			parts = append(parts, fmt.Sprintf("- (%s) %s", label, summaryClip(reply.text, limits["reply"])))
		}
	}
	if len(data.todos) > 0 {
		parts = append(parts, "## Your todo list at that point")
		for _, item := range data.todos {
			if todo, ok := item.(map[string]any); ok {
				status := "?"
				if _, ok := todo["status"]; ok {
					status = stringField(todo, "status")
				}
				parts = append(parts, fmt.Sprintf("- [%s] %s", status, summaryClip(stringField(todo, "content"), 300)))
			}
		}
	}
	if len(data.edited) > 0 || len(data.read) > 0 {
		parts = append(parts, "## Files")
		if len(data.edited) > 0 {
			parts = append(parts, "Edited or written: "+formatCounts(data.edited, data.editedOrder, limits["files"]))
		}
		if len(data.read) > 0 {
			parts = append(parts, "Read: "+strings.Join(first(data.readOrder, limits["files"]), ", "))
		}
		if limits["defined"] > 0 {
			var definitions []string
			for _, path := range data.definedOrder {
				names := data.defined[path]
				if len(names) > 0 {
					definitions = append(definitions, fmt.Sprintf("%s: %s", path, strings.Join(names[:min(len(names), limits["defined"])], ", ")))
				}
			}
			definitions = first(definitions, limits["files"])
			if len(definitions) > 0 {
				parts = append(parts, "Names your edits defined: "+strings.Join(definitions, "; "))
			}
		}
	}
	if len(data.commandPaths) > 0 && limits["command_paths"] > 0 {
		var paths []string
		for _, path := range data.commandPathOrder {
			if data.edited[path] == 0 && data.read[path] == 0 {
				paths = append(paths, path)
			}
		}
		if len(paths) > 0 {
			parts = append(parts, "Paths used in commands: "+strings.Join(last(paths, limits["command_paths"]), ", "))
		}
	}
	if len(data.commands) > 0 {
		parts = append(parts, "## Commands run")
		shown := last(data.commands, limits["commands"])
		if len(data.commands) > len(shown) {
			parts = append(parts, fmt.Sprintf("(%d earlier commands are in the history file)", len(data.commands)-len(shown)))
		}
		for _, command := range shown {
			suffix := ""
			if command.status == "error" {
				suffix = " (failed)"
			}
			parts = append(parts, fmt.Sprintf("- `%s`%s", summaryClip(strings.ReplaceAll(command.command, "\n", " "), 200), suffix))
		}
	}
	if len(data.searches) > 0 {
		parts = append(parts, "## Searches: "+joinClipped(last(data.searches, limits["commands"]), 80))
	}
	if len(data.subagents) > 0 {
		parts = append(parts, "## Subagent reports")
		for _, agent := range last(data.subagents, limits["subagents"]) {
			parts = append(parts, fmt.Sprintf("- %s: %s", agent.description, summaryClip(agent.text, limits["subagent"])))
		}
	}
	if len(data.errors) > 0 {
		parts = append(parts, "## Errors seen")
		for _, err := range last(data.errors, limits["errors"]) {
			parts = append(parts, fmt.Sprintf("- %s: %s", err.tool, summaryClip(err.text, 240)))
		}
	}
	if len(data.other) > 0 {
		parts = append(parts, "## Other tools used: "+formatOther(data))
	}
	return strings.Join(parts, "\n")
}

func promptText(message transcript.Message) string {
	var parts []string
	for _, block := range message.Content {
		if kind(block) == "text" {
			text := strings.TrimSpace(systemReminderPattern.ReplaceAllString(stringField(block, "text"), ""))
			if text != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func toolKind(name string) string {
	switch name {
	case "Read", "NotebookRead":
		return "read"
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		return "edit"
	case "Grep", "Glob", "LS":
		return "search"
	case "Task", "Agent":
		return "subagent"
	case "Bash", "PowerShell":
		return "shell"
	default:
		return "other"
	}
}

// Claude Code's profile uses only file_path and notebook_path, in that order.
func summaryToolPath(input map[string]any) string {
	value := input["file_path"]
	if !summaryTruthy(value) {
		value = input["notebook_path"]
	}
	path, _ := value.(string)
	return path
}

func summaryTruthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return value != ""
	case bool:
		return value
	case float64:
		return value != 0
	case []any:
		return len(value) > 0
	case map[string]any:
		return len(value) > 0
	default:
		return true
	}
}

func isTodoList(value any) bool {
	_, ok := value.([]any)
	return ok
}

// summaryClip counts Unicode code points, as the reference's Python strings do.
func summaryClip(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= limit {
		return string(runes)
	}
	return strings.TrimRightFunc(string(runes[:limit]), unicode.IsSpace) + fmt.Sprintf(" … [%d more characters in the history file]", len(runes)-limit)
}

func searchText(name string, input map[string]any) string {
	if value := stringField(input, "pattern"); value != "" {
		return value
	}
	return stringField(input, "path")
}

func inputStrings(value any) []string {
	switch value := value.(type) {
	case string:
		return []string{value}
	case map[string]any:
		var out []string
		// Transcript input objects are Go maps, so their original key order is
		// unavailable. Sorting makes the summary and frozen prune deterministic.
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			out = append(out, inputStrings(value[key])...)
		}
		return out
	case []any:
		var out []string
		for _, child := range value {
			out = append(out, inputStrings(child)...)
		}
		return out
	default:
		return nil
	}
}

func formatOther(data summaryData) string {
	parts := make([]string, 0, len(data.otherOrder))
	for _, name := range data.otherOrder {
		parts = append(parts, fmt.Sprintf("%s (%dx)", name, data.other[name]))
	}
	return strings.Join(parts, ", ")
}

func formatCounts(values map[string]int, order []string, limit int) string {
	keys := first(order, limit)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		suffix := ""
		if values[key] > 1 {
			suffix = fmt.Sprintf(" (%dx)", values[key])
		}
		parts = append(parts, key+suffix)
	}
	return strings.Join(parts, ", ")
}

func joinClipped(values []string, limit int) string {
	parts := make([]string, len(values))
	for i, value := range values {
		parts[i] = summaryClip(value, limit)
	}
	return strings.Join(parts, ", ")
}
func first[T any](values []T, count int) []T {
	return values[:min(len(values), count)]
}
func last[T any](values []T, count int) []T {
	if len(values) <= count {
		return values
	}
	return values[len(values)-count:]
}
func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
func minHidden(values map[int]bool) int {
	result := int(^uint(0) >> 1)
	for value := range values {
		if value < result {
			result = value
		}
	}
	return result
}
func maxHidden(values map[int]bool) int {
	result := -1
	for value := range values {
		if value > result {
			result = value
		}
	}
	return result
}
