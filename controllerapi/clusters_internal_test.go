// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"encoding/json"
	"testing"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// TestRegisteredClustersMatchTables: every attribute and command the tables
// mark Custom has a type in go-fabric's codec, a second registration
// notwithstanding.
func TestRegisteredClustersMatchTables(t *testing.T) {
	RegisterClusters()
	RegisterClusters()
	clusters, added := 0, 0
	for _, c := range schema.Clusters() {
		if c.Custom {
			clusters++
		}
		id := datatype.ClusterID(c.ID)
		for i := range c.Attributes {
			a := &c.Attributes[i]
			if !a.Custom {
				continue
			}
			if !c.Custom {
				added++
			}
			if !client.AttributeField(matter16, id, datatype.AttributeID(a.ID)).Typed() {
				t.Errorf("%s.%s has no type", c.Name, a.Name)
			}
		}
		for i := range c.Commands {
			if x := &c.Commands[i]; x.Custom && x.Request && !client.CommandField(matter16, id, datatype.CommandID(x.ID)).Typed() {
				t.Errorf("%s.%s has no type", c.Name, x.Name)
			}
		}
	}
	if clusters == 0 || added == 0 {
		t.Fatalf("%d clusters and %d added attributes: the test reads nothing", clusters, added)
	}
}

// TestAddedAttributeByType: an attribute a vendor adds to a cluster of the
// model is written and read by its type (WAGO's WagoTravelTimeUp, a uint32,
// and WagoManualMode, a bool, on WindowCovering). No test device serves one:
// go-fabric's servers have the elements of the cluster's definition only.
func TestAddedAttributeByType(t *testing.T) {
	RegisterClusters()
	wc := schema.ClusterByName("WindowCovering")
	cluster := datatype.ClusterID(wc.ID)
	for name, c := range map[string]struct{ value, refused string }{
		"wagoTravelTimeUp": {`4000000000`, `4294967296`},
		"wagoManualMode":   {`true`, `1`},
	} {
		attr := datatype.AttributeID(wc.AttributeByName(name).ID)
		e, _, err := encodeAttribute(matter16, cluster, attr, json.RawMessage(c.value))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		v, err := client.ValueOf(e)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(attributeJSON(matter16, cluster, attr, v)); got != c.value {
			t.Errorf("%s: %s, want %s", name, got, c.value)
		}
		if _, _, err := encodeAttribute(matter16, cluster, attr, json.RawMessage(c.refused)); err == nil {
			t.Errorf("%s: %s was encoded", name, c.refused)
		}
	}
}
