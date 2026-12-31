// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// nodesDump is a dump of n nodes of the given attributes.
func nodesDump(n int, attributes string) map[string]any {
	return map[string]any{"dump": `{"data":{"nodes":[` + strings.TrimSuffix(strings.Repeat(`{"attributes":{`+attributes+`}},`, n), ",") + `]}}`}
}

// manyAttributes are n attributes of small values.
func manyAttributes(n int) string {
	var b strings.Builder
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `"1/6/%d":0`, i)
	}
	return b.String()
}

// TestImportTestNodeBounds: the server keeps a bounded number of test nodes
// and bytes of them; an import past either is refused and stores none of its
// nodes, and removing nodes makes room again.
func TestImportTestNodeBounds(t *testing.T) {
	e := newEnv(t, envOptions{})
	stored := func() int {
		t.Helper()
		var nodes []json.RawMessage
		if err := e.dial(fsclient.Options{}).Call(e.ctx, "get_nodes", nil, &nodes); err != nil {
			t.Fatal(err)
		}
		return len(nodes)
	}
	importNodes := func(n int, attributes string) error {
		return e.client.Call(e.ctx, "import_test_node", nodesDump(n, attributes), nil)
	}
	wantCode(t, importNodes(1001, ""), protocol.InvalidArguments, "at most 1000 test nodes")
	if got := stored(); got != 0 {
		t.Fatalf("%d nodes stored by a refused import", got)
	}
	if err := importNodes(999, ""); err != nil {
		t.Fatal(err)
	}
	wantCode(t, importNodes(2, ""), protocol.InvalidArguments, "at most 1000 test nodes")
	if got := stored(); got != 999 {
		t.Fatalf("%d nodes stored, want 999", got)
	}
	if err := importNodes(1, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.client.Call(e.ctx, "remove_node", map[string]any{"node_id": uint64(0xFFFF_FFFE_0000_0000)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := importNodes(1, ""); err != nil {
		t.Fatalf("after a removal: %v", err)
	}

	// Bytes: a node counts what it holds, not what its text measures.
	b := newEnv(t, envOptions{})
	half := manyAttributes(700_000)
	importHalf := func() error { return b.client.Call(b.ctx, "import_test_node", nodesDump(1, half), nil) }
	for range 2 {
		if err := importHalf(); err != nil {
			t.Fatal(err)
		}
	}
	wantCode(t, importHalf(), protocol.InvalidArguments, "MiB")
}

// TestRequestElements: a request of more elements than a message to a device
// could hold is refused under its id, the largest that could is not.
func TestRequestElements(t *testing.T) {
	e := newEnv(t, envOptions{})
	commands := func(n int) map[string]any {
		return map[string]any{"node_id": 4242, "commands": json.RawMessage("[" + strings.TrimSuffix(strings.Repeat("0,", n), ",") + "]")}
	}
	wantCode(t, e.client.Call(e.ctx, "batched_device_commands", commands(70_000), nil), protocol.InvalidArguments, "at most 65536")
	wantCode(t, e.client.Call(e.ctx, "batched_device_commands", commands(60_000), nil), protocol.NodeNotExists, "")
	// The dump is one string, whatever it holds.
	if err := e.client.Call(e.ctx, "import_test_node", nodesDump(1, manyAttributes(70_000)), nil); err != nil {
		t.Fatal(err)
	}
}

// TestTestNodeReadEndsWithItsClient: a read of a test node over many wildcard
// paths ends when its client goes.
func TestTestNodeReadEndsWithItsClient(t *testing.T) {
	found := make(chan struct{}, 1)
	defer controllerapi.SetTestNodeFound(func(string) { found <- struct{}{} })()
	e := newEnv(t, envOptions{})
	if err := e.client.Call(e.ctx, "import_test_node", nodesDump(1, manyAttributes(100_000)), nil); err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 60_000)
	for i := range paths {
		paths[i] = "*/*/*"
	}
	c := e.dial(fsclient.Options{})
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	go func() {
		_ = c.Call(ctx, "read_attribute", map[string]any{"node_id": uint64(0xFFFF_FFFE_0000_0000), "attribute_path": paths}, nil)
	}()
	<-found
	_ = c.Close()
	// Every call of the connection is over once the server lets go of it.
	within(t, "the connection's end", 20*time.Second, func() error {
		for e.api.ActiveConnections() > 1 {
			time.Sleep(5 * time.Millisecond)
		}
		return nil
	})
}

// TestLoggedArgsBounded: the argument log holds the start of a long value.
func TestLoggedArgsBounded(t *testing.T) {
	var logs logBuffer
	e := newEnv(t, envOptions{server: controllerapi.Options{Logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}})
	before := len(logs.String())
	_ = e.client.Call(e.ctx, "write_attribute", map[string]any{"node_id": 4242, "attribute_path": "0/40/5", "value": strings.Repeat("x", 1<<20)}, nil)
	out := logs.String()[before:]
	if !strings.Contains(out, "attribute_path") || !strings.Contains(out, "bytes)") || len(out) > 16<<10 {
		t.Fatalf("%d bytes logged: %.300s", len(out), out)
	}
}
