// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"testing"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestFabricListWithoutValue pins get_matter_fabrics on a read that brought no
// Fabrics list: matterjs-server's SDKStackError
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2901),
// not an empty list.
func TestFabricListWithoutValue(t *testing.T) {
	var other client.AttributeData
	other.Path.Cluster, other.Path.Attribute = datatype.ClusterID(opCreds.ID), datatype.AttributeID(attrFabrics.ID)+1
	for _, attrs := range [][]client.AttributeData{nil, {other}} {
		out, perr := fabricList(matter16, attrs)
		if perr == nil || perr.ErrorCode != protocol.SDKStackError {
			t.Fatalf("%d values: %v %v, want SDKStackError", len(attrs), out, perr)
		}
	}
}
