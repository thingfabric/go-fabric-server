// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"testing"

	"thingfabric.dev/go-fabric/cluster/custom/unittesting"
	"thingfabric.dev/go-fabric/controller/client"
)

// TestDaemonRegistersClusters: a daemon with the controller half knows the
// clusters outside the Matter model, and a second one in the same process
// starts beside the first.
func TestDaemonRegistersClusters(t *testing.T) {
	for range 2 {
		runDaemon(t, Config{Listen: "127.0.0.1:0", LogLevel: "info", StoragePath: t.TempDir(), Controller: true, Trust: "production", MatterListen: "[::1]:0"})
	}
	if !client.AttributeField(matterProfile(), unittesting.ClusterID, unittesting.AttrStructAttr).Typed() {
		t.Error("the UnitTesting cluster has no types")
	}
}
