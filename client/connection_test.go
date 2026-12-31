// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
)

// TestDialErrorsNameNoToken: the error of a failed dial names the address and
// keeps its cause, and nothing of the query, the user or the fragment.
func TestDialErrorsNameNoToken(t *testing.T) {
	const secret = "marker-4711"
	ctx := testCtx(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close() // nobody listens there now
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	for _, url := range []string{
		"ws://" + addr + "/ws?token=" + secret,
		"ws://user:" + secret + "@" + addr + "/ws#" + secret,
		"ws" + strings.TrimPrefix(plain.URL, "http") + "/ws?token=" + secret,
		"ws://127.0.0.1:port/ws?token=" + secret,
		"ws://h\x7f/ws?token=" + secret,
		"ftp://127.0.0.1/ws?token=" + secret,
	} {
		_, err := Dial(ctx, url, Options{})
		_, berr := DialBridge(ctx, url, Options{Node: "n"})
		for _, err := range []error{err, berr} {
			if err == nil {
				t.Fatalf("%q was dialled", url)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the error of %q quotes the token: %v", url, err)
			}
		}
	}
	if _, err := Dial(ctx, "ws://"+addr+"/ws?token="+secret, Options{}); !strings.Contains(err.Error(), addr+"/ws") ||
		(!errors.Is(err, syscall.ECONNREFUSED) && !strings.Contains(err.Error(), "refused")) {
		t.Errorf("the error lost the address or the cause: %v", err)
	}
}

// TestDialFollowsNoRedirect: a server that redirects the handshake ends the
// dial, and the address it names is not asked, with the package's client and
// with a caller's; a caller's own redirect policy is kept.
func TestDialFollowsNoRedirect(t *testing.T) {
	ctx := testCtx(t)
	var asked atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer target.Close()
	first := httptest.NewServer(http.RedirectHandler(target.URL+"/ws", http.StatusFound))
	defer first.Close()
	url := "ws" + strings.TrimPrefix(first.URL, "http") + "/ws"
	for name, hc := range map[string]*http.Client{"no client": nil, "a caller's client": {Timeout: 20 * time.Second}} {
		if _, err := Dial(ctx, url, Options{Token: "tok", HTTPClient: hc}); err == nil || !strings.Contains(err.Error(), "302") {
			t.Errorf("%s: %v, want the redirect as the error", name, err)
		}
		if n := asked.Load(); n != 0 {
			t.Errorf("%s: the redirect's address got %d requests", name, n)
		}
	}
	own := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
	if _, err := Dial(ctx, url, Options{HTTPClient: own}); err == nil || asked.Load() != 1 {
		t.Errorf("a caller's CheckRedirect was not asked: %v, %d requests", err, asked.Load())
	}
}

// TestEventBytesBounded: the events waiting for the program are bounded in
// bytes as well; taking them makes room again.
func TestEventBytesBounded(t *testing.T) {
	c := &Client{events: make(chan Event, 1024)}
	big := Event{Event: "e", Data: make([]byte, MaxEventBytes/4)}
	for range 7 {
		c.push(big)
	}
	if len(c.events) != 4 || c.Dropped() != 3 {
		t.Fatalf("%d waiting, %d dropped; want 4 and 3", len(c.events), c.Dropped())
	}
	<-c.Events()
	<-c.Events()
	for range 3 {
		c.push(big)
	}
	if len(c.events) != 4 || c.Dropped() != 4 {
		t.Fatalf("after two were taken %d waiting, %d dropped; want 4 and 4", len(c.events), c.Dropped())
	}
	for len(c.events) > 0 {
		<-c.Events()
	}
	c.push(Event{Data: make([]byte, MaxEventBytes)})
	if len(c.events) != 1 || c.waitingBytes != MaxEventBytes || len(c.waiting) != 1 {
		t.Fatalf("the largest event into an empty channel: %d waiting, %d bytes in %d entries", len(c.events), c.waitingBytes, len(c.waiting))
	}
}

// scripted serves one WebSocket with f after the server_info.
func scripted(f func(ctx context.Context, ws *websocket.Conn)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.CloseNow() }()
		if ws.Write(r.Context(), websocket.MessageText, []byte(serverInfo)) == nil {
			f(r.Context(), ws)
		}
	})
}

// TestMalformedAnswerEndsCalls: a frame that is no message of the protocol
// ends the connection, and a call without a deadline with it.
func TestMalformedAnswerEndsCalls(t *testing.T) {
	for _, answer := range []string{`{"message_id":"1","error_code":"5"}`, `not json`, `[1]`} {
		srv := httptest.NewServer(scripted(func(ctx context.Context, ws *websocket.Conn) {
			if _, _, err := ws.Read(ctx); err == nil {
				_ = ws.Write(ctx, websocket.MessageText, []byte(answer))
				_, _, _ = ws.Read(ctx)
			}
		}))
		c, err := Dial(testCtx(t), "ws"+strings.TrimPrefix(srv.URL, "http"), Options{NoListen: true})
		if err != nil {
			t.Fatal(err)
		}
		got := make(chan error, 1)
		go func() { got <- c.Call(context.WithoutCancel(t.Context()), "get_nodes", nil, nil) }()
		select {
		case err := <-got:
			if !errors.Is(err, ErrClosed) || !errors.Is(err, errMalformed) {
				t.Errorf("%s: %v", answer, err)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: the call still waits", answer)
		}
		<-c.Done()
		srv.Close()
	}
}

// pipeListener accepts in-memory connections, on which a synctest bubble's
// clock runs.
type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error   { close(l.done); return nil }
func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

// TestSilentServerEndsTheConnection: a server that sends nothing for
// maxSilence ends the connection and its calls; one that only pings keeps it.
func TestSilentServerEndsTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const pings = 20
		lastPing := make(chan time.Time, 1)
		l := &pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
		srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: scripted(func(_ context.Context, ws *websocket.Conn) {
			ctx := ws.CloseRead(context.WithoutCancel(t.Context()))
			for range pings {
				time.Sleep(maxSilence / 2)
				if err := ws.Ping(ctx); err != nil {
					t.Errorf("ping: %v", err)
				}
			}
			lastPing <- time.Now()
			<-ctx.Done() // silent from here on
		})}
		served := make(chan struct{})
		go func() { defer close(served); _ = srv.Serve(l) }()
		hc := &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			a, b := net.Pipe()
			l.conns <- b
			return a, nil
		}}}
		c, err := Dial(t.Context(), "ws://pipe/ws", Options{NoListen: true, HTTPClient: hc})
		if err != nil {
			t.Fatal(err)
		}
		// The scripted server reads the frames and answers none: its
		// CloseRead ends the connection on a data frame, so the call is only
		// waiting, not sent.
		ch := make(chan frame, 1)
		c.mu.Lock()
		c.pending["x"] = ch
		c.mu.Unlock()
		<-c.Done()
		if took := time.Since(<-lastPing); took < maxSilence-time.Second || took > maxSilence+time.Second {
			t.Errorf("ended %s after the last ping, want %s", took, maxSilence)
		}
		if _, ok := <-ch; ok {
			t.Error("the waiting call got an answer")
		}
		if _, err := c.CallRaw(t.Context(), "get_nodes", nil); !errors.Is(err, ErrClosed) || !errors.Is(err, errSilent) {
			t.Errorf("a call after the end: %v", err)
		}
		_ = c.Close()
		_ = srv.Close()
		<-served
	})
}
