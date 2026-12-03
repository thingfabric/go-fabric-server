// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi_test

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
)

// TestNoGoroutineLeakPerClient (a standing guard of the phase-2 review):
// 30 rounds of a client that comes and goes, a second client refused
// beside it and a client that drops its socket mid-request leave the
// half's goroutine count where it was. It counts this repository's
// goroutines only (SR-P3-test-09), as controllerapi's sibling does.
func TestNoGoroutineLeakPerClient(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	if _, err := e.host.Declare(e.ctx, doc(declaration)); err != nil {
		t.Fatal(err)
	}
	_ = e.host.Close()
	waitUntil(t, 5*time.Second, func() bool { return !e.br.HasClient() }, "the closed host dropped")
	base := serverGoroutines()
	for i := range 30 {
		ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
		// The half lets the previous round's client go asynchronously.
		var b *fsclient.Bridge
		for j := 0; ; j++ {
			var err error
			if b, err = fsclient.DialBridge(ctx, e.base+"/bridge", fsclient.Options{}); err == nil {
				break
			}
			if j > 250 {
				cancel()
				t.Fatalf("round %d: %v", i, err)
			}
			time.Sleep(20 * time.Millisecond)
		}
		// The earlier rounds' refusals end with a closing handshake of up
		// to about 10 s; beyond MaxRefusing of them the half answers 503
		// before the upgrade (SR-P2-bound-140), so wait for a free slot.
		for k := 0; ; k++ {
			_, err := fsclient.DialBridge(ctx, e.base+"/bridge", fsclient.Options{})
			if err != nil && strings.Contains(err.Error(), "one bridge client") {
				break
			}
			if err == nil || !strings.Contains(err.Error(), "503") || k > 400 {
				t.Fatalf("second client: %v", err)
			}
			time.Sleep(25 * time.Millisecond)
		}
		if _, err := b.NodeInfo(ctx); err != nil {
			t.Fatal(err)
		}
		_ = b.Close()
		// The next one drops its socket right after a request.
		var ws *websocket.Conn
		for j := 0; ; j++ {
			c, resp, err := websocket.Dial(ctx, e.base+"/bridge", nil)
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			if err != nil {
				if strings.Contains(err.Error(), "503") && j <= 400 {
					time.Sleep(25 * time.Millisecond)
					continue
				}
				t.Fatal(err)
			}
			_, first, _ := c.Read(ctx)
			if !strings.Contains(string(first), "error_code") {
				ws = c
				break
			}
			_ = c.CloseNow()
			if j > 50 {
				t.Fatal("the half still holds the previous client")
			}
			time.Sleep(20 * time.Millisecond)
		}
		_ = ws.Write(ctx, websocket.MessageText, []byte(`{"message_id":"1","command":"start_listening"}`))
		_ = ws.Write(ctx, websocket.MessageText, []byte(`{"message_id":"2","command":"node_info"}`))
		_ = ws.CloseNow()
		cancel()
	}
	deadline := time.Now().Add(10 * time.Second)
	got := serverGoroutines()
	for got > base+5 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		got = serverGoroutines()
	}
	if got > base+5 {
		t.Fatalf("goroutines %d before, %d after:\n%s", base, got, goroutineDump())
	}
}

// serverGoroutines counts the goroutines running this repository's code
// (the bridge half, the protocol connection, the client package), not
// go-fabric's — the node's and the controller's are their life cycle, and
// ending during the rounds they would hide a small leak of the half — nor
// the test's own frames or the tests parked in t.Parallel. It is the
// counter of controllerapi's TestNoGoroutineLeakPerClient (98cd3f7,
// a519418), copied: the two are separate test packages.
func serverGoroutines() int {
	n := 0
	for _, g := range strings.Split(goroutineDump(), "\n\n") {
		if !strings.Contains(g, "thingfabric.dev/go-fabric-server/") || strings.Contains(g, "testing.(*T).Parallel(") {
			continue
		}
		if strings.Contains(g, "go-fabric-server/bridgeapi_test.") && !strings.Contains(g, "go-fabric-server/client.") {
			continue // the test goroutine itself
		}
		n++
	}
	return n
}

func goroutineDump() string {
	buf := make([]byte, 4<<20)
	return string(buf[:runtime.Stack(buf, true)])
}
