// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// TestTestNodeInterviewBesideReads runs interview_node on a test node
// beside get_node, get_nodes and diagnostics, whose answers are encoded
// after the server's lock is released: under make race an interview
// that wrote into the node those answers hold is a data race
// (SR-P1-conc-42).
func TestTestNodeInterviewBesideReads(t *testing.T) {
	e := newEnv(t, envOptions{noDial: true})
	c := e.dial(fsclient.Options{NoListen: true})
	dump := `{"data":{"node":{"node_id":1,"last_interview":"x","attributes":{"0/40/5":"lamp"}}}}`
	if err := c.Call(e.ctx, "import_test_node", map[string]any{"dump": dump}, nil); err != nil {
		t.Fatal(err)
	}
	var nodes []struct {
		NodeID uint64 `json:"node_id"`
	}
	if err := c.Call(e.ctx, "get_nodes", nil, &nodes); err != nil || len(nodes) != 1 {
		t.Fatalf("get_nodes: %v %v", nodes, err)
	}
	id := nodes[0].NodeID
	var wg sync.WaitGroup
	calls := []struct {
		cmd  string
		args any
	}{
		{"interview_node", map[string]any{"node_id": id}},
		{"get_node", map[string]any{"node_id": id}},
		{"get_nodes", nil},
		{"diagnostics", nil},
	}
	for _, call := range calls {
		wg.Go(func() {
			for range 50 {
				var raw json.RawMessage
				if err := c.Call(e.ctx, call.cmd, call.args, &raw); err != nil {
					t.Errorf("%s: %v", call.cmd, err)
					return
				}
			}
		})
	}
	wg.Wait()
	var n struct {
		LastInterview string `json:"last_interview"`
	}
	if err := c.Call(e.ctx, "get_node", map[string]any{"node_id": id}, &n); err != nil || n.LastInterview == "x" {
		t.Fatalf("get_node after the interviews: %+v %v", n, err)
	}
}

// TestLabelChangesSerialised (SR-P4-conc-44): two label changes at once —
// the label owner's set_default_fabric_label and a page's SetFabricLabel —
// leave the store and the fabric on the same label, also with a window
// between the store and the fabric wide enough to interleave them. Before
// the changes were serialised, 27 of 200 pairs split.
func TestLabelChangesSerialised(t *testing.T) {
	e := newEnv(t, envOptions{noDial: true})
	restore := controllerapi.SetLabelStored(func() { time.Sleep(time.Duration(rand.IntN(10)) * time.Millisecond) })
	defer restore()
	for i := range 100 {
		x, y := fmt.Sprintf("X%d", i), fmt.Sprintf("Y%d", i)
		var wg sync.WaitGroup
		wg.Go(func() { _ = e.api.SetFabricLabel(e.ctx, x) })
		wg.Go(func() { _ = e.api.SetFabricLabel(e.ctx, y) })
		wg.Wait()
		if stored, fab := e.api.StoredLabel(), e.ctrl.Fabric().CurrentLabel(); stored != fab {
			t.Fatalf("round %d: server.json %q, fabric %q", i, stored, fab)
		}
	}
}

// TestTestNodeRemovedOnce (SR-P4-conc-45): two remove_node calls for one
// test node at once remove it once: one node_removed, and the other call
// answers NodeNotExists as one that came after it does.
func TestTestNodeRemovedOnce(t *testing.T) {
	e := newEnv(t, envOptions{})
	dump := `{"data":{"node":{"node_id":1,"attributes":{"0/40/5":"lamp"}}}}`
	// Both removals wait after their lookup until the other found the
	// node too (at most a second): the interleaving that removed twice.
	var (
		mu      sync.Mutex
		arrived int
		both    = make(chan struct{})
	)
	restore := controllerapi.SetTestNodeFound(func(command string) {
		if command != "remove_node" {
			return
		}
		mu.Lock()
		arrived++
		if arrived%2 == 0 {
			close(both)
			both = make(chan struct{})
			mu.Unlock()
			return
		}
		wait := both
		mu.Unlock()
		select {
		case <-wait:
		case <-time.After(time.Second):
		}
	})
	defer restore()
	type nodeID struct {
		NodeID uint64 `json:"node_id"`
	}
	ids := func() map[uint64]bool {
		var nodes []nodeID
		if err := e.client.Call(e.ctx, "get_nodes", nil, &nodes); err != nil {
			t.Fatal(err)
		}
		out := map[uint64]bool{}
		for _, n := range nodes {
			out[n.NodeID] = true
		}
		return out
	}
	for round := range 5 {
		before := ids()
		if err := e.client.Call(e.ctx, "import_test_node", map[string]any{"dump": dump}, nil); err != nil {
			t.Fatal(err)
		}
		var id uint64
		for n := range ids() {
			if !before[n] {
				id = n
			}
		}
		if id == 0 {
			t.Fatal("import_test_node added no node")
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range errs {
			wg.Go(func() { errs[i] = e.client.Call(e.ctx, "remove_node", map[string]any{"node_id": id}, nil) })
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			var perr *protocol.Error
			switch {
			case err == nil:
				ok++
			case errors.As(err, &perr) && perr.ErrorCode == protocol.NodeNotExists:
			default:
				t.Fatalf("round %d: remove_node: %v", round, err)
			}
		}
		if ok != 1 {
			t.Fatalf("round %d: %d of two concurrent remove_node calls removed the node, want 1", round, ok)
		}
		// A call after them: the events of the removals are before its answer.
		_ = ids()
		removed := 0
	drain:
		for {
			select {
			case ev := <-e.client.Events():
				if ev.Event == "node_removed" {
					removed++
				}
			case <-time.After(50 * time.Millisecond):
				break drain
			}
		}
		if removed != 1 {
			t.Fatalf("round %d: %d node_removed events, want 1", round, removed)
		}
	}
}
