// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
)

// TestStartIncompleteRuns: a node without a fabric that started with a step
// that failed closed runs, with a warning; it is not stopped.
func TestStartIncompleteRuns(t *testing.T) {
	r, ctx := lifeRegistry(t)
	stops := countStops(t)
	saved := startNode
	t.Cleanup(func() { startNode = saved })
	startNode = func(n *node.Node, ctx context.Context) error {
		return errors.Join(node.ErrStartIncomplete, errors.New("the stored fabrics could not be listed"), saved(n, ctx))
	}
	e, err := r.Create(ctx, fabricui.NodeSpec{Label: "kitchen"})
	if err != nil {
		t.Fatal(err)
	}
	h := r.running[e.Key]
	if ws := r.warnings(ctx); stops.count(h.live().node) != 0 || len(ws) != 1 || ws[0].Code != startIncompleteCode {
		t.Errorf("stopped %d times, warnings %+v", stops.count(h.live().node), ws)
	}
}

// pendingFixture is a lifecycle with one half made pending (pend) over a
// site node, whose start is the test's: startErr is what it answers and
// starts counts its calls.
type pendingFixture struct {
	ctx    context.Context
	life   *nodeLifecycle
	h      *bridgeHalf
	run    *liveNode
	starts atomic.Int32
}

func newPendingFixture(t *testing.T, startErr error) *pendingFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.DiscardHandler)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: log})
	f := &pendingFixture{ctx: ctx}
	savedStart := startNode
	startNode = func(*node.Node, context.Context) error { f.starts.Add(1); return startErr }
	t.Cleanup(func() { startNode = savedStart })
	f.life = newNodeLifecycle(ctx, nil, newBridgeRoutes(), log)
	t.Cleanup(f.life.stopping)
	f.h = &bridgeHalf{spec: nodeSpec{Key: "second"}}
	br := bridgeapi.New(bridgeapi.Options{Surface: matter16, Logger: log, Primed: func() { f.life.primed(ctx, f.h) }})
	n := site.AddDevice(fabrictest.Topology{}).Node()
	if err := br.Start(ctx, n); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { br.Shutdown(context.WithoutCancel(ctx)) })
	f.run = &liveNode{node: n, srv: br}
	f.life.mu.Lock()
	f.life.halves = append(f.life.halves, f.h)
	f.life.mu.Unlock()
	f.life.pend(f.h, f.run, 1)
	return f
}

// TestPendingNode: a pending node is shown pending, refuses an erase,
// starts once on Prime (a second Prime does nothing) and is then shown
// running; a start that fails is the node's warning, not pending; a
// stopped half does not start; and the bound starts a node no client
// declared for.
func TestPendingNode(t *testing.T) {
	t.Run("pending, then started by Prime", func(t *testing.T) {
		f := newPendingFixture(t, nil)
		if p, pending := f.h.sw.Pending(); !pending || p.Reason == "" {
			t.Fatalf("pending %v with reason %q", pending, p.Reason)
		}
		if err := f.life.erase(f.ctx, f.h); !errors.Is(err, errNodePending) {
			t.Fatalf("erase of a pending node: %v", err)
		}
		f.run.srv.Prime()
		f.run.srv.Prime()
		if n := f.starts.Load(); n != 1 {
			t.Fatalf("Prime started the node %d times", n)
		}
		if _, pending := f.h.sw.Pending(); pending || f.h.sw.Current() != fabricui.NodeSource(f.run.node) || f.h.pending() {
			t.Fatal("the started node is not shown running")
		}
		if ws := f.life.warnings(f.ctx); len(ws) != 0 {
			t.Fatalf("warnings of a started node: %+v", ws)
		}
	})
	t.Run("a start that fails", func(t *testing.T) {
		f := newPendingFixture(t, errors.New("listen: address in use"))
		f.run.srv.Prime()
		ws := f.life.warnings(f.ctx)
		if len(ws) != 1 || ws[0].Code != startFailedCode {
			t.Fatalf("warnings after a failed start: %+v", ws)
		}
		if _, pending := f.h.sw.Pending(); pending || f.h.pending() {
			t.Fatal("a node whose start failed is still pending")
		}
	})
	t.Run("a start with a step that failed closed", func(t *testing.T) {
		f := newPendingFixture(t, errors.Join(node.ErrStartIncomplete, errors.New("fabric 1: no identity")))
		stops := countStops(t)
		f.run.srv.Prime()
		ws := f.life.warnings(f.ctx)
		if len(ws) != 1 || ws[0].Code != startIncompleteCode || !strings.Contains(ws[0].Message, "fabric 1") {
			t.Errorf("warnings of a node that runs: %+v", ws)
		}
		if f.h.sw.Current() != fabricui.NodeSource(f.run.node) || stops.count(f.run.node) != 0 || f.h.phase != phaseRunning {
			t.Errorf("the running node was stopped %d times, phase %d", stops.count(f.run.node), f.h.phase)
		}
	})
	t.Run("a stopped half does not start", func(t *testing.T) {
		f := newPendingFixture(t, nil)
		if !f.h.stop(f.ctx, slog.New(slog.DiscardHandler)) {
			t.Fatal("the stop of a pending node failed")
		}
		f.run.srv.Prime()
		if n := f.starts.Load(); n != 0 {
			t.Fatalf("a stopped half's Prime started the node %d times", n)
		}
	})
	t.Run("the bound starts it", func(t *testing.T) {
		saved := primeBound
		primeBound = 50 * time.Millisecond
		t.Cleanup(func() { primeBound = saved })
		f := newPendingFixture(t, nil)
		eventually(t, "the node started after the bound", func() bool { return !f.h.pending() })
		if n := f.starts.Load(); n != 1 {
			t.Fatalf("the bound started the node %d times", n)
		}
	})
}
