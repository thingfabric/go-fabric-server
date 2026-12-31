// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestAdmittedClientHoldsNoRefusalSlot: a client that found the half held
// takes a refusal slot before the upgrade; when the holder leaves before
// admit, the client is admitted and gives the slot back at once, not when its
// session ends — else each such reconnect lowered MaxRefusing by one while it
// stayed.
func TestAdmittedClientHoldsNoRefusalSlot(t *testing.T) {
	s := New(Options{Surface: matter16})
	s.started.Store(true)
	go s.poll()
	stale := &bconn{s: s, id: "stale", done: make(chan struct{})}
	s.mu.Lock()
	s.conn = stale
	s.mu.Unlock()
	beforeAdmit = func() { // the stale holder is torn down meanwhile
		s.mu.Lock()
		s.conn = nil
		s.mu.Unlock()
	}
	t.Cleanup(func() { beforeAdmit = func() {} })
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
	if _, b, err := ws.Read(t.Context()); err != nil || strings.Contains(string(b), "error_code") {
		t.Fatalf("the client was not admitted: %s %v", b, err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := s.refusing.Load(); n != 0 {
		t.Fatalf("an admitted client holds %d refusal slot(s) for its session", n)
	}
}
