// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"testing"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestFabricListWithoutValue pins get_matter_fabrics on a read that brought
// no Fabrics list (SR-P1-wire-46): matterjs-server's SDKStackError
// (ControllerCommandHandler.ts:2420), not an empty list.
func TestFabricListWithoutValue(t *testing.T) {
	var other client.AttributeData
	other.Path.Cluster, other.Path.Attribute = datatype.ClusterID(opCreds.ID), datatype.AttributeID(attrFabrics.ID)+1
	for _, attrs := range [][]client.AttributeData{nil, {other}} {
		out, perr := fabricList(attrs)
		if perr == nil || perr.ErrorCode != protocol.SDKStackError {
			t.Fatalf("%d values: %v %v, want SDKStackError", len(attrs), out, perr)
		}
	}
}
