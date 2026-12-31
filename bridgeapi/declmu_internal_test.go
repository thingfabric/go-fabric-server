// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/protocol"
)

// waitsForTopology reports whether command waits while a topology change
// (a declare, remove or forget) holds declMu.
func waitsForTopology(t *testing.T, command, args string) bool {
	t.Helper()
	s := New(Options{Surface: matter16})
	s.declMu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = handlers[command](context.Background(), s, &call{req: protocol.Request{Command: command, Args: json.RawMessage(args)}})
	}()
	select {
	case <-done:
		s.declMu.Unlock()
		return false
	case <-time.After(100 * time.Millisecond):
	}
	s.declMu.Unlock()
	<-done
	return true
}

// TestDeclareDecodesUnderTheLock: a declaration is decoded and built only
// once it holds declMu, so concurrent declares are built one at a time,
// not 64 documents of up to 16 MiB at once.
func TestDeclareDecodesUnderTheLock(t *testing.T) {
	if !waitsForTopology(t, "declare", `{"devices":"not a list"}`) {
		t.Fatal("declare decoded beside a topology change")
	}
}

// TestSetAndHostWaitForTopology: set and host act on the device a
// replacing declare leaves served, not on the outgoing one.
func TestSetAndHostWaitForTopology(t *testing.T) {
	for _, cmd := range []string{"set", "host"} {
		if !waitsForTopology(t, cmd, `{"device":"x"}`) {
			t.Fatalf("%s ran beside a topology change", cmd)
		}
	}
}
