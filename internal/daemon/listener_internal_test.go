// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// serveLimited serves h as Run and serveWeb serve their handlers, under l.
func serveLimited(t *testing.T, h http.Handler, l connLimits) (addr string, logs *lockedBuffer) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	logs = &lockedBuffer{}
	srv := newHTTPServer(h)
	go func() { _ = srv.Serve(limitConns(ln, l, slog.New(slog.NewTextHandler(logs, nil)))) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String(), logs
}

func dialTCP(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	return c
}

// getOn sends one keep-alive request and returns the answer's status.
func getOn(t *testing.T, c net.Conn, extra string) (int, error) {
	t.Helper()
	if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: 127.0.0.1\r\n"+extra+"\r\n"); err != nil {
		return 0, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, resp.Body.Close()
}

// TestConnectionLimit: a connection beyond the listener's bound is closed at
// once, with one log line for many, while those within it are served; one that
// ends makes room.
func TestConnectionLimit(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	addr, logs := serveLimited(t, ok, connLimits{total: 3, perSource: 1, stall: time.Minute})
	held := make([]net.Conn, 0, 3)
	for i := range 3 {
		c := dialTCP(t, addr)
		if code, err := getOn(t, c, ""); err != nil || code != http.StatusOK {
			t.Fatalf("connection %d: %d %v", i, code, err)
		}
		held = append(held, c)
	}
	for range 5 {
		if code, err := getOn(t, dialTCP(t, addr), ""); err == nil {
			t.Fatalf("a connection beyond the bound was answered %d", code)
		}
	}
	if n := strings.Count(logs.String(), "fabricserver.http.connection_refused"); n != 1 {
		t.Fatalf("%d log lines, want one:\n%s", n, logs.String())
	}
	if code, err := getOn(t, held[0], ""); err != nil || code != http.StatusOK {
		t.Fatalf("a connection within the bound: %d %v", code, err)
	}
	_ = held[1].Close()
	eventually(t, "room after a close", func() bool {
		code, err := getOn(t, dialTCP(t, addr), "")
		return err == nil && code == http.StatusOK
	})
}

// TestConnectionShare: one address gets its share and leaves the rest to the
// others; loopback, a Unix socket's clients and a named proxy have the whole.
func TestConnectionShare(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	proxy := netip.MustParseAddr("172.30.32.2")
	count := func(l *limitListener, src netip.Addr) int {
		n := 0
		for n < 100 && l.admit(src) {
			n++
		}
		return n
	}
	fresh := func() *limitListener {
		return limitConns(ln, connLimits{total: 10, perSource: 4, shared: []netip.Addr{proxy}}, slog.New(slog.DiscardHandler))
	}
	l := fresh()
	one, two := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	if a, b := count(l, one), count(l, two); a != 4 || b != 4 {
		t.Fatalf("two addresses got %d and %d, want 4 each", a, b)
	}
	l.release(one)
	if !l.admit(one) {
		t.Fatal("no room after a release")
	}
	for name, src := range map[string]netip.Addr{"loopback": netip.MustParseAddr("127.0.0.1"), "a Unix socket": {}, "the proxy": proxy} {
		if n := count(fresh(), src); n != 10 {
			t.Errorf("%s got %d, want all 10", name, n)
		}
	}
	web := webLimits(Config{WebAdminSource: "172.30.32.2"})
	if len(web.shared) != 1 || web.shared[0] != proxy || web.total != maxConns {
		t.Fatalf("the pages' limits: %+v", web)
	}
	if api := apiLimits(Config{MaxConnections: 500}); api.total != maxConns+500 || api.perSource != maxConnsPerSource+500 {
		t.Fatalf("the API's limits do not follow --max-connections: %+v", api)
	}
}

// TestHeaderLimit: headers beyond the bound are answered 431.
func TestHeaderLimit(t *testing.T) {
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	addr, _ := serveLimited(t, ok, apiLimits(Config{}))
	if code, err := getOn(t, dialTCP(t, addr), "X-Fill: "+strings.Repeat("a", 16<<10)+"\r\n"); err != nil || code != http.StatusOK {
		t.Fatalf("16 KiB of headers: %d %v", code, err)
	}
	if code, err := getOn(t, dialTCP(t, addr), "X-Fill: "+strings.Repeat("a", 64<<10)+"\r\n"); err != nil || code != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("64 KiB of headers: %d %v", code, err)
	}
}

// TestWriteStall: a client that does not read its answer loses the
// connection; an event stream that is read, an answer that takes long to
// begin, and a WebSocket whose client pauses go on.
func TestWriteStall(t *testing.T) {
	const stall = 200 * time.Millisecond
	ended := make(chan error, 1)
	resume := make(chan struct{})
	big := bytes.Repeat([]byte("x"), 32<<20)
	mux := http.NewServeMux()
	mux.HandleFunc("/big", func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write(big)
		ended <- err
	})
	mux.HandleFunc("/late", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * stall):
		case <-r.Context().Done():
		}
		_, _ = io.WriteString(w, "late")
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ended <- c.Write(r.Context(), websocket.MessageBinary, big)
	})
	addr, _ := serveLimited(t, mux, connLimits{total: 10, perSource: 10, stall: stall})

	c := dialTCP(t, addr)
	if _, err := io.WriteString(c, "GET /big HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("an answer nobody reads ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("an answer nobody reads holds its connection")
	}

	resp, err := http.Get("http://" + addr + "/late")
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || string(b) != "late" {
		t.Fatalf("an answer that begins late: %q %v", b, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ws, wsResp, err := websocket.Dial(ctx, "ws://"+addr+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	if wsResp.Body != nil {
		_ = wsResp.Body.Close()
	}
	defer ws.CloseNow()
	ws.SetReadLimit(int64(len(big)) + 1)
	time.AfterFunc(3*stall, func() { close(resume) })
	<-resume
	if _, b, err := ws.Read(ctx); err != nil || len(b) != len(big) {
		t.Fatalf("a WebSocket read after a pause: %d bytes, %v", len(b), err)
	}
	if err := <-ended; err != nil {
		t.Fatalf("the WebSocket's write: %v", err)
	}
}

// TestWriteDeadlineSet: a deadline the handler sets is kept when it ends
// before the stall bound.
func TestWriteDeadlineSet(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := &limitedConn{Conn: a, stall: time.Hour, release: func() {}}
	if err := c.SetDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("x")); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("a write after its deadline: %v", err)
	}
}
