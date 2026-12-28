package proxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/shadow"
)

const maxNativeBytes = 4 << 20

var nativeSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type nativeEvent struct {
	Session  string         `json:"session"`
	Live     bool           `json:"live"`
	Receipt  string         `json:"receipt"`
	Rejected bool           `json:"rejected"`
	Usage    *pricing.Usage `json:"usage"`
	Window   int64          `json:"window"`
	Previous int64          `json:"previous"`
}

// Native handles one mod invocation over stdin. No HTTP transport is started.
// Phase one stores recovery files, but does not commit the pending edits.
// At step completion, reconstruct the plan and publish it only if it matches
// what the mod actually sent. No pending content has to be staged on disk.
func Native(engine *shadow.Engine, in io.Reader, out io.Writer) {
	if os.Getenv("TOKENDEFRAG_CLAUDE_PROXY") != "" || shadow.ReadMode() == shadow.ModeOff || !filepath.IsAbs(shadow.Home()) {
		return
	}
	const limit = maxNativeBytes + 4096
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil || len(data) > limit {
		return
	}
	header, body, ok := bytes.Cut(data, []byte{'\n'})
	var event nativeEvent
	if !ok || len(header) > 4096 || len(body) > maxNativeBytes || !jsontext.Value(body).IsValid() || json.Unmarshal(header, &event) != nil || !nativeSessionID.MatchString(event.Session) {
		return
	}
	if event.Receipt != "" {
		if err := os.MkdirAll(shadow.Home(), 0700); err != nil {
			return
		}
		f, err := os.OpenFile(filepath.Join(shadow.Home(), "native.lock"), os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return
		}
		defer f.Close()
		// The host bounds each process lifetime. Queue concurrent completions
		// rather than losing another session's usage while a save is in flight.
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX) != nil {
			return
		}
	}
	p, originals := planMessages(engine, body, event.Live, &event)
	if p == nil {
		return
	}
	defer p.Discard()
	// The body alone is not sufficient: two outstanding calls can produce
	// identical rewrites from different points in a resumed conversation.
	hash := sha256.New()
	revision := p.LoadedRevision()
	hash.Write(revision[:])
	fmt.Fprintf(hash, "%s:%t:%d:%d:", event.Session, event.Live, event.Window, event.Previous)
	hash.Write(body)
	hash.Write([]byte{0})
	var replacement []byte
	if event.Live {
		if messages, ok := p.Rewritten(); ok {
			replacement, err = rebuild(body, originals, messages)
			if err != nil || len(replacement) >= len(body) || len(replacement) > maxNativeBytes-128 {
				p.Abandon()
				replacement = nil
			}
		}
	}
	hash.Write(replacement)
	receipt := hex.EncodeToString(hash.Sum(nil))
	if event.Receipt == "" {
		// This process owns one disposable engine; do not log a speculative send.
		fmt.Fprintln(out, receipt)
		_, _ = out.Write(replacement)
		return
	}
	if receipt != event.Receipt {
		return
	}
	if event.Rejected && len(replacement) > 0 {
		p.Rejected()
	}
	p.Complete(event.Usage, time.Now())
	if event.Live {
		engine.Save()
	}
	fmt.Fprint(out, "ok")
}
