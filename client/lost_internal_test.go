// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package client

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// dialScripted connects to a server that runs f after its server_info.
func dialScripted(t *testing.T, f func(ctx context.Context, ws *websocket.Conn)) *Client {
	t.Helper()
	srv := httptest.NewServer(scripted(f))
	t.Cleanup(srv.Close)
	c, err := Dial(testCtx(t), "ws"+strings.TrimPrefix(srv.URL, "http"), Options{NoListen: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestDeadlineDuringWrite: a request the server does not take in time ends the
// connection, and every call with it learns that.
func TestDeadlineDuringWrite(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	c := dialScripted(t, func(context.Context, *websocket.Conn) { <-release })
	t.Cleanup(func() { close(release) })
	other := make(chan error, 1)
	go func() { other <- c.Call(t.Context(), "other", nil, nil) }()
	for {
		c.mu.Lock()
		n := len(c.pending)
		c.mu.Unlock()
		if n == 1 && len(c.writing) == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	big := []byte(`{"message_id":"big","command":"big","args":{"x":"` + strings.Repeat("x", 32<<20) + `"}}`)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, err := c.SendRaw(ctx, "big", big)
	if !errors.Is(err, ErrClosed) || !errors.Is(err, ErrUnanswered) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the call with the deadline: %v", err)
	}
	if err := <-other; !errors.Is(err, ErrClosed) || !errors.Is(err, ErrUnanswered) {
		t.Errorf("the other call: %v", err)
	}
	if c.Err() == nil {
		t.Error("the connection is open")
	}
}

// TestSentOrNot: an error tells a request that went out from one that did not.
func TestSentOrNot(t *testing.T) {
	t.Parallel()
	c := dialScripted(t, func(ctx context.Context, ws *websocket.Conn) { _, _, _ = ws.Read(ctx) })
	if err := c.Err(); err != nil {
		t.Errorf("Err of an open connection: %v", err)
	}

	// Another request is being written: this one waits for its turn.
	c.writing <- struct{}{}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := c.Call(ctx, "late", nil, nil); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrUnanswered) || errors.Is(err, ErrClosed) {
		t.Errorf("not begun before its deadline: %v", err)
	}
	<-c.writing

	if err := c.Call(t.Context(), "commission_with_code", nil, nil); !errors.Is(err, ErrUnanswered) || !errors.Is(err, ErrClosed) {
		t.Errorf("sent, the answer lost: %v", err)
	}
	if err := c.Call(t.Context(), "commission_with_code", nil, nil); errors.Is(err, ErrUnanswered) || !errors.Is(err, ErrClosed) {
		t.Errorf("never sent: %v", err)
	}
}

// TestEventsEndWithTheConnection: a host that only reads events learns of the
// end, after the last of them, and why.
func TestEventsEndWithTheConnection(t *testing.T) {
	t.Parallel()
	c := dialScripted(t, func(ctx context.Context, ws *websocket.Conn) {
		_ = ws.Write(ctx, websocket.MessageText, []byte(`{"event":"node_removed","data":7}`))
		_ = ws.Close(websocket.StatusGoingAway, "server shutting down")
	})
	var got []string
	for ev := range c.Events() {
		got = append(got, ev.Event)
	}
	if len(got) != 1 || got[0] != "node_removed" {
		t.Errorf("events %v", got)
	}
	<-c.Done()
	if err := c.Err(); !errors.Is(err, ErrClosed) || websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Errorf("Err: %v", err)
	}
}

// TestBasicWindowOfAnOlderServer: a server that ignores basic opens an enhanced
// window, which is no basic one.
func TestBasicWindowOfAnOlderServer(t *testing.T) {
	t.Parallel()
	c := dialScripted(t, func(ctx context.Context, ws *websocket.Conn) {
		_, _, _ = ws.Read(ctx)
		_ = ws.Write(ctx, websocket.MessageText, []byte(`{"message_id":"1","result":{"setup_pin_code":12345678,"setup_manual_code":"34970112332","setup_qr_code":"MT:X"}}`))
		_, _, _ = ws.Read(ctx)
	})
	defer func() { _ = c.Close() }()
	if w, err := c.OpenBasicCommissioningWindow(t.Context(), 7, 300); err == nil || !strings.Contains(err.Error(), "enhanced") {
		t.Errorf("window %+v, error %v", w, err)
	}
}
