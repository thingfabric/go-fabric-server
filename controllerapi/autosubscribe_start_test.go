// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"testing"
	"time"

	"thingfabric.dev/go-fabric/datatype"
)

// TestDefaultModeSwitchesStoredNodesOn: a node stored without the server's
// subscription — paired or switched off under --disable-auto-subscription —
// has one after a start in the default mode, which has no command to switch
// it on (#180).
func TestDefaultModeSwitchesStoredNodesOn(t *testing.T) {
	r := newLifeRig(t)
	first := r.start()
	payload, err := r.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	n, err := first.client.CommissionWithCode(r.ctx, payload.QR, true)
	if err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	addr := first.ctrl.Fabric().AddressOf(datatype.NodeID(n.NodeID))
	if err := first.ctrl.Registry().GetByAddress(addr).SetAutoSubscribe(r.ctx, false); err != nil {
		t.Fatal(err)
	}
	first.stop()

	again := r.start()
	held := again.ctrl.Registry().GetByAddress(addr)
	if held == nil || !held.AutoSubscribe() {
		t.Fatal("the node is still switched off")
	}
	for !held.SubscriptionActive() {
		select {
		case <-r.ctx.Done():
			t.Fatal("no subscription after the restart")
		case <-time.After(20 * time.Millisecond):
		}
	}
}
