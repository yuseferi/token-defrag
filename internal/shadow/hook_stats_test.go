package shadow

import (
	"encoding/json"
	"os"
	"path/filepath"
)

func recordHook(home string, event HookEvent) {
	event.Version = 1
	data, err := json.Marshal(event)
	dir := filepath.Join(home, "stats")
	if err != nil || os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, hookLedger), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
	_ = f.Close()
}
