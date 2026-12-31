// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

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

	"thingfabric.dev/go-fabric/surface"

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
	s, err := New(Options{MatterVersion: surface.Matter16, StoragePath: t.TempDir()})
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
// flight when it begins has ended when it returns.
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
// not left open on the closed connection.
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
// check when Shutdown begins is not registered after it.
func TestShutdownRefusesALateRegistration(t *testing.T) {
	s, err := New(Options{MatterVersion: surface.Matter16, StoragePath: t.TempDir()})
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
		c := s.newConn(t.Context(), ws, "")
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

// TestShutdownEndsDetachedWork: work a call detaches from its connection
// (a commissioning, resync_icd's restore) ends when Shutdown begins, so
// the barrier's wait for the call is short by construction and does not
// use up the daemon's shutdown time.
func TestShutdownEndsDetachedWork(t *testing.T) {
	site := newShutdownSite(t)
	handlers["test_detached"] = func(ctx context.Context, s *Server, _ *call) (any, *protocol.Error) {
		pctx, cancel := s.commissionContext(ctx)
		defer cancel()
		close(site.entered)
		<-pctx.Done()
		site.done.Store(true)
		return nil, nil
	}
	t.Cleanup(func() { delete(handlers, "test_detached") })
	ws, resp, err := websocket.Dial(t.Context(), site.url, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	go func() {
		for {
			if _, _, err := ws.Read(t.Context()); err != nil {
				return
			}
		}
	}()
	if err := ws.Write(t.Context(), websocket.MessageText, []byte(`{"message_id":"d","command":"test_detached"}`)); err != nil {
		t.Fatal(err)
	}
	<-site.entered
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	site.s.Shutdown(ctx)
	if took := time.Since(start); took > 3*time.Second || !site.done.Load() {
		t.Fatalf("Shutdown took %s, detached work ended: %v", took, site.done.Load())
	}
}

// TestShutdownHonoursContext: Shutdown returns within
// its context even when the cache loop it stops does not end — here a
// server marked started whose loop never ran, the state a Start that
// failed past its once-only check left before the fix.
func TestShutdownHonoursContext(t *testing.T) {
	s, err := New(Options{MatterVersion: surface.Matter16, StoragePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	s.started.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() {
		s.Shutdown(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown still blocked 5 s after a context of 200 ms")
	}
}
