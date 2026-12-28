package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckUpdate(t *testing.T) {
	location := ""
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != http.MethodHead || r.URL.Path != "/latest" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		if location != "" {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		}
	}))
	defer server.Close()
	for _, tc := range []struct{ location, current, want string }{
		{"/releases/tag/v0.14.0", "0.13.0", "Update available: v0.14.0"},
		{"/releases/tag/v0.14.0", "0.13.1-0.20261228091657-2ac0e61d8182", "Update available: v0.14.0"},
		{"/releases/tag/v0.14.0", "0.14.0", "you have the latest release"},
		{"/releases/tag/v0.9.0", "0.14.0", "you have the latest release"},
		{"/releases/tag/v0.14.0", "dev", "no release number"},
		{"/releases", "0.14.0", "unexpected reply"},
		{"", "0.14.0", "unexpected reply"},
	} {
		location = tc.location
		requests = 0
		var out bytes.Buffer
		checkUpdate(server.Client(), server.URL+"/latest", tc.current, &out)
		if !strings.Contains(out.String(), tc.want) || requests != 1 {
			t.Errorf("%+v: %d requests, %q", tc, requests, out.String())
		}
	}
	server.Close()
	var out bytes.Buffer
	checkUpdate(server.Client(), server.URL+"/latest", "0.14.0", &out)
	if !strings.Contains(out.String(), "could not reach GitHub") {
		t.Error(out.String())
	}
}
