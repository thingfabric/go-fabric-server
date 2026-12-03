// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi_test

// The goroutine life cycle of the controller
// half's connections — clients that connect, listen, subscribe, call and
// go (cleanly or by dropping the socket) leave no goroutine behind.

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

// goroutineCount is the process's goroutines without the tests parked
// in t.Parallel, whose number changes with the package's other tests
// (on GOARCH=386 they start while this one runs).
func goroutineCount() int {
	n := 0
	for _, g := range strings.Split(goroutineDump(), "\n\n") {
		if !strings.Contains(g, "testing.(*T).Parallel(") {
			n++
		}
	}
	return n
}

func goroutinesSettled(base, slack int, wait time.Duration) int {
	deadline := time.Now().Add(wait)
	n := goroutineCount()
	for n > base+slack && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		n = goroutineCount()
	}
	return n
}

func goroutineDump() string {
	buf := make([]byte, 4<<20)
	return string(buf[:runtime.Stack(buf, true)])
}

// TestNoGoroutineLeakPerClient: 50 rounds of a client listening,
// reading a node, subscribing and closing, and of a client dropping its
// socket right after a subscribe_attribute.
func TestNoGoroutineLeakPerClient(t *testing.T) {
	e := newEnv(t, envOptions{server: controllerapi.Options{DisableAutoSubscription: true}})
	n := e.commission()
	time.Sleep(200 * time.Millisecond)
	base := goroutineCount()
	for range 50 {
		ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
		c, err := fsclient.Dial(ctx, e.url, fsclient.Options{})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if _, err := c.GetNode(ctx, n.NodeID); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Subscribe(ctx, n.NodeID, []string{"*/6/0"}, 0, 5); err != nil {
			t.Fatalf("subscribe: %v", err)
		}
		_ = c.Close()
		// A client that drops its socket mid-subscription, without a
		// close handshake.
		ws, resp, err := websocket.Dial(ctx, e.url, nil)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		_, _, _ = ws.Read(ctx)
		_ = ws.Write(ctx, websocket.MessageText, []byte(`{"message_id":"1","command":"start_listening"}`))
		_, _, _ = ws.Read(ctx)
		_ = ws.Write(ctx, websocket.MessageText, []byte(fmt.Sprintf(`{"message_id":"2","command":"subscribe","args":{"node_id":%d,"attribute_paths":["*/6/0"],"min_interval":0,"max_interval":5}}`, n.NodeID)))
		_ = ws.CloseNow()
		cancel()
	}
	got := goroutinesSettled(base, 5, 10*time.Second)
	if got > base+5 {
		dump := goroutineDump()
		var ours []string
		for _, g := range strings.Split(dump, "\n\n") {
			if strings.Contains(g, "go-fabric-server") {
				ours = append(ours, g)
			}
		}
		t.Fatalf("goroutines %d before, %d after 50 clients came and went; the server's:\n%s", base, got, strings.Join(ours, "\n\n"))
	}
	t.Logf("goroutines %d before, %d after", base, got)
}
