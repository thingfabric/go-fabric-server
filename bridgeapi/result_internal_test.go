// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi

import (
	"context"
	"encoding/json"
	"testing"

	accountlogindef "thingfabric.dev/go-fabric/cluster/spec/accountlogin"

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

// TestResultWithResponse: a command's result carries the host's
// response, checked against go-fabric's response type when it arrives: a
// member the type has no field for is refused and the event stays
// pending; a valid one answers it (SR-P1-test-82 a).
func TestResultWithResponse(t *testing.T) {
	s := New(Options{})
	var got accountlogindef.GetSetupPinResponse
	p := &pending{
		correlation: 2, what: "command", done: make(chan outcome, 1),
		decode: func(raw json.RawMessage) error { return decodeResponse(getSetupPinResponse(t), raw, &got) },
	}
	s.pending[2] = p
	res := func(args string) *protocol.Error {
		_, err := cmdResult(context.Background(), s, &call{req: protocol.Request{Command: "result", Args: json.RawMessage(args)}})
		return err
	}
	if err := res(`{"correlation":2,"ok":true,"response":{"pin":"1"}}`); err == nil || err.ErrorCode != protocol.InvalidArguments {
		t.Fatalf("unknown member: %+v", err)
	}
	if err := res(`{"correlation":2,"ok":true,"response":{"setupPin":"20202021"}}`); err != nil {
		t.Fatal(err)
	}
	o := <-p.done
	if o.err != nil || string(o.response) != `{"setupPin":"20202021"}` || got.SetupPin != "20202021" {
		t.Fatalf("outcome %+v, decoded %+v", o, got)
	}
}

// TestPendingAnsweredWhenTheClientGoes: an event still pending when the
// half shuts down (or its client goes) is answered at once, so the
// controller waiting on it is not held to the deadline
// (SR-P1-test-82 b).
func TestPendingAnsweredWhenTheClientGoes(t *testing.T) {
	s := New(Options{})
	p := &pending{correlation: 3, what: "write", done: make(chan outcome, 1)}
	s.pending[3] = p
	s.Shutdown(context.Background())
	select {
	case o := <-p.done:
		if o.err == nil || !o.err.gone {
			t.Fatalf("outcome %+v", o)
		}
	default:
		t.Fatal("the pending event was not answered")
	}
	if len(s.pending) != 0 {
		t.Fatal("still pending")
	}
}
