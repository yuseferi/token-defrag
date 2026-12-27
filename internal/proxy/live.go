package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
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

const maxRejectionBody = 64 << 10

type failedReader struct{ err error }

func (r failedReader) Read([]byte) (int, error) { return 0, r.err }

// invalidRequest buffers a bounded error response so it can be inspected and,
// when not retried, forwarded without losing bytes or read errors. Malformed
// responses retain the historical fallback behavior.
func invalidRequest(response *http.Response) bool {
	if response.StatusCode != http.StatusBadRequest && response.StatusCode != http.StatusUnprocessableEntity {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxRejectionBody+1))
	readers := []io.Reader{bytes.NewReader(body)}
	if err != nil {
		readers = append(readers, failedReader{err})
	}
	readers = append(readers, response.Body)
	response.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(readers...), response.Body}
	if len(body) > maxRejectionBody || err != nil {
		return false
	}
	var envelope struct {
		Type  string `json:"type"`
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return true
	}
	return envelope.Type == "error" && envelope.Error.Type == "invalid_request_error"
}

// removeHopHeaders also removes every header nominated by Connection.
func removeHopHeaders(header http.Header) {
	for _, value := range header.Values("Connection") {
		for _, key := range strings.Split(value, ",") {
			header.Del(strings.TrimSpace(key))
		}
	}
	for _, key := range hopHeaders {
		header.Del(key)
	}
}

// serveLive plans the request, sends the condensed version when the plan is
// valid, and resends the original if the provider rejects it. Everything
// except the messages array is forwarded unchanged.
func serveLive(w http.ResponseWriter, r *http.Request, upstream *url.URL, body []byte, engine *shadow.Engine, pending *tracker, meter func([]byte, *pricing.Usage)) {
	pending.add()
	defer pending.done()
	if meter == nil {
		meter = func([]byte, *pricing.Usage) {}
	}
	plan, originals := planRequest(engine, body, true)
	var usage *pricing.Usage
	accepted := false
	defer func() {
		if !accepted {
			plan.Abandon()
		}
		plan.Complete(usage, time.Now())
	}()
	send := body
	rewritten := false
	if messages, ok := plan.Rewritten(); ok {
		if replaced, err := rebuild(body, originals, messages); err == nil {
			send, rewritten = replaced, true
		}
	}
	if !rewritten {
		// Anything the plan created was never sent, so forget it: the model
		// must not later see an edit to a turn it already read.
		plan.Abandon()
	}
	response, err := forward(r, upstream, send)
	if err == nil && rewritten && invalidRequest(response) {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		_ = response.Body.Close()
		// A rejected request bills no tokens, but it is still an upstream
		// attempt; the meter sees it so nothing goes unaccounted.
		meter(send, nil)
		plan.Rejected()
		send = body
		response, err = forward(r, upstream, body)
	}
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	capture := &responseCapture{ResponseWriter: w}
	header := w.Header()
	for key, values := range response.Header {
		header[key] = append([]string(nil), values...)
	}
	removeHopHeaders(header)
	capture.WriteHeader(response.StatusCode)
	// The provider may have processed the request even if its stream fails.
	accepted = response.StatusCode >= 200 && response.StatusCode < 300
	buffer := make([]byte, 32*1024)
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			if _, writeErr := capture.Write(buffer[:n]); writeErr != nil {
				// The client went away; there is nobody left to tell.
				break
			}
			capture.Flush()
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				// Abort so the client sees a failed stream, not a clean end.
				// Partial usage is not reported as if the request completed.
				meter(send, nil)
				plan.Failed("upstream_stream")
				panic(http.ErrAbortHandler)
			}
			break
		}
	}
	usage = capture.usage()
	meter(send, usage)
}

func forward(r *http.Request, upstream *url.URL, body []byte) (*http.Response, error) {
	request, err := http.NewRequestWithContext(r.Context(), r.Method, r.URL.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	// Like ReverseProxy, drop unparsable query parameters rather than
	// forwarding them, so both modes send the same URL.
	if query, err := url.ParseQuery(request.URL.RawQuery); err != nil {
		request.URL.RawQuery = query.Encode()
	}
	setUpstreamURL(request, upstream)
	for key, values := range r.Header {
		request.Header[key] = append([]string(nil), values...)
	}
	removeHopHeaders(request.Header)
	request.Header.Set("Content-Length", strconv.Itoa(len(body)))
	request.ContentLength = int64(len(body))
	return liveClient.Do(request)
}

// rebuild returns body with its messages array replaced. Every message the
// plan did not edit keeps its original bytes, every edited one is written with
// numbers and text as they were read, and the rest of the request, system
// prompt and tools included, is not touched at all.
func rebuild(body []byte, originals []json.RawMessage, messages []transcript.Message) ([]byte, error) {
	var array bytes.Buffer
	array.WriteByte('[')
	for i, message := range messages {
		if i > 0 {
			array.WriteByte(',')
		}
		if message.Origin > 0 && !message.Edited && message.Origin-1 < len(originals) {
			array.Write(originals[message.Origin-1])
			continue
		}
		var encoded bytes.Buffer
		encoder := json.NewEncoder(&encoded)
		encoder.SetEscapeHTML(false)
		// An edit to an existing message changes only its content. Preserve
		// any fields introduced by newer hosts that Message doesn't model.
		if message.Origin > 0 && message.Origin <= len(originals) {
			if err := encoder.Encode(message.Content); err != nil {
				return nil, err
			}
			edited, err := replaceField(originals[message.Origin-1], "content", bytes.TrimSpace(encoded.Bytes()))
			if err != nil {
				return nil, err
			}
			array.Write(edited)
			continue
		}
		if err := encoder.Encode(message); err != nil {
			return nil, err
		}
		array.Write(bytes.TrimSpace(encoded.Bytes()))
	}
	array.WriteByte(']')
	return replaceField(body, "messages", array.Bytes())
}

// replaceField swaps one top-level field's value and copies every other byte
// of the body as it was.
func replaceField(body []byte, name string, value []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("request is not a JSON object")
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, err
		}
		if key, _ := token.(string); key == name {
			end := int(decoder.InputOffset())
			start := end - len(raw)
			out := make([]byte, 0, len(body)-len(raw)+len(value))
			out = append(out, body[:start]...)
			out = append(out, value...)
			return append(out, body[end:]...), nil
		}
	}
	return nil, errors.New("request has no " + name)
}
