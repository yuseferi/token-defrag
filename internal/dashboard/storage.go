package dashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/yuseferi/token-defrag/internal/shadow"
)

func storageHandler(w http.ResponseWriter, r *http.Request) {
	clean := r.Method == http.MethodPost
	if clean {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64))
		if err != nil || r.Header.Get("Content-Type") != "application/json" || string(body) != `{"expiredOnly":true}` {
			http.Error(w, "confirmation required", 400)
			return
		}
	}
	info, err := shadow.ManagedStorage(shadow.Home(), 30*24*time.Hour, clean)
	if err != nil {
		http.Error(w, "cannot inspect storage", 500)
		return
	}
	_ = json.NewEncoder(w).Encode(info)
}
