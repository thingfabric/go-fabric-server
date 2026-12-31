// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestShutdownWaitsForCallsInFlight: Shutdown is a barrier — a call of
// the client in flight when it begins has ended when it returns.
func TestShutdownWaitsForCallsInFlight(t *testing.T) {
	s := New(Options{Surface: matter16})
	s.started.Store(true)
	go s.poll()
	entered, release := make(chan struct{}), make(chan struct{})
	var done atomic.Bool
	handlers["test_hold"] = func(context.Context, *Server, *call) (any, *protocol.Error) {
		close(entered)
		<-release
		done.Store(true)
		return nil, nil
	}
	t.Cleanup(func() { delete(handlers, "test_hold") })
	srv := httptest.NewServer(s)
	defer srv.Close()
	ws, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	go func() {
		for {
			if _, _, err := ws.Read(t.Context()); err != nil {
				return
			}
		}
	}()
	if err := ws.Write(t.Context(), websocket.MessageText, []byte(`{"message_id":"h","command":"test_hold"}`)); err != nil {
		t.Fatal(err)
	}
	<-entered
	go func() {
		time.Sleep(100 * time.Millisecond)
		close(release)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.Shutdown(ctx)
	if !done.Load() {
		t.Fatal("Shutdown returned while a call was in flight")
	}
}

// TestShutdownRefusesALateClient: a client past ServeHTTP's check when
// Shutdown begins is not admitted after it.
func TestShutdownRefusesALateClient(t *testing.T) {
	s := New(Options{Surface: matter16})
	s.Shutdown(context.Background())
	if _, ok := s.admit(t.Context(), &bconn{s: s, done: make(chan struct{})}, protocol.ConnOptions{}); ok {
		t.Fatal("a client was admitted after Shutdown")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		t.Fatal("a client holds the half after Shutdown")
	}
}

// TestShutdownLeavesAStalledClient: a client that reads nothing holds
// Shutdown for shutdownFlush, not for the caller's whole time, so the node's
// own stop behind it still has some.
func TestShutdownLeavesAStalledClient(t *testing.T) {
	prev := shutdownFlush
	shutdownFlush = 50 * time.Millisecond
	t.Cleanup(func() { shutdownFlush = prev })
	s := New(Options{Surface: matter16})
	s.started.Store(true)
	go s.poll()
	srv := httptest.NewServer(s)
	defer srv.Close()
	ws, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	if _, _, err := ws.Read(t.Context()); err != nil { // server_info: the client is admitted
		t.Fatal(err)
	}
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	c.send.SendReliable(make([]byte, 32<<20)) // more than a socket buffers
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	s.Shutdown(ctx)
	if ctx.Err() != nil {
		t.Fatal("Shutdown took all of the caller's time")
	}
	select {
	case <-c.done:
	default:
		t.Fatal("Shutdown returned while the client's connection was served")
	}
}
