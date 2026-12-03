// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-server/protocol"
)

// shutdownSite is a server without a controller, started for its
// connections only, behind an httptest server; hold is a command that
// waits for release and, before it answers, registers a subscription
// as subscribe does once go-fabric's Subscribe returned.
type shutdownSite struct {
	s       *Server
	url     string
	entered chan struct{}
	release chan struct{}
	done    atomic.Bool
	late    *ownedSub
}

func newShutdownSite(t *testing.T) *shutdownSite {
	t.Helper()
	s, err := New(Options{StoragePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	s.started.Store(true)
	go s.loop()
	site := &shutdownSite{s: s, entered: make(chan struct{}), release: make(chan struct{})}
	prev, had := handlers["test_hold"]
	handlers["test_hold"] = func(_ context.Context, _ *Server, c *call) (any, *protocol.Error) {
		close(site.entered)
		<-site.release
		o := &ownedSub{conn: c.conn, nodeID: 1, opened: true, key: subKey{node: 1, id: 7}}
		c.conn.mu.Lock()
		c.conn.subs[o.key] = o
		c.conn.mu.Unlock()
		site.late = o
		site.done.Store(true)
		return nil, nil
	}
	t.Cleanup(func() {
		if had {
			handlers["test_hold"] = prev
		} else {
			delete(handlers, "test_hold")
		}
	})
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	site.url = "ws" + strings.TrimPrefix(srv.URL, "http")
	return site
}

// hold connects a client and sends test_hold; it returns once the
// handler runs.
func (site *shutdownSite) hold(t *testing.T) *websocket.Conn {
	t.Helper()
	ctx := t.Context()
	ws, resp, err := websocket.Dial(ctx, site.url, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	go func() { // keep reading: server_info, then the close
		for {
			if _, _, err := ws.Read(ctx); err != nil {
				return
			}
		}
	}()
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"message_id":"h","command":"test_hold"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-site.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("test_hold did not run")
	}
	return ws
}

// TestShutdownWaitsForCallsInFlight: Shutdown is a barrier — a call in
// flight when it begins has ended when it returns (SR-P1-conc-41).
func TestShutdownWaitsForCallsInFlight(t *testing.T) {
	site := newShutdownSite(t)
	site.hold(t)
	go func() {
		time.Sleep(100 * time.Millisecond)
		close(site.release)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	site.s.Shutdown(ctx)
	if !site.done.Load() {
		t.Fatal("Shutdown returned while a call was in flight")
	}
}

// TestShutdownClosesALateSubscription: a subscription a call registers
// after Shutdown gave up waiting for it is closed once the call ended,
// not left open on the closed connection (SR-P1-conc-41).
func TestShutdownClosesALateSubscription(t *testing.T) {
	site := newShutdownSite(t)
	site.hold(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	site.s.Shutdown(ctx)
	close(site.release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if site.done.Load() {
			site.late.mu.Lock()
			ended := site.late.ended
			site.late.mu.Unlock()
			if ended {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the subscription registered after Shutdown stays open")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestShutdownRefusesALateRegistration: a connection past ServeHTTP's
// check when Shutdown begins is not registered after it (SR-P1-conc-08,
// folded into SR-P1-conc-41).
func TestShutdownRefusesALateRegistration(t *testing.T) {
	s, err := New(Options{StoragePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var registered atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		s.Shutdown(context.Background()) // between the check and the registration
		c := s.newConn(ws)
		s.mu.Lock()
		registered.Store(len(s.conns) > 0)
		s.mu.Unlock()
		if c != nil {
			c.close(context.Background(), websocket.StatusNormalClosure, "")
			return
		}
		_ = ws.Close(websocket.StatusGoingAway, "")
	}))
	defer srv.Close()
	ws, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	_, _, _ = ws.Read(t.Context())
	if registered.Load() {
		t.Fatal("a connection was registered after Shutdown")
	}
}
