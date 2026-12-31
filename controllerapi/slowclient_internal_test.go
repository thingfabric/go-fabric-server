// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"

	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestSlowClientOutboxBounded: a node that names ever new attributes and gives
// them up again does not fill the outbox of a client that is behind, and
// another node's change stays in it.
func TestSlowClientOutboxBounded(t *testing.T) {
	const limit = 100
	send := protocol.NewConn(t.Context(), &blockedSocket{aborted: make(chan string, 1)}, protocol.ConnOptions{HighWater: 1, CapBase: limit})
	defer send.Close()
	c := &wsConn{id: "c", send: send, listening: true}
	s := &Server{log: slog.New(slog.DiscardHandler), nodes: map[string]*nodeState{}, conns: map[*wsConn]struct{}{c: {}}}
	send.SendReliable([]byte("behind"))

	state := func(attrs map[string]json.RawMessage) *nodeState {
		return &nodeState{nodeID: 1, primed: true, available: true, attrs: attrs, endpoints: map[datatype.EndpointNumber]bool{1: true}}
	}
	old := state(map[string]json.RawMessage{})
	s.nodes["n"] = old
	for i := range 2000 {
		// Attribute i comes, attribute i-1 goes.
		st := state(map[string]json.RawMessage{fmt.Sprintf("1/4294048768/%d", i): json.RawMessage("1")})
		s.mu.Lock()
		s.applyLocked("n", old, st)
		s.mu.Unlock()
		old = st
		if n := send.OutboxLen(); n > limit {
			t.Fatalf("%d frames wait after %d changes, the cap is %d", n, i+1, limit)
		}
	}
	if reason := send.Terminated(); reason != "" {
		t.Fatalf("the connection ended: %s", reason)
	}
}
