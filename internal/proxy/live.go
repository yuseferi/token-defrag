package proxy

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/shadow"
	"github.com/yuseferi/token-defrag/internal/transcript"
)

// hopHeaders are connection-specific and never forwarded (RFC 9110).
var hopHeaders = []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
	"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

// liveClient never follows redirects: a redirect is returned to the agent
// rather than replaying its credentials, x-api-key included, to another host.
var liveClient = &http.Client{
	Transport:     transport,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// serveLive plans the request first, sends the condensed version when the plan
// is valid, and resends the original if the provider rejects it with a client
// error. Everything except the messages array is forwarded byte for byte.
func serveLive(w http.ResponseWriter, r *http.Request, upstream *url.URL, body []byte, engine *shadow.Engine, pending *tracker, meter func([]byte, *pricing.Usage)) {
	pending.add()
	if meter == nil {
		meter = func([]byte, *pricing.Usage) {}
	}
	plan := planRequest(engine, body)
	send := body
	rewritten := false
	if messages, ok := plan.Rewritten(); ok {
		if replaced, err := replaceMessages(body, messages); err == nil {
			send, rewritten = replaced, true
		}
	}
	response, err := forward(r, upstream, send)
	if err == nil && rewritten && response.StatusCode >= 400 && response.StatusCode < 500 && response.StatusCode != http.StatusTooManyRequests {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		_ = response.Body.Close()
		// A rejected request bills no tokens, but it is still an upstream
		// attempt; the meter sees it so nothing goes unaccounted.
		meter(send, nil)
		plan.Fallback()
		send = body
		response, err = forward(r, upstream, body)
	}
	if err != nil {
		pending.done()
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	capture := &responseCapture{ResponseWriter: w}
	header := w.Header()
	for key, values := range response.Header {
		header[key] = append([]string(nil), values...)
	}
	for _, key := range hopHeaders {
		header.Del(key)
	}
	capture.WriteHeader(response.StatusCode)
	buffer := make([]byte, 32*1024)
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			if _, writeErr := capture.Write(buffer[:n]); writeErr != nil {
				break
			}
			capture.Flush()
		}
		if readErr != nil {
			break
		}
	}
	usage := capture.usage()
	meter(send, usage)
	go func() {
		defer pending.done()
		if plan != nil {
			plan.Complete(usage, time.Now())
		}
	}()
}

func forward(r *http.Request, upstream *url.URL, body []byte) (*http.Response, error) {
	target := *upstream
	target.Path = strings.TrimRight(upstream.Path, "/") + r.URL.Path
	target.RawQuery = r.URL.RawQuery
	request, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for key, values := range r.Header {
		request.Header[key] = append([]string(nil), values...)
	}
	for _, key := range hopHeaders {
		request.Header.Del(key)
	}
	request.Header.Set("Content-Length", strconv.Itoa(len(body)))
	request.ContentLength = int64(len(body))
	request.Host = upstream.Host
	return liveClient.Do(request)
}

// replaceMessages swaps the messages array and keeps every other top-level
// field's original bytes, so system prompts and tools stay cache-identical.
func replaceMessages(body []byte, messages []transcript.Message) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(messages)
	if err != nil {
		return nil, err
	}
	fields["messages"] = encoded
	return json.Marshal(fields)
}
