// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

// signalHandler is a slog handler that closes ch on the first record
// whose message is msg; the rest is discarded.
type signalHandler struct {
	msg  string
	once *sync.Once
	ch   chan struct{}
}

func newSignalHandler(msg string) signalHandler {
	return signalHandler{msg: msg, once: &sync.Once{}, ch: make(chan struct{})}
}

func (h signalHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h signalHandler) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h signalHandler) WithGroup(string) slog.Handler            { return h }
func (h signalHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == h.msg {
		h.once.Do(func() { close(h.ch) })
	}
	return nil
}

// within runs f and fails the test when it does not return within d.
func within(t *testing.T, name string, d time.Duration, f func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	case <-time.After(d):
		t.Fatalf("%s did not return within %s", name, d)
	}
}

// TestBackpressureDoesNotBlockTheHalf drives the controller half into
// queued mode through a real WebSocket client that listens and then
// stops reading, as a stalled Home Assistant would: node_added frames of
// imported test nodes fill its socket. The sends that follow go through
// the outbox, whose cap reads the node count. Every further request, a
// new client, GET /health and Shutdown must still answer (SR-P1-conc-80:
// the count was read through a callback taking the server's lock, which
// every sender holds).
func TestBackpressureDoesNotBlockTheHalf(t *testing.T) {
	h := newSignalHandler("fabricserver.ws.backpressure")
	e := newEnv(t, envOptions{noDial: true, server: controllerapi.Options{Logger: slog.New(h)}})
	stalled, resp, err := websocket.Dial(e.ctx, e.url, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.CloseNow()
	stalled.SetReadLimit(64 << 20)
	if _, _, err := stalled.Read(e.ctx); err != nil { // server_info
		t.Fatal(err)
	}
	if err := stalled.Write(e.ctx, websocket.MessageText, []byte(`{"message_id":"1","command":"start_listening"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := stalled.Read(e.ctx); err != nil {
		t.Fatal(err)
	}
	// From here on the stalled client reads nothing.
	importer := e.dial(fsclient.Options{NoListen: true})
	dump := fmt.Sprintf(`{"data":{"node":{"node_id":1,"attributes":{"0/40/5":%q}}}}`, strings.Repeat("x", 256<<10))
	imp := func(i int) {
		t.Helper()
		within(t, fmt.Sprintf("import %d", i), 10*time.Second, func() error {
			ctx, cancel := context.WithTimeout(e.ctx, 8*time.Second)
			defer cancel()
			return importer.Call(ctx, "import_test_node", map[string]any{"dump": dump}, nil)
		})
	}
	queued := -1
	for i := 0; i < 400 && queued < 0; i++ {
		imp(i)
		select {
		case <-h.ch:
			queued = i
		default:
		}
	}
	if queued < 0 {
		t.Fatal("the stalled client never put the connection into queued mode")
	}
	// Queued: each node_added now goes through the outbox and its cap.
	for i := 1; i <= 5; i++ {
		imp(queued + i)
	}
	within(t, "a new client's get_nodes", 10*time.Second, func() error {
		ctx, cancel := context.WithTimeout(e.ctx, 8*time.Second)
		defer cancel()
		c, err := fsclient.Dial(ctx, e.url, fsclient.Options{NoListen: true})
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		var raw json.RawMessage
		return c.Call(ctx, "get_nodes", nil, &raw)
	})
	within(t, "GET /health", 10*time.Second, func() error {
		hc := &http.Client{Timeout: 8 * time.Second}
		r, err := hc.Get(strings.Replace(strings.TrimSuffix(e.url, "/ws"), "ws://", "http://", 1) + "/health")
		if err != nil {
			return err
		}
		return r.Body.Close()
	})
	within(t, "Shutdown", 15*time.Second, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		e.api.Shutdown(ctx)
		return nil
	})
}
