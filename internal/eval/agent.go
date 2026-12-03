package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Agent runs one task's prompts inside a working copy, sending its model
// requests to baseURL.
type Agent interface {
	Name() string
	Run(ctx context.Context, task Task, workdir, baseURL string, log io.Writer) error
}

// ProviderError means the model API refused requests for a reason a rerun
// cannot fix at once: a usage limit, a spent budget, or rejected credentials.
// Such a run says nothing about TokenDefrag, so it is never scored.
type ProviderError struct {
	Status  int
	Message string
}

func (e *ProviderError) Error() string {
	return fmt.Sprintf("the model API refused requests (HTTP %d): %s", e.Status, e.Message)
}

var apiErrorStatus = regexp.MustCompile(`"api_error_status":\s*(\d{3})`)
var apiErrorResult = regexp.MustCompile(`"result":\s*"(API Error[^"]*)"`)

// providerError recognises Claude Code's report of a refused request.
func providerError(output []byte) error {
	match := apiErrorStatus.FindSubmatch(output)
	if match == nil {
		return nil
	}
	status, _ := strconv.Atoi(string(match[1]))
	switch status {
	case http.StatusTooManyRequests, http.StatusPaymentRequired, http.StatusUnauthorized, http.StatusForbidden:
		message := "request rejected"
		if text := apiErrorResult.FindSubmatch(output); text != nil {
			message = string(text[1])
		}
		return &ProviderError{Status: status, Message: message}
	}
	return nil
}

// maxToolOutput mirrors Claude Code's cap on shell output.
const maxToolOutput = 30000

// ScriptedAgent is a minimal agent loop for the mock API: it sends the
// conversation, runs each tool_use as a shell command in the working copy,
// and answers with the output, like a real coding agent does.
type ScriptedAgent struct{}

// Name identifies the agent in reports.
func (ScriptedAgent) Name() string { return "scripted" }

// mockSystem stands in for a real agent's system prompt and tool definitions,
// which every request carries.
var mockSystem = strings.Repeat("You are a careful coding agent working in a sandbox. Use the Bash tool to inspect and change files. ", 120)

// Run plays every prompt in order, each to completion.
func (ScriptedAgent) Run(ctx context.Context, task Task, workdir, baseURL string, log io.Writer) error {
	var messages []map[string]any
	client := &http.Client{Timeout: 2 * time.Minute}
	for _, prompt := range task.Prompts {
		messages = append(messages, map[string]any{"role": "user", "content": prompt})
		for turn := 0; ; turn++ {
			if turn >= task.MaxTurns {
				return fmt.Errorf("max turns reached")
			}
			body, _ := json.Marshal(map[string]any{"model": MockModel, "max_tokens": 4096, "system": mockSystem, "messages": messages})
			request, _ := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/v1/messages", bytes.NewReader(body))
			request.Header.Set("content-type", "application/json")
			request.Header.Set("x-api-key", "mock")
			response, err := client.Do(request)
			if err != nil {
				return err
			}
			data, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode != http.StatusOK {
				switch response.StatusCode {
				case http.StatusTooManyRequests, http.StatusPaymentRequired, http.StatusUnauthorized, http.StatusForbidden:
					return &ProviderError{Status: response.StatusCode, Message: strings.TrimSpace(string(data))}
				}
				return fmt.Errorf("model request failed: %s", response.Status)
			}
			var reply struct {
				Content []map[string]any `json:"content"`
			}
			if err := json.Unmarshal(data, &reply); err != nil {
				return err
			}
			messages = append(messages, map[string]any{"role": "assistant", "content": reply.Content})
			var results []any
			for _, block := range reply.Content {
				if block["type"] != "tool_use" {
					continue
				}
				input, _ := block["input"].(map[string]any)
				command, _ := input["command"].(string)
				output, failed := runShell(ctx, task, workdir, command)
				fmt.Fprintf(log, "$ %s\n", command)
				results = append(results, map[string]any{"type": "tool_result", "tool_use_id": block["id"], "content": output, "is_error": failed})
			}
			if len(results) == 0 {
				break
			}
			messages = append(messages, map[string]any{"role": "user", "content": results})
		}
	}
	return nil
}

func runShell(ctx context.Context, task Task, workdir, command string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	cmd.Dir = workdir
	// Task commands get only what a build needs, never a credential. A working
	// copy is not an OS sandbox: run only tasks you trust.
	cmd.Env = append(taskEnv(), "TASK_DIR="+task.Dir)
	output, err := cmd.CombinedOutput()
	return clamp(string(output)), err != nil
}

