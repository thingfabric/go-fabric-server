// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi_test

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

	"thingfabric.dev/go-fabric-server/bridgeapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// lastGauge records the latest value of one gauge.
type lastGauge struct {
	name string
	mu   sync.Mutex
	last int64
}

func (g *lastGauge) Counter(context.Context, string, int64, ...slog.Attr) {}

func (g *lastGauge) Gauge(_ context.Context, name string, v int64, _ ...slog.Attr) {
	if name != g.name {
		return
	}
	g.mu.Lock()
	g.last = v
	g.mu.Unlock()
}

func (g *lastGauge) value() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last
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

// dialListening dials the bridge half with a raw WebSocket once the
// previous client is gone (a busy refusal is retried), reads server_info
// and sends start_listening without reading its answer.
func (e *env) dialListening() *websocket.Conn {
	e.t.Helper()
	for range 100 {
		c, resp, err := websocket.Dial(e.ctx, e.base+"/bridge", nil)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err != nil {
			e.t.Fatal(err)
		}
		c.SetReadLimit(64 << 20)
		_, first, err := c.Read(e.ctx)
		if err == nil && !strings.Contains(string(first), `"error_code"`) {
			if err := c.Write(e.ctx, websocket.MessageText, []byte(`{"message_id":"L","command":"start_listening"}`)); err != nil {
				e.t.Fatal(err)
			}
			return c
		}
		c.CloseNow()
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatal("the bridge half stayed busy")
	return nil
}

// TestBackpressureDoesNotBlockTheHalf drives the bridge half into queued
// mode through a real WebSocket client that listens and then stops
// reading — any client of /bridge can: it sends node_info requests and
// leaves their answers in the socket. An event then goes through the
// outbox, whose cap reads the device count. GET /health and Shutdown
// must still answer (the count is read without the server's lock, which every
// sender holds).
func TestBackpressureDoesNotBlockTheHalf(t *testing.T) {
	g := &lastGauge{name: protocol.MetricQueuedBytes}
	const mark = 4096
	// No ceiling on the replies: a request that waits for a slow half lets it
	// answer thousands at once, and the client is to stay.
	e := newEnv(t, bridgeapi.Options{Metrics: g, Conn: protocol.ConnOptions{HighWater: mark, HighWaterCeiling: mark, ReplyCeiling: 1 << 30}})
	devs := make([]string, 0, 100)
	for i := range 100 {
		devs = append(devs, fmt.Sprintf(`{"key":"light-%03d","type":"OnOffLight","name":"light number %03d"}`, i, i))
	}
	if _, err := e.host.Declare(e.ctx, json.RawMessage(`{"devices":[`+strings.Join(devs, ",")+`]}`)); err != nil {
		t.Fatal(err)
	}
	_ = e.host.Close()
	stalled := e.dialListening()
	defer stalled.CloseNow()
	// The answers pile up in flight once the socket stopped taking them:
	// far more than the mark means the connection is queued for good. The
	// requests go out beside the check, since one of them waits as soon as the
	// half stops reading.
	requests := make(chan error, 1)
	go func() {
		for i := 0; ; i++ {
			if err := stalled.Write(e.ctx, websocket.MessageText, fmt.Appendf(nil, `{"message_id":"%d","command":"node_info"}`, i)); err != nil {
				requests <- fmt.Errorf("request %d: %w", i, err)
				return
			}
		}
	}()
	for deadline := time.After(60 * time.Second); g.value() <= 64*mark; {
		select {
		case err := <-requests:
			t.Fatal(err)
		case <-deadline:
			t.Fatal("not queued after a minute")
		case <-time.After(time.Millisecond):
		}
	}
	// Queued: a window transition's event goes through the outbox.
	n := e.dev.Node()
	within(t, "a window transition", 10*time.Second, func() error {
		if err := n.CloseWindow(e.ctx); err != nil {
			return err
		}
		return n.OpenOwnWindow(e.ctx, 0)
	})
	within(t, "GET /health", 10*time.Second, func() error {
		hc := &http.Client{Timeout: 8 * time.Second}
		r, err := hc.Get(strings.Replace(e.base, "ws://", "http://", 1) + "/health")
		if err != nil {
			return err
		}
		return r.Body.Close()
	})
	within(t, "Shutdown", 15*time.Second, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		e.br.Shutdown(ctx)
		return nil
	})
}
