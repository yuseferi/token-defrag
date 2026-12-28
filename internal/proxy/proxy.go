// Package proxy is a loopback-only shadow proxy for the Anthropic Messages
// API. It forwards every request byte for byte, streams every response back
// unchanged, and hands a copy of each /v1/messages exchange to the shadow
// engine. Credentials and content are never stored or logged.
package proxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/yuseferi/token-defrag/internal/pricing"
	"github.com/yuseferi/token-defrag/internal/rules"
	"github.com/yuseferi/token-defrag/internal/shadow"
	"github.com/yuseferi/token-defrag/internal/transcript"
)

// transport never adds Accept-Encoding of its own, so responses reach the
// agent exactly as the upstream sent them, compressed only if it asked.
var transport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableCompression = true
	return t
}()

// DefaultUpstream is used when ANTHROPIC_BASE_URL was not already set.
const DefaultUpstream = "https://api.anthropic.com"

// maxShadowBody bounds the request copy the shadow engine may parse. Larger
// requests are forwarded untouched and not measured.
var maxShadowBody int64 = 64 << 20

// Server is a running proxy.
type Server struct {
	URL      string
	listener net.Listener
	server   *http.Server
	pending  *tracker
}

// Options configure a proxy.
type Options struct {
	Upstream string
	Engine   *shadow.Engine
	// Mode is consulted on every request so `tokendefrag off` applies at once.
	Mode func() string
	// Live sends condensed requests. It requires an engine from
	// shadow.NewLive and is used only by the paired eval.
	Live bool
	// Allow, when set, is asked with each request body before it is sent;
	// false answers 402 without contacting the upstream. The eval uses it to
	// reserve each request's worst-case cost against its budget.
	Allow func(body []byte) bool
	// Meter, when set, receives every measured request body as sent upstream
	// and the usage its response reported. The eval uses it to price backends
	// that report no cache usage.
	Meter func(sent []byte, usage *pricing.Usage)
}

// Start listens on a random loopback port.
func Start(options Options) (*Server, error) {
	upstream, err := url.Parse(options.Upstream)
	if err != nil || upstream.Scheme == "" || upstream.Host == "" {
		return nil, errors.New("invalid upstream URL")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	pending := &tracker{}
	handler := newHandler(upstream, options, listener.Addr().String(), pending)
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 30 * time.Second}
	go func() { _ = server.Serve(listener) }()
	return &Server{URL: "http://" + listener.Addr().String(), listener: listener, server: server, pending: pending}, nil
}

// Close stops accepting requests and waits briefly for shadow records.
func (s *Server) Close() error {
	err := s.server.Close()
	s.pending.wait(5 * time.Second)
	return err
}

// tracker counts shadow records still being written. Unlike a WaitGroup it
// tolerates new work arriving while Close is waiting.
type tracker struct {
	mu sync.Mutex
	n  int
}

func (t *tracker) add()  { t.mu.Lock(); t.n++; t.mu.Unlock() }
func (t *tracker) done() { t.mu.Lock(); t.n--; t.mu.Unlock() }

