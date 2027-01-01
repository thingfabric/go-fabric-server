// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	acldef "thingfabric.dev/go-fabric/cluster/spec/accesscontrol"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/fabrictest"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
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
	// Until the command is out there is nothing to note: a stop that comes
	// before takes the removal back.
	dev := r.dev.Addr()
	var sent atomic.Int64
	r.site.Net().Filter(func(d fabrictest.Datagram) bool {
		if d.To.IP.Equal(dev.IP) && d.To.Port == dev.Port {
			sent.Add(1)
		}
		return true
	})
	defer r.site.Net().Filter(nil)
	removed := make(chan struct{})
	go func() { defer close(removed); _ = first.client.RemoveNode(r.ctx, n.NodeID) }()
	for !local.DecommissionUnfinished() {
		if r.ctx.Err() != nil {
			t.Fatal("the removal did not begin")
		}
		time.Sleep(5 * time.Millisecond)
	}
	before := sent.Load()
	waitFor(t, func() bool { return sent.Load() > before })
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
	node = again.ctrl.Registry().GetByAddress(addr)
	if !node.DecommissionUnfinished() {
		t.Fatal("the removal the stop cut short left no note")
	}
	return again, node, n.NodeID
}

// commissionLight commissions the rig's device and returns its node.
func commissionLight(t *testing.T, r *lifeRig, run *lifeRun) *client.Node {
	t.Helper()
	payload, err := r.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	n, err := run.client.CommissionWithCode(r.ctx, payload.QR, true)
	if err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	return run.ctrl.Registry().GetByAddress(run.ctrl.Fabric().AddressOf(datatype.NodeID(n.NodeID)))
}

// waitRemoved waits for node_removed.
func waitRemoved(t *testing.T, c *fsclient.Client) {
	t.Helper()
	late := time.After(10 * time.Second)
	for {
		select {
		case ev := <-c.Events():
			if ev.Event == "node_removed" {
				return
			}
		case <-late:
			t.Fatal("no node_removed")
		}
	}
}

// TestRemovalCutShortKeepsItsNote: the device left the fabric, its answer is
// lost, and the command ends before go-fabric gives up waiting. After the restart
// the node is known as one whose removal is unfinished, and it can be dropped.
func TestRemovalCutShortKeepsItsNote(t *testing.T) {
	t.Cleanup(controllerapi.SetForgetAttempt(200 * time.Millisecond))
	for name, cut := range map[string]func(*lifeRig, *lifeRun, <-chan error){
		"by the stop": func(r *lifeRig, run *lifeRun, removed <-chan error) {
			ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
			defer cancel()
			at := time.Now()
			run.api.Shutdown(ctx)
			if took := time.Since(at); took > 5*time.Second {
				t.Errorf("the stop waited %s for the removal", took)
			}
			<-removed
		},
		"by its client": func(_ *lifeRig, run *lifeRun, removed <-chan error) {
			_ = run.client.Close()
			<-removed
			for run.api.ActiveConnections() > 0 {
				time.Sleep(5 * time.Millisecond)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newLifeRig(t)
			first := r.start()
			node := commissionLight(t, r, first)
			addr, _ := node.PeerAddress()
			id := uint64(addr.NodeID)
			dev := r.dev.Addr()
			r.site.Net().Filter(func(d fabrictest.Datagram) bool { return !d.From.IP.Equal(dev.IP) || d.From.Port != dev.Port })
			removed := make(chan error, 1)
			go func() { removed <- first.client.RemoveNode(r.ctx, id) }()
			waitFor(t, func() bool {
				fabrics, err := r.dev.Node().FabricInfos(r.ctx)
				return err == nil && len(fabrics) == 0
			})
			cut(r, first, removed)
			if !node.DecommissionUnfinished() {
				t.Error("the note is taken back while the registry runs")
			}
			first.stop()
			r.site.Net().Filter(nil)

			again := r.start()
			if n := again.ctrl.Registry().GetByAddress(addr); n == nil || !n.DecommissionUnfinished() {
				t.Fatalf("after the restart: node there %v, its removal not known as unfinished", n != nil)
			}
			if err := again.client.ForgetNode(r.ctx, id); err != nil {
				t.Fatalf("remove_node with forget: %v", err)
			}
			if again.ctrl.Registry().GetByAddress(addr) != nil {
				t.Error("the node is still in the registry")
			}
		})
	}
}

// TestForgetNode: remove_node of a device that refuses, or is never reached
// again, fails and names the way out; with forget the node goes, and the clients
// hear of it.
func TestForgetNode(t *testing.T) {
	t.Cleanup(controllerapi.SetForgetAttempt(200 * time.Millisecond))
	t.Run("refused", func(t *testing.T) {
		r := newLifeRig(t)
		run := r.start()
		node := commissionLight(t, r, run)
		addr, _ := node.PeerAddress()
		id := uint64(addr.NodeID)
		// Without an entry of ours the device refuses us everything.
		acl := client.AttributeAt(0, acldef.ClusterID, acldef.AttrAcl)
		empty, err := client.EncodeJSON(client.AttributeField(node.Version(), acldef.ClusterID, acldef.AttrAcl), []byte("[]"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := node.Write(r.ctx, []client.WriteRequest{{Path: acl, Value: empty}}, client.WriteOptions{}); err != nil {
			t.Fatal(err)
		}
		wantCode(t, run.client.RemoveNode(r.ctx, id), protocol.UnknownError, `"forget": true`)
		if run.ctrl.Registry().GetByAddress(addr) == nil {
			t.Fatal("the refused removal dropped the node")
		}
		if err := run.client.ForgetNode(r.ctx, id); err != nil {
			t.Fatalf("with forget: %v", err)
		}
		waitRemoved(t, run.client)
	})
	t.Run("not reached", func(t *testing.T) {
		r := newLifeRig(t)
		run := r.start()
		node := commissionLight(t, r, run)
		addr, _ := node.PeerAddress()
		r.site.Net().Filter(func(fabrictest.Datagram) bool { return false })
		defer r.site.Net().Filter(nil)
		if err := run.client.ForgetNode(r.ctx, uint64(addr.NodeID)); err != nil {
			t.Fatalf("with forget: %v", err)
		}
		waitRemoved(t, run.client)
		if nodes, err := run.client.GetNodes(r.ctx, false); err != nil || len(nodes) != 0 {
			t.Errorf("get_nodes: %+v %v, want none", nodes, err)
		}
		if fabrics, err := r.dev.Node().FabricInfos(r.ctx); err != nil || len(fabrics) != 1 {
			t.Errorf("the device's fabrics: %+v %v, want ours still", fabrics, err)
		}
	})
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