func clamp(text string) string {
	if len(text) <= maxToolOutput {
		return text
	}
	head, tail := text[:maxToolOutput/2], text[len(text)-maxToolOutput/2:]
	omitted := strings.Count(text[maxToolOutput/2:len(text)-maxToolOutput/2], "\n")
	return head + fmt.Sprintf("\n\n... [%d lines truncated] ...\n\n", omitted) + tail
}

// ClaudeAgent runs Claude Code headless. Each run gets its own config
// directory, so no saved login, settings, or history is used, and it
// authenticates only with the API key given to the eval.
type ClaudeAgent struct {
	Binary string
	APIKey string
	// AuthToken is sent as a bearer token (ANTHROPIC_AUTH_TOKEN) instead of
	// an API key, as gateways such as OpenCode Go expect.
	AuthToken string
	Model     string
}

// Name identifies the agent in reports.
func (a ClaudeAgent) Name() string { return "claude" }

// Run sends the first prompt with `claude -p`, then each later prompt with
// `--continue`, so later prompts extend the same conversation.
func (a ClaudeAgent) Run(ctx context.Context, task Task, workdir, baseURL string, log io.Writer) error {
	binary := a.Binary
	if binary == "" {
		binary = "claude"
	}
	config := filepath.Join(filepath.Dir(workdir), "claude-config")
	if err := os.MkdirAll(config, 0o700); err != nil {
		return err
	}
	for i, prompt := range task.Prompts {
		args := []string{"-p", prompt, "--output-format", "json", "--max-turns", fmt.Sprint(task.MaxTurns), "--permission-mode", "bypassPermissions"}
		if a.Model != "" {
			args = append(args, "--model", a.Model)
		}
		if i > 0 {
			args = append(args, "--continue")
		}
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = workdir
		cmd.Env = append(cleanEnv(), "ANTHROPIC_BASE_URL="+baseURL,
			"CLAUDE_CONFIG_DIR="+config, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "TASK_DIR="+task.Dir)
		if a.AuthToken != "" {
			cmd.Env = append(cmd.Env, envEntry("ANTHROPIC_AUTH_TOKEN", a.AuthToken))
		} else {
			cmd.Env = append(cmd.Env, envEntry("ANTHROPIC_API_KEY", a.APIKey))
		}
		if a.Model != "" {
			// Background requests (titles, summaries) use the same model, so a
			// local backend that serves only one model can answer all of them.
			cmd.Env = append(cmd.Env, "ANTHROPIC_DEFAULT_HAIKU_MODEL="+a.Model, "ANTHROPIC_DEFAULT_SONNET_MODEL="+a.Model, "ANTHROPIC_DEFAULT_OPUS_MODEL="+a.Model)
		}
		var captured bytes.Buffer
		cmd.Stdout, cmd.Stderr = io.MultiWriter(log, &captured), log
		err := cmd.Run()
		if refused := providerError(captured.Bytes()); refused != nil {
			return refused
		}
		if err != nil {
			return fmt.Errorf("claude prompt %d: %w", i+1, err)
		}
	}
	return nil
}

// envEntry formats one KEY=value environment entry.
func envEntry(name, value string) string { return name + "=" + value }

// taskEnvNames are the only variables setup, check, and scripted commands see.
var taskEnvNames = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "LANG", "LC_ALL", "TERM",
	"GOPATH", "GOCACHE", "GOMODCACHE", "GOTOOLCHAIN", "GOFLAGS", "GOROOT"}

func taskEnv() []string {
	var out []string
	for _, name := range taskEnvNames {
		if value, ok := os.LookupEnv(name); ok {
			out = append(out, name+"="+value)
		}
	}
	return out
}

// cleanEnv limits Claude Code and its tools to the variables needed to run.
// The eval explicitly adds its own routing, configuration, and credential.
func cleanEnv() []string {
	allowed := make(map[string]bool, len(taskEnvNames))
	for _, name := range taskEnvNames {
		allowed[name] = true
	}
	for _, name := range []string{
		"TEMP", "TMP", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME",
		"XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "XDG_DATA_DIRS", "XDG_CONFIG_DIRS",
		"NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR",
		"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
	} {
		allowed[name] = true
	}
	var out []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if allowed[name] || strings.HasPrefix(name, "LC_") {
			out = append(out, entry)
		}
	}
	return out
}
