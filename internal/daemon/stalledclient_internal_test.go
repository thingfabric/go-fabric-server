// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/node"
)

// stallClient connects a bridge client to run's half that sends requests and reads no
// answer, until the half's writer waits for it.
func stallClient(ctx context.Context, t *testing.T, run *liveNode) {
	t.Helper()
	if err := run.srv.Start(ctx, run.node); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(run.srv)
	t.Cleanup(srv.CloseClientConnections)
	cl := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetReadBuffer(4 << 10)
		}
		return c, err
	}}}
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), &websocket.DialOptions{HTTPClient: cl}) //nolint:bodyclose // the socket's
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	// The answer repeats the request's id, so a few of them are more than the
	// sockets' buffers hold.
	id := strings.Repeat("i", 100<<10)
	for i := range 70 {
		if err := ws.Write(ctx, websocket.MessageText, fmt.Appendf(nil, `{"message_id":"%s%d","command":"nosuch"}`, id, i)); err != nil {
			t.Fatal(err)
		}
	}
}

// TestStalledClientDoesNotSpendTheReset: a bridge client that reads nothing
// delays the end of its half by halfShutdownBudget and no more, so an erase
// and a delete reach the node's reset with their time left.
func TestStalledClientDoesNotSpendTheReset(t *testing.T) {
	savedBudget, savedReset := halfShutdownBudget, resetNode
	t.Cleanup(func() { halfShutdownBudget, resetNode = savedBudget, savedReset })
	halfShutdownBudget = 100 * time.Millisecond
	r, ctx := lifeRegistry(t)
	var left time.Duration
	resetNode = func(n *node.Node, ctx context.Context) error {
		at, _ := ctx.Deadline()
		left = time.Until(at)
		return savedReset(n, ctx)
	}
	e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	h := r.running[e.Key]
	stallClient(ctx, t, h.live())
	if err := r.erase(ctx, h); err != nil || left < eraseTimeout/2 {
		t.Errorf("the erase: %v, the reset had %v left", err, left)
	}
	stallClient(ctx, t, h.live())
	if err := r.Delete(ctx, e.Key); err != nil || left < eraseTimeout/2 {
		t.Errorf("the delete: %v, the reset had %v left", err, left)
	}
}

// TestCreateWithoutAReadableDirectory: a storage directory that does not say
// which stores are there fails the Create, and the registry goes on.
func TestCreateWithoutAReadableDirectory(t *testing.T) {
	r, ctx := lifeRegistry(t)
	dir := r.dir
	file := filepath.Join(dir, "file")
	touch(t, dir, "file")
	r.dir = file // its Stat answers "not a directory"
	done := make(chan error, 1)
	go func() {
		_, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("created")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the Create does not return")
	}
	r.mu.Lock()
	r.dir = dir
	r.mu.Unlock()
	if _, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"}); err != nil {
		t.Fatal(err)
	}
	r.stopAll(ctx)
}
