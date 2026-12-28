// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/protocol"
)

// windowStatus reads AdministratorCommissioning's WindowStatus from the node:
// 0 none, 1 enhanced, 2 basic.
func (e *env) windowStatus(nodeID uint64) string {
	e.t.Helper()
	got, err := e.client.ReadAttribute(e.ctx, nodeID, "0/60/0")
	if err != nil {
		e.t.Fatal(err)
	}
	return fmt.Sprint(got["0/60/0"])
}

// TestBasicCommissioningWindow: with basic the node opens a basic window; the
// answer has every key and no code, and a second controller pairs with the
// node's own passcode. Without basic the window is an enhanced one, whatever
// option says.
func TestBasicCommissioningWindow(t *testing.T) {
	e := newEnv(t, envOptions{device: func(cfg *node.Config) { cfg.Commissioning.BasicCommissioning = true }})
	n := e.commission()
	for _, option := range []int{0, 1} {
		var enhanced map[string]any
		if err := e.client.Call(e.ctx, "open_commissioning_window", map[string]any{"node_id": n.NodeID, "timeout": 300, "option": option}, &enhanced); err != nil {
			t.Fatal(err)
		}
		if s := e.windowStatus(n.NodeID); s != "1" || enhanced["setup_qr_code"] == nil {
			t.Fatalf("option %d: WindowStatus %s, answer %v, want an enhanced window", option, s, enhanced)
		}
	}
	raw, err := e.client.CallRaw(e.ctx, "open_commissioning_window", map[string]any{"node_id": n.NodeID, "timeout": 300, "basic": true})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	decode(t, raw, &got)
	id := func(path string) json.Number { return json.Number(fmt.Sprint(n.Attributes[path])) }
	want := map[string]any{
		"setup_pin_code": nil, "setup_manual_code": nil, "setup_qr_code": nil, "discriminator": nil,
		"vendor_id": id("0/40/2"), "product_id": id("0/40/4"), "commissioning_timeout": json.Number("300"),
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("answer %v, want %v", got, want)
	}
	if s := e.windowStatus(n.NodeID); s != "2" {
		t.Fatalf("WindowStatus %s, want 2, a basic window", s)
	}
	second := e.site.AddController(fabrictest.ControllerOptions{FabricID: 0xB, NodeID: 0xB001, Label: "second"})
	if _, err := second.Commission(e.ctx, e.dev, fabrictest.CommissionOptions{}); err != nil {
		t.Fatalf("the second controller with the node's own passcode: %v", err)
	}
	if fs, err := e.dev.Node().FabricInfos(e.ctx); err != nil || len(fs) != 2 {
		t.Fatalf("fabrics %+v (%v), want both controllers'", fs, err)
	}
	// 0 seconds and no node are refused as for an enhanced window.
	_, err = e.client.OpenBasicCommissioningWindow(e.ctx, n.NodeID, 0)
	wantCode(t, err, protocol.InvalidArguments, "positive number of seconds")
	_, err = e.client.OpenBasicCommissioningWindow(e.ctx, 4242, 300)
	wantCode(t, err, protocol.NodeNotExists, "")
}

// TestBasicCommissioningWindowRefused: a node without the Basic feature opens
// no window, and the error says why.
func TestBasicCommissioningWindowRefused(t *testing.T) {
	e := newEnv(t, envOptions{})
	n := e.commission()
	_, err := e.client.OpenBasicCommissioningWindow(e.ctx, n.NodeID, 300)
	wantCode(t, err, protocol.InvalidArguments, "the node has no basic commissioning window")
	if s := e.windowStatus(n.NodeID); s != "0" {
		t.Fatalf("WindowStatus %s after the refusal, want 0", s)
	}
}
