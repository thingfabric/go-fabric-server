// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi_test

import (
	"encoding/json"
	"sync"
	"testing"

	fsclient "thingfabric.dev/go-fabric-server/client"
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
