// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// TestConnectionCap: /ws serves at most Options.MaxConnections clients at
// once; one more is refused with 503 before the upgrade, naming the cap,
// and a slot freed by a client that leaves is served again.
func TestConnectionCap(t *testing.T) {
	e := newEnv(t, envOptions{server: controllerapi.Options{MaxConnections: 1}})
	ws, resp, err := websocket.Dial(e.ctx, e.url, nil)
	if err == nil {
		_ = ws.CloseNow()
		t.Fatal("a second client is served beyond the cap")
	}
	if resp == nil {
		t.Fatalf("a second client: %v, no response", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("a second client: %v, status %d", err, resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "at most 1") {
		t.Fatalf("the refusal does not name the cap: %q", body)
	}
	_ = e.client.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, err := fsclient.Dial(e.ctx, e.url, fsclient.Options{})
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the freed slot is not served: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// heapInUse is the live heap after two collections.
func heapInUse() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// TestQueuedRequestsWithinBudget (the /ws half): requests that wait (here
// commission_on_network on a discovery that finds nothing) hold their args, a
// copy of the frame, until they return; the connection's request budget stops
// the reader, so the heap they hold stays within the budget plus the frame the
// reader holds. Before the budget 16 frames of 4 MiB held 64 MiB (one frame
// each).
func TestQueuedRequestsWithinBudget(t *testing.T) {
	const (
		frame  = 4 << 20
		budget = 8 << 20
		n      = 16
	)
	e := newEnv(t, envOptions{server: controllerapi.Options{Conn: protocol.ConnOptions{RequestBudget: budget}}})
	pad := strings.Repeat("A", frame)
	frames := make([][]byte, n)
	for i := range frames {
		frames[i] = fmt.Appendf(nil, `{"message_id":"q%d","command":"commission_on_network","args":{"setup_pin_code":20202021,"filter_type":2,"filter":4000,"discovery_timeout_s":30,"pad":"%s"}}`, i, pad)
	}
	base := heapInUse()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := range frames {
		wg.Go(func() { _, _ = e.client.SendRaw(ctx, fmt.Sprintf("q%d", i), frames[i]) })
	}
	time.Sleep(time.Second)
	// The bound: the budget, the frame the reader holds, a decode's
	// second copy of one frame, and slack for the run (the race
	// detector's runs measured 21 MiB).
	const limit = int64(budget + 2*frame + 8<<20)
	// The requests hold what they hold for the 30 s of their discovery; a
	// slow machine may still be reading and decoding after the first second.
	held := heapInUse() - base
	for deadline := time.Now().Add(10 * time.Second); held > limit && time.Now().Before(deadline); held = heapInUse() - base {
		time.Sleep(100 * time.Millisecond)
	}
	// The requests' end closes the client's connection, which ends the
	// calls waiting on the discovery.
	cancel()
	wg.Wait()
	runtime.KeepAlive(frames)
	if held > limit {
		t.Fatalf("%d commission_on_network requests of %d MiB waiting: heap %d MiB above the baseline, want at most %d MiB (budget %d MiB + two frames + slack)", n, frame>>20, held>>20, limit>>20, budget>>20)
	}
	t.Logf("%d commission_on_network requests of %d MiB waiting: heap %d MiB above the baseline", n, frame>>20, held>>20)
}
