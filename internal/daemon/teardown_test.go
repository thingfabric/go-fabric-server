// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
)

// syncBuffer is a log sink the stops' goroutines may share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestTeardownBudget pins the daemon's teardown: every
// deferred stop shares one budget that starts with the first of them, a
// node whose Stop waits until its context ends stops waiting when the
// budget runs out, and both the expiry and the failed stop are logged.
func TestTeardownBudget(t *testing.T) {
	var out syncBuffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	parent, cancel := context.WithCancel(context.Background())
	td := newTeardown(parent, 200*time.Millisecond, log)
	defer td.close()
	cancel() // the signal: the teardown's context outlives it
	if err := td.context().Err(); err != nil {
		t.Fatalf("the teardown's context ended with the daemon's: %v", err)
	}
	saved := stopNode
	t.Cleanup(func() { stopNode = saved })
	stopNode = func(_ *node.Node, ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	h := &bridgeHalf{spec: nodeSpec{Key: "second"}}
	h.cur.Store(&liveNode{})
	begin := time.Now()
	done := make(chan struct{})
	go func() {
		h.stop(td.context(), log)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a hanging node stop outlived the teardown budget")
	}
	if took := time.Since(begin); took > 2*time.Second {
		t.Fatalf("the stop took %v under a 200 ms budget", took)
	}
	// A later stop gets no fresh budget.
	if td.context().Err() == nil {
		t.Fatal("the budget restarted for a later stop")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(out.String(), "fabricserver.teardown.budget_exceeded") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	for _, want := range []string{"fabricserver.node.stop_failed", "fabricserver.teardown.budget_exceeded"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %s in the log:\n%s", want, out.String())
		}
	}
}

// TestStopBoundedWhileAnEraseRuns: an erase holds its
// node's lock for its whole run under its own 30 s; the daemon's stop
// cancels it (nodeLifecycle.stopping), and the node's stop waits for it
// only within the teardown budget. Before, h.stop under a 200 ms budget
// took the erase's 3 s.
func TestStopBoundedWhileAnEraseRuns(t *testing.T) {
	for _, c := range []struct {
		name  string
		reset func(entered chan struct{}) func(*node.Node, context.Context) error
	}{
		// A reset that ends with its context: the stop's cancellation
		// ends the erase, and the stop takes the node.
		{"a reset that honours its context", func(entered chan struct{}) func(*node.Node, context.Context) error {
			return func(_ *node.Node, ctx context.Context) error {
				close(entered)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(3 * time.Second):
					return nil
				}
			}
		}},
		// A reset that does not: the stop gives up at the budget.
		{"a reset that hangs", func(entered chan struct{}) func(*node.Node, context.Context) error {
			return func(*node.Node, context.Context) error { close(entered); time.Sleep(3 * time.Second); return nil }
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			log := slog.New(slog.DiscardHandler)
			site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: log})
			savedR, savedS := resetNode, stopNode
			t.Cleanup(func() { resetNode, stopNode = savedR, savedS })
			entered := make(chan struct{})
			resetNode = c.reset(entered)
			stopNode = func(_ *node.Node, ctx context.Context) error { return ctx.Err() }
			mk := func() liveNode {
				return liveNode{node: site.AddDevice(fabrictest.Topology{}).Node(), srv: bridgeapi.New(bridgeapi.Options{Surface: matter16, Logger: log})}
			}
			start := func(context.Context, nodeSpec, func()) (liveNode, error) { return mk(), nil }
			life := newNodeLifecycle(context.Background(), start, newBridgeRoutes(), log)
			first := mk()
			h := &bridgeHalf{spec: nodeSpec{Key: "default"}, sw: fabricui.NewNodeSwitch(first.node)}
			h.cur.Store(&first)
			erased := make(chan error, 1)
			go func() { erased <- life.erase(context.Background(), h) }()
			<-entered
			life.stopping()
			td := newTeardown(context.Background(), 200*time.Millisecond, log)
			begin := time.Now()
			h.stop(td.context(), log)
			if took := time.Since(begin); took > time.Second {
				t.Fatalf("h.stop under a 200ms teardown budget took %v", took.Round(10*time.Millisecond))
			}
			if err := <-erased; err == nil {
				t.Fatal("the erase the daemon's stop cancelled succeeded and restarted the node")
			}
		})
	}
}

// TestLockWithin: lockWithin takes a free lock, gives up on a held one
// when its context ends, and leaves no lock held behind once it gave up.
func TestLockWithin(t *testing.T) {
	var mu sync.Mutex
	if !lockWithin(context.Background(), &mu) {
		t.Fatal("a free lock was not taken")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if lockWithin(ctx, &mu) {
		t.Fatal("a held lock was taken")
	}
	mu.Unlock()
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if !lockWithin(ctx2, &mu) {
		t.Fatal("the lock, released, was held by the attempt that gave up")
	}
	mu.Unlock()
}