func (t *tracker) wait(limit time.Duration) {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		t.mu.Lock()
		n := t.n
		t.mu.Unlock()
		if n <= 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Handler returns the proxy handler for an address, for tests.
func Handler(options Options, address string) (http.Handler, error) {
	upstream, err := url.Parse(options.Upstream)
	if err != nil || upstream.Scheme == "" || upstream.Host == "" {
		return nil, errors.New("invalid upstream URL")
	}
	return newHandler(upstream, options, address, &tracker{}), nil
}

func newHandler(upstream *url.URL, options Options, address string, pending *tracker) http.Handler {
	reverse := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			setUpstreamURL(r.Out, upstream)
			// The agent's own headers, credentials included, pass unchanged.
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	allowed := map[string]bool{address: true, strings.Replace(address, "127.0.0.1", "localhost", 1): true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only the local agent may use the proxy: no other Host headers, and
		// nothing a browser could send cross-origin.
		if !allowed[r.Host] || r.Header.Get("Origin") != "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mode := shadow.ModeShadow
		if options.Mode != nil {
			mode = options.Mode()
		}
		measured := options.Engine != nil && r.Method == http.MethodPost && isMessages(r.URL.Path) && mode != shadow.ModeOff
		live := measured && (options.Live || mode == shadow.ModeLive)
		if live || options.Allow != nil {
			// Live mode needs the whole body first, to rewrite it; the eval's
			// budget guard needs it to reserve the request's worst-case cost.
			serveBuffered(w, r, upstream, reverse, options, pending, measured, live)
			return
		}
		if !measured {
			reverse.ServeHTTP(w, r)
			return
		}
		// Shadow mode streams the request upstream untouched and keeps a
		// bounded copy on the side, so measuring never delays or buffers it.
		original := r.Body
		copied := &boundedBuffer{limit: maxShadowBody}
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.TeeReader(original, copied), original}
		// Counted from the start, so Close waits for this record.
		pending.add()
		capture := &responseCapture{ResponseWriter: w}
		reverse.ServeHTTP(capture, r)
		if copied.overflow {
			pending.done()
			return
		}
		usage := capture.usage()
		body := copied.buffer.Bytes()
		if options.Meter != nil {
			options.Meter(body, usage)
		}
		go func() {
			defer pending.done()
			if plan, _ := planRequest(options.Engine, body, false); plan != nil {
				plan.Complete(usage, time.Now())
			}
		}()
	})
}

// setUpstreamURL uses the same path and query joining as ReverseProxy.SetURL.
func setUpstreamURL(request *http.Request, upstream *url.URL) {
	(&httputil.ProxyRequest{Out: request}).SetURL(upstream)
	request.Host = upstream.Host
}

// boundedBuffer keeps the first limit bytes written and notes any overflow.
type boundedBuffer struct {
	buffer   bytes.Buffer
	limit    int64
	overflow bool
}

func (b *boundedBuffer) Write(data []byte) (int, error) {
	if !b.overflow {
		if int64(b.buffer.Len()+len(data)) > b.limit {
			b.overflow = true
			b.buffer = bytes.Buffer{}
		} else {
			b.buffer.Write(data)
		}
	}
	return len(data), nil
}

