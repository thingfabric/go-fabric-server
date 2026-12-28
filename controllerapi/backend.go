// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"time"

	"thingfabric.dev/go-fabric/client/discovery"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"
)

// Backend is the controller the API drives — go-fabric's
// *controller.Controller satisfies it. Everything the API does goes
// through these routes and the client nodes they hand out.
type Backend interface {
	// Registry is the registry of the paired nodes.
	Registry() *client.Registry
	// Fabric is our fabric.
	Fabric() *commissioner.Fabric
	// Pair commissions the device target names: by its QR or manual
	// pairing code, or by a discovery identifier and its setup passcode.
	Pair(ctx context.Context, target controller.PairTarget, opts controller.PairOptions) (*client.Node, error)
	// Discover finds the commissionable devices id selects within
	// timeout (controller.Controller.Discover, go-fabric v0.12.1).
	Discover(ctx context.Context, id discovery.Identifier, timeout time.Duration) ([]client.Device, error)
	// Groups is the groups the controller sends to.
	Groups() *controller.Groups
	// BorderRouters is the registry of the Thread border routers around, nil
	// without one: get_thread_border_routers answers from it.
	BorderRouters() *controller.BorderRouterRegistry
	// ThreadDiagnostics collects the diagnostics of the Thread networks around,
	// nil when the host asks no border router
	// (controller.Config.ThreadDiagnostics): get_thread_diagnostics answers
	// from it, and thread_diagnostics_updated follows it.
	ThreadDiagnostics() *controller.ThreadDiagnostics
}

var _ Backend = (*controller.Controller)(nil)
