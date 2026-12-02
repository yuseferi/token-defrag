package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yuseferi/token-defrag/internal/shadow"
	piplugin "github.com/yuseferi/token-defrag/plugins/pi"
)

func TestPiLauncher(t *testing.T) {
	tests := []struct {
		name, global, inherited, expected string
		args, forwarded                   []string
		off                               bool
	}{
		{"default ignores inherited live and global live", shadow.ModeLive, "live", "shadow", []string{"--model", "a b"}, []string{"--model", "a b"}, false},
		{"explicit shadow", shadow.ModeLive, "live", "shadow", []string{"--shadow", "-p", "hello"}, []string{"-p", "hello"}, false},
		{"explicit live", shadow.ModeShadow, "shadow", "live", []string{"--live", "--", "--model", "foo"}, []string{"--model", "foo"}, false},
		{"separator forwards a mode flag", shadow.ModeShadow, "live", "shadow", []string{"--", "--live", "x"}, []string{"--live", "x"}, false},
		{"last leading mode wins", shadow.ModeShadow, "shadow", "shadow", []string{"--live", "--shadow", "-p"}, []string{"-p"}, false},
		{"off bypasses even explicit live", shadow.ModeOff, "live", "live", []string{"--live", "--", "--model", "foo"}, []string{"--model", "foo"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, bin, tmp := t.TempDir(), t.TempDir(), t.TempDir()
			t.Setenv("TOKENDEFRAG_HOME", home)
			t.Setenv("TMPDIR", tmp)
			t.Setenv("PATH", bin)
			t.Setenv("TOKENDEFRAG_BIN", "old-global-binary")
			t.Setenv("TOKENDEFRAG_PI_MODE", tt.inherited)
			t.Setenv("PI_KEEP", "keep me")
			argsFile := filepath.Join(home, "args")
			envFile := filepath.Join(home, "env")
			sourceFile := filepath.Join(home, "source")
			t.Setenv("PI_ARGS_FILE", argsFile)
			t.Setenv("PI_ENV_FILE", envFile)
			t.Setenv("PI_SOURCE_FILE", sourceFile)
			if !tt.off {
				t.Setenv("PI_CAPTURE", "1")
			} else {
				t.Setenv("PI_CAPTURE", "")
			}
			if err := shadow.WriteMode(tt.global); err != nil {
				t.Fatal(err)
			}
			script := "#!/bin/sh\n" +
				"printf '%s\\n' \"$@\" > \"$PI_ARGS_FILE\"\n" +
				"printf '%s\\n' \"$TOKENDEFRAG_PI_MODE\" \"$TOKENDEFRAG_BIN\" \"$PI_KEEP\" > \"$PI_ENV_FILE\"\n" +
				"if [ -n \"$PI_CAPTURE\" ]; then [ \"$1\" = -e ] || exit 90; /bin/cp \"$2\" \"$PI_SOURCE_FILE\" || exit 91; fi\n" +
				"exit 23\n"
			if err := os.WriteFile(filepath.Join(bin, "pi"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			if code := Main(append([]string{"pi"}, tt.args...), &stdout, &stderr); code != 23 {
				t.Fatalf("exit %d, stderr %s", code, stderr.String())
			}
			argsData, err := os.ReadFile(argsFile)
			if err != nil {
				t.Fatal(err)
			}
			actualArgs := strings.Split(strings.TrimSuffix(string(argsData), "\n"), "\n")
			if !tt.off {
				if len(actualArgs) < 2 || actualArgs[0] != "-e" || !filepath.IsAbs(actualArgs[1]) {
					t.Fatalf("missing absolute extension path: %q", actualArgs)
				}
				if _, err := os.Stat(filepath.Dir(actualArgs[1])); !os.IsNotExist(err) {
					t.Fatalf("staged directory not removed: %v", err)
				}
				actualArgs = actualArgs[2:]
				source, err := os.ReadFile(sourceFile)
				if err != nil || string(source) != piplugin.Source {
					t.Fatalf("staged source differs from embedded source: %v", err)
				}
			} else if _, err := os.Stat(sourceFile); !os.IsNotExist(err) {
				t.Fatalf("off unexpectedly loaded extension: %v", err)
			}
			if !reflect.DeepEqual(actualArgs, tt.forwarded) {
				t.Fatalf("forwarded args = %q, want %q", actualArgs, tt.forwarded)
			}
			envData, err := os.ReadFile(envFile)
			if err != nil {
				t.Fatal(err)
			}
			binary := "old-global-binary"
			if !tt.off {
				binary, err = os.Executable()
				if err != nil {
					t.Fatal(err)
				}
			}
			if want := tt.expected + "\n" + binary + "\nkeep me\n"; string(envData) != want {
				t.Fatalf("child env = %q, want %q", envData, want)
			}
			entries, err := os.ReadDir(tmp)
			if err != nil || len(entries) != 0 {
				t.Fatalf("temporary files remain: %v %v", entries, err)
			}
		})
	}
}

func TestPiCleanupOnStartFailure(t *testing.T) {
	bin, tmp := t.TempDir(), t.TempDir()
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	t.Setenv("PATH", bin)
	t.Setenv("TMPDIR", tmp)
	// LookPath succeeds but Start fails because the interpreter doesn't exist.
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/no/such/interpreter\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := runPi(nil, &stderr); code != 1 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	entries, err := os.ReadDir(tmp)
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary files remain: %v %v", entries, err)
	}
}

func TestPiMissingAndSignalExit(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("TOKENDEFRAG_HOME", t.TempDir())
	var stderr bytes.Buffer
	if code := runPi(nil, &stderr); code != 127 {
		t.Fatalf("missing pi exit %d", code)
	}
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\nkill -TERM $$\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := runPi(nil, &stderr); code != 143 {
		t.Fatalf("signaled pi exit %d, stderr %s", code, stderr.String())
	}
}