// serveBuffered handles live and budgeted traffic: it reads the body, checks
// the budget, then forwards it as is or, in live mode, condensed.
func serveBuffered(w http.ResponseWriter, r *http.Request, upstream *url.URL, reverse *httputil.ReverseProxy, options Options, pending *tracker, measured, live bool) {
	original := r.Body
	body, err := io.ReadAll(io.LimitReader(original, maxShadowBody+1))
	if err != nil {
		_ = original.Close()
		http.Error(w, "could not read the request", http.StatusBadRequest)
		return
	}
	if int64(len(body)) > maxShadowBody {
		if options.Allow != nil {
			_ = original.Close()
			http.Error(w, "request too large for the eval proxy", http.StatusRequestEntityTooLarge)
			return
		}
		// Too large to plan: forward it whole and unchanged rather than fail
		// the user's request.
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(body), original), original}
		reverse.ServeHTTP(w, r)
		return
	}
	_ = original.Close()
	if options.Allow != nil && !options.Allow(body) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"budget_exceeded","message":"TokenDefrag eval budget reached"}}`)
		return
	}
	if live {
		serveLive(w, r, upstream, body, options.Engine, pending, options.Meter)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	if !measured {
		reverse.ServeHTTP(w, r)
		return
	}
	pending.add()
	capture := &responseCapture{ResponseWriter: w}
	reverse.ServeHTTP(capture, r)
	usage := capture.usage()
	if options.Meter != nil {
		options.Meter(body, usage)
	}
	go func() {
		defer pending.done()
		if plan, _ := planRequest(options.Engine, body, false); plan != nil {
			plan.Complete(usage, time.Now())
		}
	}()
}

func isMessages(path string) bool {
	return strings.HasSuffix(strings.TrimRight(path, "/"), "/v1/messages")
}

type wireRequest struct {
	Model    string            `json:"model"`
	Messages []json.RawMessage `json:"messages"`
	Metadata struct {
		UserID string `json:"user_id"`
	} `json:"metadata"`
}

// decodeBlocks reads a message's content with numbers kept as written, so a
// message that is re-sent never changes a big integer or a float's spelling.
func decodeBlocks(raw json.RawMessage) ([]transcript.Block, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var blocks []transcript.Block
	if err := decoder.Decode(&blocks); err == nil {
		return blocks, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return nil, err
	}
	return []transcript.Block{{"type": "text", "text": text}}, nil
}

// planRequest parses a copy of the request and plans it. Any failure means no
// plan; the request itself is unaffected. It also returns each message's
// original bytes, which live mode re-sends for every message it did not edit.
func planRequest(engine *shadow.Engine, body []byte, live bool) (pending *shadow.Pending, originals []json.RawMessage) {
	return planMessages(engine, body, live, nil)
}

func planMessages(engine *shadow.Engine, body []byte, live bool, native *nativeEvent) (pending *shadow.Pending, originals []json.RawMessage) {
	defer func() {
		if recover() != nil {
			pending, originals = nil, nil
		}
	}()
	var request wireRequest
	if json.Unmarshal(body, &request) != nil || len(request.Messages) == 0 {
		return nil, nil
	}
	messages := make([]transcript.Message, 0, len(request.Messages))
	for index, raw := range request.Messages {
		var message struct {
			Role         string          `json:"role"`
			Content      json.RawMessage `json:"content"`
			ClearAt      string          `json:"clear_at"`
			OutputConfig json.RawMessage `json:"output_config"`
		}
		if json.Unmarshal(raw, &message) != nil {
			return nil, nil
		}
		blocks, err := decodeBlocks(message.Content)
		if err != nil {
			return nil, nil
		}
		messages = append(messages, transcript.Message{Role: message.Role, Content: blocks,
			ClearAt: message.ClearAt, OutputConfig: message.OutputConfig, Origin: index + 1})
	}
	plan := shadow.PlanRequest{Agent: "claude", Hint: sessionHint(request.Metadata.UserID), Model: request.Model, Messages: messages, Live: live}
	if native != nil {
		plan.Native = true
		if request.Model == "" || rules.Validate(messages) != nil {
			return nil, nil
		}
		plan.Hint = "native:" + native.Session
		plan.NativeWindow, plan.NativePrevious = native.Window, native.Previous
	}
	return engine.PlanRequest(plan), request.Messages
}

// sessionHint extracts Claude Code's session UUID from metadata.user_id, so
// separate sessions with the same first prompt keep separate state.
func sessionHint(userID string) string {
	if index := strings.LastIndex(userID, "_session_"); index >= 0 {
		return userID[index+len("_session_"):]
	}
	return ""
}

// responseCapture passes every byte through and keeps only the usage fields.
type responseCapture struct {
	http.ResponseWriter
	status  int
	scanner usageScanner
}

func (c *responseCapture) WriteHeader(status int) {
	c.status = status
	c.scanner.gzip = strings.EqualFold(c.Header().Get("Content-Encoding"), "gzip")
	c.ResponseWriter.WriteHeader(status)
}

func (c *responseCapture) Write(data []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	c.scan(data)
	return c.ResponseWriter.Write(data)
}

// scan feeds the usage scanner. A scanner panic only stops measuring; it can
// never abort the response.
func (c *responseCapture) scan(data []byte) {
	if c.scanner.failed {
		return
	}
	defer func() {
		if recover() != nil {
			c.scanner.failed = true
		}
	}()
	c.scanner.feed(data)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (c *responseCapture) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (c *responseCapture) Flush() {
	if flusher, ok := c.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (c *responseCapture) usage() (usage *pricing.Usage) {
	if c.status != http.StatusOK || c.scanner.failed {
		return nil
	}
	defer func() {
		if recover() != nil {
			usage = nil
		}
	}()
	return c.scanner.usage()
}

// usageScanner reads usage from an SSE stream or a JSON body without
// retaining the response text.
type usageScanner struct {
	line    []byte
	json    bytes.Buffer
	gzip    bool
	stream  bool
	decided bool
	found   bool
	failed  bool
	value   pricing.Usage
}

type wireUsage struct {
	InputTokens   *int64 `json:"input_tokens"`
	OutputTokens  *int64 `json:"output_tokens"`
	CacheRead     *int64 `json:"cache_read_input_tokens"`
	CacheCreation *int64 `json:"cache_creation_input_tokens"`
	Split         *struct {
		FiveMinute int64 `json:"ephemeral_5m_input_tokens"`
		OneHour    int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

const maxJSONResponse = 8 << 20

func (s *usageScanner) feed(data []byte) {
	if s.gzip {
		if s.json.Len()+len(data) <= maxJSONResponse {
			s.json.Write(data)
		}
		return
	}
	if !s.decided {
		trimmed := bytes.TrimLeft(data, " \r\n\t")
		if len(trimmed) == 0 {
			return
		}
		s.decided = true
		s.stream = trimmed[0] != '{'
	}
	if !s.stream {
		if s.json.Len()+len(data) <= maxJSONResponse {
			s.json.Write(data)
		}
		return
	}
	reader := bufio.NewReader(bytes.NewReader(data))
	for {
		chunk, err := reader.ReadSlice('\n')
		s.line = append(s.line, chunk...)
		if err != nil {
			if len(s.line) > 1<<20 {
				s.line = s.line[:0]
			}
			return
		}
		s.event(bytes.TrimSpace(s.line))
		s.line = s.line[:0]
	}
}

func (s *usageScanner) event(line []byte) {
	if !bytes.HasPrefix(line, []byte("data:")) || !bytes.Contains(line, []byte(`"usage"`)) {
		return
	}
	var event struct {
		Type    string `json:"type"`
		Message struct {
			Usage wireUsage `json:"usage"`
		} `json:"message"`
		Usage wireUsage `json:"usage"`
	}
	if json.Unmarshal(bytes.TrimSpace(line[len("data:"):]), &event) != nil {
		return
	}
	switch event.Type {
	case "message_start":
		s.apply(event.Message.Usage)
	case "message_delta":
		s.apply(event.Usage)
	}
}

func (s *usageScanner) apply(u wireUsage) {
	if u.InputTokens != nil {
		s.value.Input, s.found = *u.InputTokens, true
	}
	if u.OutputTokens != nil {
		s.value.Output = *u.OutputTokens
	}
	if u.CacheRead != nil {
		s.value.CacheRead = *u.CacheRead
	}
	if u.Split != nil && u.Split.FiveMinute+u.Split.OneHour > 0 {
		s.value.Cache5m, s.value.Cache1h = u.Split.FiveMinute, u.Split.OneHour
	} else if u.CacheCreation != nil && *u.CacheCreation != s.value.Cache5m+s.value.Cache1h {
		// message_delta repeats the total without its lifetime split.
		s.value.Cache5m, s.value.Cache1h = *u.CacheCreation, 0
	}
}

func (s *usageScanner) usage() *pricing.Usage {
	if s.gzip {
		reader, err := gzip.NewReader(&s.json)
		if err != nil {
			return nil
		}
		plain, err := io.ReadAll(io.LimitReader(reader, maxJSONResponse))
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		}
		s.gzip, s.decided, s.json = false, false, bytes.Buffer{}
		s.feed(plain)
		if s.stream {
			s.feed([]byte("\n"))
		}
	}
	if !s.stream && s.json.Len() > 0 {
		var body struct {
			Usage wireUsage `json:"usage"`
		}
		if json.Unmarshal(s.json.Bytes(), &body) == nil {
			s.apply(body.Usage)
		}
	}
	if !s.found {
		return nil
	}
	value := s.value
	return &value
}
