// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"thingfabric.dev/go-fabric/cluster/custom/unittesting"
	"thingfabric.dev/go-fabric/cluster/spec"

	"thingfabric.dev/go-fabric-server/cluster/custom"
)

// RegisterClusters gives go-fabric's codec the types of every cluster outside
// the Matter model that has a definition: the vendor clusters and the elements
// vendors add to a cluster of the model (cluster/custom), and go-fabric's
// UnitTesting cluster. protocol/schema has the same ones. Whoever calls controller.New
// calls it before.
//
// The registry is the process's and has no removal. A second call changes
// nothing, also a concurrent one.
func RegisterClusters() {
	spec.Register(custom.Definitions()...)
	spec.Register(unittesting.Definition)
	spec.RegisterExtension(custom.Extensions()...)
}
