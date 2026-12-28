// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"encoding/json"
	"testing"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestNodeCommandsBeforeTheNode: a command that needs the node and finds
// none answers NodeNotReady, not a recovered nil dereference: Start stores the
// node before it sets started.
func TestNodeCommandsBeforeTheNode(t *testing.T) {
	s := New(Options{})
	for _, cmd := range []string{"declare", "remove", "forget", "pairing_codes", "open_pairing_window", "close_pairing_window", "node_info", "surface"} {
		_, err := s.dispatch(context.Background(), &call{req: protocol.Request{Command: cmd, Args: json.RawMessage(`{"devices":[],"device":"x"}`)}})
		if err == nil || err.ErrorCode != protocol.NodeNotReady {
			t.Fatalf("%s without a node: %+v", cmd, err)
		}
	}
}
