package dashboard

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// Browsers open spare connections that never send a request.
func TestRunStopsWithAnUnusedConnectionOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, 0, false, "test", w) }()
	buf := make([]byte, 512)
	n, err := r.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, r) }()
	_, link, _ := strings.Cut(string(buf[:n]), "http://")
	host, _, _ := strings.Cut(link, "/")
	var conns []net.Conn
	for range 2 {
		c, err := net.Dial("tcp", host)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns = append(conns, c)
	}
	// Connections are accepted in order, so a reply on the second one means the
	// server already holds the unused first one.
	if _, err := io.WriteString(conns[1], "GET / HTTP/1.1\r\nHost: "+host+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := conns[1].Read(buf); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("an unused connection delayed the shutdown")
	}
}
