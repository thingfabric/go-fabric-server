// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
)

// interruptRemoval commissions the rig's device, stops the server while it
// removes the node, and starts it again with the device back: go-fabric restores
// the node with its decommission unfinished (client.Node.DecommissionUnfinished)
// and does not start it. It is listed, not available.
func interruptRemoval(t *testing.T, r *lifeRig) (again *lifeRun, node *client.Node, nodeID uint64) {
	t.Helper()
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
	local := first.ctrl.Registry().GetByAddress(addr)
	if err := r.dev.Stop(r.ctx); err != nil {
		t.Fatal(err)
	}
	removed := make(chan struct{})
	go func() { defer close(removed); _ = first.client.RemoveNode(r.ctx, n.NodeID) }()
	for !local.DecommissionUnfinished() {
		if r.ctx.Err() != nil {
			t.Fatal("the removal did not begin")
		}
		time.Sleep(5 * time.Millisecond)
	}
	first.stop()
	<-removed
	if err := r.dev.Start(r.ctx); err != nil {
		t.Fatal(err)
	}
	again = r.start()
	nodes, err := again.client.GetNodes(r.ctx, false)
	if err != nil || len(nodes) != 1 || nodes[0].Available {
		t.Fatalf("get_nodes after the restart: %+v %v, want the one node, not available", nodes, err)
	}
	return again, again.ctrl.Registry().GetByAddress(addr), n.NodeID
}

// TestRemoveNodeAfterAnInterruptedRemoval: another remove_node takes the device
// off the fabric.
func TestRemoveNodeAfterAnInterruptedRemoval(t *testing.T) {
	r := newLifeRig(t)
	again, node, id := interruptRemoval(t, r)
	if err := again.client.RemoveNode(r.ctx, id); err != nil {
		t.Fatalf("remove_node: %v", err)
	}
	if again.ctrl.Registry().Get(node.ID()) != nil {
		t.Error("the node is still in the registry")
	}
	if fabrics, err := r.dev.Node().FabricInfos(r.ctx); err != nil || len(fabrics) != 0 {
		t.Errorf("the device is still on a fabric: %+v %v", fabrics, err)
	}
}

// TestNodeForgottenOnThePages: the pages forget such a node, or keep it, on the
// controller's registry. The clients of /ws hear of either.
func TestNodeForgottenOnThePages(t *testing.T) {
	r := newLifeRig(t)
	again, node, id := interruptRemoval(t, r)
	if err := again.ctrl.Registry().Forget(r.ctx, node); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case ev := <-again.client.Events():
			if ev.Event != "node_removed" {
				continue
			}
		case <-time.After(10 * time.Second):
			t.Fatal("no node_removed")
		}
		break
	}
	if nodes, err := again.client.GetNodes(r.ctx, false); err != nil || len(nodes) != 0 {
		t.Errorf("get_nodes: %+v %v, want none (node %d)", nodes, err, id)
	}
}

// TestNodeKeptOnThePages: a node whose removal is taken back is available again.
func TestNodeKeptOnThePages(t *testing.T) {
	r := newLifeRig(t)
	again, node, id := interruptRemoval(t, r)
	if err := again.ctrl.Registry().KeepCommissioned(r.ctx, node); err != nil {
		t.Fatal(err)
	}
	if err := node.Start(r.ctx); err != nil {
		t.Fatal(err)
	}
	for {
		n, err := again.client.GetNode(r.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if n.Available {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}
