// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi

import (
	"context"
	"encoding/json"
	"testing"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestResultStatusOutOfRange: a result whose status or cluster status is
// not a Matter status (0-255) is refused and the event stays pending,
// so a valid result still answers it (SR-P1-brdg-87).
func TestResultStatusOutOfRange(t *testing.T) {
	s := New(Options{})
	p := &pending{correlation: 1, what: "write", done: make(chan outcome, 1)}
	s.pending[1] = p
	res := func(args string) *protocol.Error {
		_, err := cmdResult(context.Background(), s, &call{req: protocol.Request{Command: "result", Args: json.RawMessage(args)}})
		return err
	}
	for _, bad := range []string{
		`{"correlation":1,"error":{"status":300}}`,
		`{"correlation":1,"error":{"status":-1}}`,
		`{"correlation":1,"error":{"status":1,"cluster_status":256}}`,
	} {
		if err := res(bad); err == nil || err.ErrorCode != protocol.InvalidArguments {
			t.Fatalf("%s: %+v", bad, err)
		}
	}
	if err := res(`{"correlation":1,"error":{"status":135,"cluster_status":2}}`); err != nil {
		t.Fatalf("a valid result after the refusals: %v", err)
	}
	o := <-p.done
	if o.err == nil || *o.err.status != 135 || *o.err.clusterStatus != 2 {
		t.Fatalf("outcome %+v", o)
	}
}
