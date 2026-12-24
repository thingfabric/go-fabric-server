// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi_test

import (
	"fmt"
	"testing"
)

// TestNodeDataHoldsGlobalAttributes: the node data — the cache a change is
// diffed against for attribute_updated — holds the global attributes of every
// cluster the device reports, so a change of one is forwarded as
// matterjs-server's change bus forwards it
// (packages/ws-controller/src/controller/PeerChangeBus.ts:246-252 at
// 8ceddf9a).
func TestNodeDataHoldsGlobalAttributes(t *testing.T) {
	e := newEnv(t, envOptions{})
	n := e.commission()
	e.waitPrimed(n.NodeID)
	got, err := e.client.GetNode(e.ctx, n.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	ep := e.lightEndpoint()
	for _, id := range []int{0xFFF8, 0xFFF9, 0xFFFB, 0xFFFC, 0xFFFD} {
		if _, ok := got.Attributes[fmt.Sprintf("%d/6/%d", ep, id)]; !ok {
			t.Errorf("node data lacks %d/6/%d", ep, id)
		}
	}
}
