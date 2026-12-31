// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"fmt"
	"net/http"
	"testing"

	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/cluster/custom/eve"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

// TestControllerPagesClusterModel: the forms' definitions have the vendor
// clusters this module registers, and what it adds to a standard cluster.
func TestControllerPagesClusterModel(t *testing.T) {
	// As Run does before it makes the controller.
	controllerapi.RegisterClusters()
	e := newPagesEnv(t, Config{WebAdmin: true})
	type model struct {
		Name       string `json:"name"`
		Attributes []struct {
			ID   uint32 `json:"id"`
			Name string `json:"name"`
		} `json:"attributes"`
	}
	get := func(cluster uint32) (model, map[uint32]string) {
		t.Helper()
		var m model
		e.json(http.MethodGet, fmt.Sprintf("/controller/model/clusters/0x%08X", cluster), "", http.StatusOK, &m)
		names := map[uint32]string{}
		for _, a := range m.Attributes {
			names[a.ID] = a.Name
		}
		return m, names
	}
	if m, names := get(uint32(eve.ClusterID)); m.Name != eve.Name || names[uint32(eve.AttrWatt)] == "" {
		t.Errorf("the Eve cluster: %q, %d attributes", m.Name, len(m.Attributes))
	}
	const windowCovering = datatype.ClusterID(0x0102)
	exts := spec.ExtensionsOf(windowCovering)
	if len(exts) == 0 || len(exts[0].Attributes) == 0 {
		t.Fatal("nothing is added to WindowCovering")
	}
	m, names := get(uint32(windowCovering))
	if m.Name != "WindowCovering" {
		t.Errorf("the extended cluster: %q", m.Name)
	}
	for _, a := range exts[0].Attributes {
		if names[uint32(a.ID)] != a.Name {
			t.Errorf("the added attribute 0x%08X %s is not in the definition", a.ID, a.Name)
		}
	}
}

// TestControllerPagesCommand: the pages send a command without fields and one
// with fields to a commissioned device, and give the status of one it refuses.
func TestControllerPagesCommand(t *testing.T) {
	e := newPagesEnv(t, Config{WebAdmin: true})
	light, err := device.NewDimmableLight(e.ctx, device.Options{Surface: matter16, StableKey: device.StringKey("light"), Name: "Light"})
	if err != nil {
		t.Fatal(err)
	}
	dev := e.site.AddDevice(fabrictest.Topology{Bridged: []node.Endpoint{light}, Configure: func(cfg *node.Config) {
		cfg.Commissioning.Discriminator = fabrictest.DefaultDiscriminator + 1
	}})
	payload, err := dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	n, err := e.ws.CommissionWithCode(e.ctx, payload.QR, true)
	if err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	ep, ok := light.EndpointNumber()
	if !ok {
		t.Fatal("the light has no endpoint")
	}
	base := fmt.Sprintf("/controller/nodes/%016X", n.NodeID)
	send := func(cluster, command, payload string) int {
		t.Helper()
		var res struct {
			Status *int `json:"status"`
		}
		e.json(http.MethodPost, base+"/commands", fmt.Sprintf(`{"endpoint":%d,"cluster_hex":%q,"command_hex":%q%s}`, ep, cluster, command, payload), http.StatusOK, &res)
		if res.Status == nil {
			t.Fatal("a command without a status")
		}
		return *res.Status
	}
	read := func(cluster, attribute string) any {
		t.Helper()
		var res struct {
			Values []struct {
				Value any `json:"value"`
			} `json:"values"`
		}
		e.json(http.MethodPost, base+"/attributes", fmt.Sprintf(`{"paths":[{"endpoint":%d,"cluster_hex":%q,"attribute_hex":%q}]}`, ep, cluster, attribute), http.StatusOK, &res)
		if len(res.Values) != 1 {
			t.Fatalf("%d values", len(res.Values))
		}
		return res.Values[0].Value
	}
	if s := send("0x0006", "0x0001", ""); s != 0 {
		t.Fatalf("On: status 0x%02X", s)
	}
	if v := read("0x0006", "0x0000"); v != true {
		t.Errorf("OnOff after On: %v", v)
	}
	if s := send("0x0003", "0x0000", `,"payload":{"identifyTime":30}`); s != 0 {
		t.Fatalf("Identify: status 0x%02X", s)
	}
	if v, ok := read("0x0003", "0x0000").(float64); !ok || v < 1 || v > 30 {
		t.Errorf("IdentifyTime after Identify: %v", v)
	}
	// 0x81 is UNSUPPORTED_COMMAND.
	if s := send("0x0006", "0x0077", ""); s != 0x81 {
		t.Errorf("an unknown command: status 0x%02X, want 0x81", s)
	}
}
