package integrations

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestReleasedOpenCodePluginsUpgrade(t *testing.T) {
	for _, version := range []string{"v0.1.0", "v0.4.0"} {
		t.Run(version, func(t *testing.T) {
			for _, k := range []string{"TOKENDEFRAG_HOME", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR"} {
				t.Setenv(k, t.TempDir())
			}
			old, err := os.ReadFile(filepath.Join("testdata", "opencode-"+version+".ts.txt"))
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(OpenCodePluginDir(), "index.ts")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, old, 0o600); err != nil {
				t.Fatal(err)
			}
			if got := Inspect().OpenCode; got != "upgrade" {
				t.Fatalf("status %q", got)
			}
			if err := OpenCode([]string{"refresh"}, io.Discard); err != nil {
				t.Fatal(err)
			}
			if got := Inspect().OpenCode; got != "installed" {
				t.Fatalf("status after refresh %q", got)
			}
		})
	}
}

func TestSharedConfiguration(t *testing.T) {
	for _, k := range []string{"TOKENDEFRAG_HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME"} {
		t.Setenv(k, t.TempDir())
	}
	initial := Inspect()
	if initial.Mode != "shadow" || initial.Claude.Mode != "absent" || initial.OpenCode != "absent" {
		t.Fatal(initial)
	}
	change := func(target, action string) {
		t.Helper()
		if err := Apply(Change{Target: target, Action: action, Expected: Inspect()}); err != nil {
			t.Fatal(err)
		}
	}
	const hook = `{"hooks":{"PostToolUse":[{"matcher":"^Bash$","hooks":[{"type":"command","command":"'/bin/tokendefrag' claude-hook # tokendefrag:managed-bash-v1","timeout":5}]}]}}`
	if err := os.WriteFile(filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "settings.json"), []byte(hook), 0o600); err != nil {
		t.Fatal(err)
	}
	if Apply(Change{"claude", "live", Inspect()}) == nil {
		t.Fatal("removed hook can still be enabled")
	}
	if err := SetSharedMode("live"); err != nil {
		t.Fatal(err)
	}
	change("opencode", "install")
	if s := Inspect(); s.Mode != "live" || s.OpenCodeMode != "shadow" {
		t.Fatal("new OpenCode setup inherited another app's live mode", s)
	}
	if err := SetSharedMode("shadow"); err != nil {
		t.Fatal(err)
	}
	change("opencode", "live")
	if s := Inspect(); s.Mode != "shadow" || s.OpenCodeMode != "live" || s.Claude.Mode != "installed" {
		t.Fatal("OpenCode changed other modes", s)
	}
	if err := SetMode("off"); err != nil {
		t.Fatal(err)
	}
	paused := Inspect()
	if paused.Claude.Mode != "installed" || paused.OpenCode != "installed" || paused.Mode != "off" || paused.OpenCodeMode != "off" {
		t.Fatal(paused)
	}
	if Apply(Change{"global", "live", paused}) == nil || Apply(Change{"global", "live", initial}) != ErrConflict {
		t.Fatal("stale or paused write allowed")
	}
	change("global", "resume")
	if Inspect().OpenCodeMode != "live" {
		t.Fatal("pause lost OpenCode preference")
	}
	if err := SetSharedMode("shadow"); err != nil || Inspect().OpenCodeMode != "shadow" {
		t.Fatal("CLI live off must disable OpenCode", err)
	}
	if Inspect().Mode != "shadow" {
		t.Fatal("resume unexpectedly enabled global live")
	}
	change("claude", "uninstall")
	change("opencode", "uninstall")
	if Inspect() != initial {
		t.Fatal(Inspect())
	}
	path := filepath.Join(OpenCodePluginDir(), "index.ts")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("custom plugin"), 0o600); err != nil {
		t.Fatal(err)
	}
	if Inspect().OpenCode != "unknown" || Apply(Change{"opencode", "uninstall", Inspect()}) == nil {
		t.Fatal("unsafe plugin management")
	}
}
