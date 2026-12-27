package integrations

import (
	"os"
	"path/filepath"
	"testing"
)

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
	change("claude", "shadow")
	change("claude", "live")
	change("opencode", "install")
	if err := SetMode("off"); err != nil {
		t.Fatal(err)
	}
	paused := Inspect()
	if paused.Claude.Mode != "live" || paused.OpenCode != "installed" || paused.Mode != "off" {
		t.Fatal(paused)
	}
	if Apply(Change{"global", "live", paused}) == nil || Apply(Change{"global", "live", initial}) != ErrConflict {
		t.Fatal("stale or paused write allowed")
	}
	change("global", "resume")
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
