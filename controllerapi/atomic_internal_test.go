// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"slices"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/datatype"
)

// TestAtomicLocks holds the server's atomic write lock
// (ControllerCommandHandler.ts:1819-1838, :1965-2023 at 8ceddf9a): one
// atomic write per endpoint's cluster; a write_attribute to an Atomic
// attribute answers BUSY for the open endpoint, and for every endpoint
// with the cluster when it names none; a hold releases after its time,
// at once after close.
func TestAtomicLocks(t *testing.T) {
	var l atomicLocks
	k := atomicKey{node: 7, cluster: 513}
	all := func() []datatype.EndpointNumber { return []datatype.EndpointNumber{1, 2} }
	one, two := datatype.EndpointNumber(1), datatype.EndpointNumber(2)
	if got := l.busy(k, &one, all); got != nil {
		t.Fatalf("busy without a write: %v", got)
	}
	if !l.acquire(k, one) || l.acquire(k, one) {
		t.Fatal("a second atomic write of the endpoint's cluster was taken")
	}
	if !l.acquire(atomicKey{node: 7, cluster: 514}, one) || !l.acquire(atomicKey{node: 8, cluster: 513}, one) {
		t.Fatal("another cluster or node is apart")
	}
	if got := l.busy(k, &one, all); !slices.Equal(got, []datatype.EndpointNumber{1}) {
		t.Fatalf("busy %v", got)
	}
	if got := l.busy(k, &two, all); got != nil {
		t.Fatalf("busy on another endpoint: %v", got)
	}
	if got := l.busy(k, nil, all); !slices.Equal(got, []datatype.EndpointNumber{1, 2}) {
		t.Fatalf("busy for a wildcard: %v", got)
	}
	l.release(k, one)
	if got := l.busy(k, nil, all); got != nil {
		t.Fatalf("busy after the release: %v", got)
	}

	l.acquire(k, two)
	l.holdFor(k, two, 20*time.Millisecond)
	if l.acquire(k, two) {
		t.Fatal("the hold released at once")
	}
	deadline := time.Now().Add(5 * time.Second)
	for !l.acquire(k, two) {
		if time.Now().After(deadline) {
			t.Fatal("the hold never released")
		}
		time.Sleep(5 * time.Millisecond)
	}
	l.holdFor(k, two, time.Hour)
	l.close()
	if len(l.holds) != 0 {
		t.Fatal("close left a hold")
	}
	l.holdFor(atomicKey{node: 9, cluster: 513}, one, time.Hour)
	if !l.acquire(atomicKey{node: 9, cluster: 513}, one) {
		t.Fatal("a hold after close kept its lock")
	}
}
