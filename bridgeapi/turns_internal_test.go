// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"encoding/json"
	"testing"

	"thingfabric.dev/go-fabric-server/protocol"
)

// come reports whether t's turn has come.
func (t turn) come() bool {
	for _, c := range t.before {
		select {
		case <-c:
		default:
			return false
		}
	}
	return true
}

// TestTurns: a device's commands wait for that device's only, a declare for
// all before it and the ones behind it for the declare; a command that states
// nothing waits for none; ended turns leave nothing behind.
func TestTurns(t *testing.T) {
	q := &turns{}
	take := func(command, args string) turn {
		return q.take(&protocol.Request{Command: command, Args: json.RawMessage(args)})
	}
	setA, setB := take("set", `{"device":"a"}`), take("host", `{"device":"b"}`)
	removeA := take("remove", `{"device":"a"}`)
	if !setA.come() || !setB.come() || removeA.come() {
		t.Fatal("a device waits for another one, or not for itself")
	}
	declare := take("declare", `{}`)
	behind := take("forget", `{"device":"c"}`)
	for _, command := range []string{"node_info", "result", "start_listening", "pairing_codes"} {
		if free := take(command, `{"device":"a"}`); !free.come() {
			t.Errorf("%s waits", command)
		}
	}
	if nameless := take("set", `{"device":7}`); !nameless.come() {
		t.Error("a set that is refused waits")
	}
	setA.end()
	if !removeA.come() || declare.come() {
		t.Fatal("after the first command of a")
	}
	removeA.end()
	setB.end()
	if !declare.come() || behind.come() {
		t.Fatal("before the declare ended")
	}
	declare.end()
	if !behind.come() {
		t.Fatal("after the declare")
	}
	behind.end()
	if len(q.device) != 0 {
		t.Fatalf("%d devices left", len(q.device))
	}
}
