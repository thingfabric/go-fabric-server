// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/node"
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

// TestTeardownBudget pins the daemon's teardown (SR-P1-conc-113): every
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
