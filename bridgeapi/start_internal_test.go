// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestNodeCommandsBeforeTheNode: a command that needs the node and finds
// none answers NodeNotReady, not a recovered nil dereference: Start stores the
// node before it sets started.
func TestNodeCommandsBeforeTheNode(t *testing.T) {
	s := New(Options{Surface: matter16})
	for _, cmd := range []string{"declare", "remove", "forget", "pairing_codes", "open_pairing_window", "close_pairing_window", "node_info", "surface"} {
		_, err := s.dispatch(context.Background(), &call{req: protocol.Request{Command: cmd, Args: json.RawMessage(`{"devices":[],"device":"x"}`)}})
		if err == nil || err.ErrorCode != protocol.NodeNotReady {
			t.Fatalf("%s without a node: %+v", cmd, err)
		}
	}
}

// TestStartNeedsTheVersion: a server without its node's Matter version, or with
// one go-fabric does not serve, does not start.
func TestStartNeedsTheVersion(t *testing.T) {
	n := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}}).AddDevice(fabrictest.Topology{}).Node()
	for v, want := range map[surface.Version]error{"": surface.ErrNoVersion, "9.9": surface.ErrUnsupportedVersion} {
		if err := New(Options{Surface: surface.Policies{Version: v}}).Start(t.Context(), n); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", v, err, want)
		}
	}
}
