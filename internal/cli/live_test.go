package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/integrations"
	opencodeplugin "github.com/yuseferi/token-defrag/plugins/opencode"
)

func TestClaudeRunsThroughShadowProxyAndKeepsExitCode(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is required for the mock claude")
	}
	home := t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", home)
	var forwarded []byte
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"m","usage":{"input_tokens":4,"cache_creation_input_tokens":100,"output_tokens":7}}`)
	}))
	defer api.Close()
	t.Setenv("ANTHROPIC_BASE_URL", api.URL)
	body := `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"synthetic"}]}`
	script := filepath.Join(t.TempDir(), "claude")
	mock := "#!/bin/sh\n" +
		"case \"$ANTHROPIC_BASE_URL\" in http://127.0.0.1:*) ;; *) exit 9;; esac\n" +
		"[ \"$TOKENDEFRAG_CLAUDE_PROXY\" = 1 ] || exit 6\n" +
		"curl -s -o /dev/null -X POST \"$ANTHROPIC_BASE_URL/v1/messages\" -H 'content-type: application/json' -H 'x-api-key: sk-mock' -d '" + body + "' || exit 8\n" +
		"[ \"$1\" = \"--print\" ] || exit 7\n" +
		"exit 3\n"
	if err := os.WriteFile(script, []byte(mock), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOKENDEFRAG_CLAUDE", script)
	var stderr bytes.Buffer
	if code := runClaude([]string{"--print"}, &stderr); code != 3 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	if string(forwarded) != body {
		t.Fatalf("request changed: %s", forwarded)
	}
	var stdout bytes.Buffer
	if code := Main([]string{"stats", "--since", "0d"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Claude Code · 1 sessions · 1 requests") {
		t.Fatalf("stats: %d %s", code, stdout.String())
	}
	stdout.Reset()
	if code := Main([]string{"stats", "--json"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), `"tokendefrag.stats.v1"`) {
		t.Fatalf("stats json: %s", stdout.String())
	}
}

func TestOffBypassesTheProxy(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if Main([]string{"off"}, &stdout, &stderr) != 0 {
		t.Fatal("off failed")
	}
	script := filepath.Join(t.TempDir(), "claude")
	t.Setenv("ANTHROPIC_BASE_URL", "")
	_ = os.WriteFile(script, []byte("#!/bin/sh\n[ -z \"$ANTHROPIC_BASE_URL\" ] && exit 0\nexit 5\n"), 0o755)
	t.Setenv("TOKENDEFRAG_CLAUDE", script)
	if code := runClaude(nil, &stderr); code != 0 {
		t.Fatalf("off mode still set a proxy: %d", code)
	}
	if Main([]string{"on"}, &stdout, &stderr) != 0 {
		t.Fatal("on failed")
	}
}

func TestStableBinaryPrefersTheLinkOnPath(t *testing.T) {
	root := t.TempDir()
	versioned := filepath.Join(root, "Caskroom", "tokendefrag", "1.0.0", "tokendefrag")
	bin := filepath.Join(root, "bin")
	for _, dir := range []string{filepath.Dir(versioned), bin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(versioned, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, "tokendefrag")
	if err := os.Symlink(versioned, link); err != nil {
		t.Fatal(err)
	}
	resolved, _ := filepath.EvalSymlinks(versioned)

	t.Setenv("PATH", bin)
	if got := integrations.StableBinary(versioned); got != link {
		t.Fatalf("the upgrade-stable link must win: %s", got)
	}
	// Another tokendefrag on PATH is not this binary.
	other := filepath.Join(root, "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "tokendefrag"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", other)
	if got := integrations.StableBinary(versioned); got != resolved {
		t.Fatalf("a different binary on PATH must be ignored: %s", got)
	}
}

func TestOpenCodeRefreshOnlyRewritesAnInstalledPlugin(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	plugin := filepath.Join(config, "opencode", "plugins", "tokendefrag", "index.ts")
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"opencode", "refresh"}, &stdout, &stderr); code != 0 {
		t.Fatalf("refresh without a plugin must succeed: %s", stderr.String())
	}
	if _, err := os.Stat(plugin); !os.IsNotExist(err) {
		t.Fatal("refresh must not install the plugin")
	}
	if err := os.MkdirAll(filepath.Dir(plugin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plugin, []byte(strings.Replace(opencodeplugin.Source, `defaultBinary = "tokendefrag"`, `defaultBinary = "/old/Caskroom/tokendefrag/0.1.0/tokendefrag"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := Main([]string{"opencode", "refresh"}, &stdout, &stderr); code != 0 {
		t.Fatalf("refresh: %s", stderr.String())
	}
	data, err := os.ReadFile(plugin)
	if err != nil || strings.Contains(string(data), "/old/") || !strings.Contains(string(data), `id: "tokendefrag"`) || !strings.Contains(stdout.String(), "Refreshed the TokenDefrag") {
		t.Fatalf("refresh must rewrite the installed plugin: %v\n%s", err, stdout.String())
	}
}

func TestOpenCodeInstallWritesPluginWithBinaryPath(t *testing.T) {
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"opencode", "install"}, &stdout, &stderr); code != 0 {
		t.Fatalf("install: %s", stderr.String())
	}
	data, err := os.ReadFile(filepath.Join(config, "opencode", "plugins", "tokendefrag", "index.ts"))
	if err != nil || !strings.Contains(string(data), `id: "tokendefrag"`) || strings.Contains(string(data), `defaultBinary = "tokendefrag"`) {
		t.Fatalf("plugin not written with an absolute binary: %v", err)
	}
	if code := Main([]string{"opencode", "uninstall"}, &stdout, &stderr); code != 0 {
		t.Fatal("uninstall failed")
	}
	if _, err := os.Stat(filepath.Join(config, "opencode", "plugins", "tokendefrag")); !os.IsNotExist(err) {
		t.Fatal("plugin directory left behind")
	}
}
