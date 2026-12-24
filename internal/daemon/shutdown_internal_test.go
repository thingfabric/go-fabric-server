// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"sync"
	"testing"
	"time"
)

// slowHalf takes its whole context; quickHalf records the time its
// context leaves it.
type slowHalf struct{}

func (slowHalf) Shutdown(ctx context.Context) { <-ctx.Done() }

type quickHalf struct {
	mu   sync.Mutex
	left time.Duration
}

func (q *quickHalf) Shutdown(ctx context.Context) {
	d, ok := ctx.Deadline()
	q.mu.Lock()
	defer q.mu.Unlock()
	if ok && ctx.Err() == nil {
		q.left = time.Until(d)
	}
}

// TestShutdownHalvesBounded: each half gets its own bounded shutdown —
// a controller half that uses all of its time leaves the bridge halves
// theirs, so they still send server_shutdown, and the whole step ends
// well within the 10 s a supervisor's default stop timeout leaves before
// the teardown.
func TestShutdownHalvesBounded(t *testing.T) {
	q := &quickHalf{}
	start := time.Now()
	shutdownHalves(context.Background(), slowHalf{}, []shutdowner{q, slowHalf{}})
	if took := time.Since(start); took > halfShutdownBudget+time.Second {
		t.Fatalf("the shutdown step took %s", took)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.left < halfShutdownBudget/2 {
		t.Fatalf("a bridge half had %s left of its shutdown", q.left)
	}
}
