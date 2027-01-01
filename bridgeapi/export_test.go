// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"

	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/surface"
)

// HasClient reports whether a bridge client holds the half: a test that
// closes its client waits on it instead of sleeping.
func (s *Server) HasClient() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil
}

// SetBatchAdd replaces node.Batch.Add for one test; the returned function
// restores it.
func SetBatchAdd(f func(bt *node.Batch, ep node.Endpoint) error) (restore func()) {
	prev := batchAdd
	batchAdd = f
	return func() { batchAdd = prev }
}

// SetBatchReplace replaces node.Batch.Replace for one test; the returned
// function restores it.
func SetBatchReplace(f func(bt *node.Batch, key device.SourceKey, ep node.Endpoint) error) (restore func()) {
	prev := batchReplace
	batchReplace = f
	return func() { batchReplace = prev }
}

// SetBatchRemove replaces node.Batch.Remove for one test; the returned
// function restores it.
func SetBatchRemove(f func(bt *node.Batch, key device.SourceKey) error) (restore func()) {
	prev := batchRemove
	batchRemove = f
	return func() { batchRemove = prev }
}

// SetBatchForget replaces node.Batch.Forget for one test; the returned
// function restores it.
func SetBatchForget(f func(bt *node.Batch, key device.SourceKey) error) (restore func()) {
	prev := batchForget
	batchForget = f
	return func() { batchForget = prev }
}

// HoldDeclarations takes declMu as a long declare would; the returned
// function lets it go.
func (s *Server) HoldDeclarations() (release func()) {
	s.declMu.Lock()
	return s.declMu.Unlock
}

// SetAggregatorRetained replaces node.Aggregator.Retained for one test; the
// returned function restores it.
func SetAggregatorRetained(f func(ctx context.Context, a *node.Aggregator) ([]node.RetainedEndpoint, error)) (restore func()) {
	prev := aggregatorRetained
	aggregatorRetained = f
	return func() { aggregatorRetained = prev }
}

// SetAggregatorForget replaces node.Aggregator.Forget as forget calls it; the
// returned function restores it.
func SetAggregatorForget(f func(ctx context.Context, a *node.Aggregator, key device.SourceKey) error) (restore func()) {
	prev := aggregatorForget
	aggregatorForget = f
	return func() { aggregatorForget = prev }
}

// matter16 are the policies of the tests' nodes, kitsProfile their version's
// profile and kits its clusters.
var (
	matter16       = surface.Policies{Version: surface.Matter16}
	kitsProfile, _ = surface.Matter16.Profile()
	kits           = kitsAt(surface.Matter16, kitsProfile)
)
