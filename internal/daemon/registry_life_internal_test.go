// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
)

// stopCounter replaces stopNode for one test: it counts the stops per
// node and fails them while failing is set.
type stopCounter struct {
	mu      sync.Mutex
	stops   map[*node.Node]int
	order   []*node.Node
	failing bool
}

func countStops(t *testing.T) *stopCounter {
	t.Helper()
	c := &stopCounter{stops: map[*node.Node]int{}}
	saved := stopNode
	t.Cleanup(func() { stopNode = saved })
	stopNode = func(n *node.Node, ctx context.Context) error {
		c.mu.Lock()
		c.stops[n]++
		c.order = append(c.order, n)
		failing := c.failing
		c.mu.Unlock()
		if failing {
			return errors.New("stop: the peer does not let go")
		}
		return saved(n, ctx)
	}
	return c
}

func (c *stopCounter) count(n *node.Node) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stops[n]
}

func lifeRegistry(t *testing.T) (*nodeRegistry, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.DiscardHandler)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: log})
	start := func(_ context.Context, s nodeSpec) (liveNode, error) {
		return liveNode{node: site.AddDevice(fabrictest.Topology{}).Node(), srv: bridgeapi.New(bridgeapi.Options{Logger: log, Node: s.Key})}, nil
	}
	life := newNodeLifecycle(ctx, start, newBridgeRoutes(), log)
	r, err := openRegistry(registryOptions{dir: t.TempDir(), limit: 4, primary: nodeSpec{Listen: "[::1]:0", Discriminator: 3840}, life: life})
	if err != nil {
		t.Fatal(err)
	}
	return r, ctx
}

// TestCreateRollbackThatCannotStop: a Create whose save fails and whose
// rollback cannot stop the node keeps that node held — the next Create of
// the label gets another key, and the daemon's stop stops it
// (SR-P1-life-195 a).
func TestCreateRollbackThatCannotStop(t *testing.T) {
	r, ctx := lifeRegistry(t)
	stops := countStops(t)
	nodesJSON := filepath.Join(r.dir, registryFile)
	_ = os.Remove(nodesJSON)
	if err := os.Mkdir(nodesJSON, 0o700); err != nil { // the save's rename fails
		t.Fatal(err)
	}
	stops.failing = true
	if _, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"}); err == nil {
		t.Fatal("Create with a failing save succeeded")
	}
	stops.failing = false
	stops.mu.Lock()
	held := stops.order[0] // the rollback's stop, which failed
	stops.mu.Unlock()
	if err := os.Remove(nodesJSON); err != nil {
		t.Fatal(err)
	}
	e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	if e.Key == "kitchen" {
		t.Fatal("the next Create took the key (and store) of the node still running")
	}
	r.stopAll(ctx)
	if n := stops.count(held); n < 2 {
		t.Fatalf("the held node was stopped %d times; want the rollback's and the daemon's", n)
	}
}

// TestStopAllStopsAnUnresetNode: a node whose reset and stop both failed
// in Delete still runs; the daemon's stop stops it (SR-P1-life-195 b).
func TestStopAllStopsAnUnresetNode(t *testing.T) {
	r, ctx := lifeRegistry(t)
	stops := countStops(t)
	e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	n := r.running[e.Key].live().node
	saved := resetNode
	t.Cleanup(func() { resetNode = saved })
	resetNode = func(*node.Node, context.Context) error { return errors.New("remove fabric 1: no answer") }
	stops.failing = true
	if err := r.Delete(ctx, e.Key); err == nil {
		t.Fatal("Delete with a failing reset succeeded")
	}
	stops.failing = false
	before := stops.count(n)
	r.stopAll(ctx)
	if stops.count(n) <= before {
		t.Fatal("stopAll left the unreset node running")
	}
}
