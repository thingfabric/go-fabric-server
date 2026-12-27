// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/contract"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// TestCustomClustersStayOutOfTheBridge: the definitions the controller half
// registers are the process's. A host still declares none of them, and the
// node answers a request for one as it answers for any cluster it does not
// serve.
func TestCustomClustersStayOutOfTheBridge(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	declare := func(clusters string) error {
		_, err := e.host.Declare(e.ctx, doc(`{"devices": [{"key": "light-1", "type": "OnOffLight", "name": "Light", "clusters": {`+clusters+`}}]}`))
		return err
	}
	for _, c := range []struct{ clusters, want string }{
		{`"UnitTesting": {}`, "outside the Matter model"},
		{`"HeimanSoundCluster": {}`, "outside the Matter model"},
		{`"WindowCovering": {"initial": {"wagoTravelTimeUp": 1}}`, `no attribute "wagoTravelTimeUp"`},
	} {
		if err := declare(c.clusters); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.clusters, err, c.want)
		}
	}
	if err := declare(""); err != nil {
		t.Fatal(err)
	}

	nodeID := e.controller()
	unit, sound := schema.ClusterByName("UnitTesting"), schema.ClusterByName("HeimanSoundCluster")
	n, err := e.ctl.GetNode(e.ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	served := 0
	for path := range n.Attributes {
		served++
		var ep, cluster, attr uint32
		if _, err := fmt.Sscanf(path, "%d/%d/%d", &ep, &cluster, &attr); err != nil {
			t.Fatal(err)
		}
		if c := schema.ClusterByID(cluster); c == nil || c.Custom || attr > 0xFFFF {
			t.Errorf("the node serves %s", path)
		}
	}
	if served == 0 {
		t.Fatal("the node data is empty")
	}
	ep := uint16(1)
	for _, v := range []any{1.5, 2} {
		res, err := e.ctl.WriteAttribute(e.ctx, nodeID, fmt.Sprintf("%d/%d/%d", ep, unit.ID, unit.AttributeByName("floatSingle").ID), v)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(res, func(r fsclient.WriteResult) bool { return r.Status == int(contract.StatusUnsupportedCluster) }) {
			t.Errorf("a write of %v: %+v", v, res)
		}
	}
	if _, err := e.ctl.DeviceCommand(e.ctx, nodeID, ep, sound.ID, "startSiren", map[string]any{"sound": 1, "duration": 1}); err == nil || !strings.Contains(err.Error(), "UnsupportedCluster") {
		t.Errorf("startSiren: %v", err)
	}
}
