// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// teardownBudget bounds the whole teardown after the API's shutdown: the
// camera service, the controller, every device node. A stop that waits on
// a peer (a BLE peripheral, a subscription) until its context ends does
// not keep the process up past it.
const teardownBudget = 30 * time.Second

// teardown is the one context the daemon's deferred stops share. It
// outlives the daemon's context (the signal that started the shutdown)
// and runs out teardownBudget after the first stop asked for it; its
// expiry is logged.
type teardown struct {
	base   context.Context
	budget time.Duration
	log    *slog.Logger

	once   sync.Once
	ctx    context.Context
	cancel context.CancelFunc
}

func newTeardown(base context.Context, budget time.Duration, log *slog.Logger) *teardown {
	return &teardown{base: context.WithoutCancel(base), budget: budget, log: log}
}

// context is the teardown's context; the first call starts the budget.
func (t *teardown) context() context.Context {
	t.once.Do(func() {
		t.ctx, t.cancel = context.WithTimeout(t.base, t.budget)
		context.AfterFunc(t.ctx, func() {
			if errors.Is(t.ctx.Err(), context.DeadlineExceeded) {
				t.log.Warn("fabricserver.teardown.budget_exceeded", slog.Duration("budget", t.budget),
					slog.String("reason", "a stop did not finish within the teardown budget; the stops that take its context give up waiting (an erase or a node deletion in flight among them), only a close without a context still runs to its end"))
			}
		})
	})
	return t.ctx
}

// close releases the budget's timer; Run defers it first, so it runs
// after every stop, and its log line fabricserver.teardown.done is the
// daemon's last: an operator or a supervisor's stop check (the add-on
// image's CI stop step) reads it as "every stop has returned", where
// fabricserver.stopped is logged before the deferred stops run.
func (t *teardown) close() {
	t.once.Do(func() {}) // a teardown nobody asked for has nothing to release
	if t.cancel != nil {
		t.cancel()
	}
	t.log.Info("fabricserver.teardown.done")
}
