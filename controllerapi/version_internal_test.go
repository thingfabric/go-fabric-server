// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"testing"

	demdef "thingfabric.dev/go-fabric/cluster/spec/deviceenergymanagement"
	opcreds "thingfabric.dev/go-fabric/cluster/spec/operationalcredentials"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/surface"
)

// TestRenderedByVersion: a response field and an event that came with Matter
// 1.7 have their names in the data of a node at 1.7. In that of a node at 1.6
// the field is left out, as every member the model does not name, and the
// untyped event keeps its field ids.
func TestRenderedByVersion(t *testing.T) {
	matter17, err := surface.Matter17.Profile()
	if err != nil {
		t.Fatal(err)
	}
	size := uint16(700)
	response, err := client.ValueOf(opcreds.CertificateChainResponse{Certificate: []byte{1}, TotalDocumentSize: &size})
	if err != nil {
		t.Fatal(err)
	}
	event, err := client.ValueOf(demdef.PowerRangeAdjustEndEvent{Cause: 1, Duration: 2, EnergyUse: 3})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, got, want string }{
		{"response at 1.6", string(responseJSON(matter16, opcreds.ClusterID, opcreds.CmdCertificateChainResponse, response)), `{"certificate":"AQ=="}`},
		{"response at 1.7", string(responseJSON(matter17, opcreds.ClusterID, opcreds.CmdCertificateChainResponse, response)), `{"certificate":"AQ==","totalDocumentSize":700}`},
		{"event at 1.6", string(eventJSON(matter16, demdef.ClusterID, demdef.EventPowerRangeAdjustEnd, event)), `{"0":1,"1":2,"2":3}`},
		{"event at 1.7", string(eventJSON(matter17, demdef.ClusterID, demdef.EventPowerRangeAdjustEnd, event)), `{"cause":1,"duration":2,"energyUse":3}`},
	} {
		if c.got != c.want {
			t.Errorf("%s: %s, want %s", c.name, c.got, c.want)
		}
	}
}
