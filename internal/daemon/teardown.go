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

// stopBudget bounds the daemon's whole stop, from the signal to the process's
// end: below the 60 s the add-on (addon/config.yaml, timeout), the systemd
// unit (TimeoutStopSec) and the documented container commands (--stop-timeout)
// wait before they kill it. A variable so a test can shorten it.
var stopBudget = 50 * time.Second

// lastReserve is the part of stopBudget kept for what comes after the stops
// that take a context: the stores' snapshots and the closes. A variable so a
// test can shorten it.
var lastReserve = 10 * time.Second

// stepGrace is what a stop gets that begins once the context ran out, so that
// one which hangs costs the others no more than that.
const stepGrace = time.Second

// teardown is the one deadline of the daemon's stop. Its context outlives the
// daemon's (the signal that started the stop) and runs out budget after the
// first stop asked for it, which is logged; reserve after that the stop is over,
// whatever still runs (step).
type teardown struct {
	base            context.Context
	budget, reserve time.Duration
	log             *slog.Logger

	once sync.Once
	ctx  context.Context
	// end is the end of the whole stop.
	end    context.Context
	cancel func()
}

func newTeardown(base context.Context, budget time.Duration, log *slog.Logger) *teardown {
	return &teardown{base: context.WithoutCancel(base), budget: budget, log: log}
}

// context is the teardown's context; the first call starts the budget.
func (t *teardown) context() context.Context {
	t.once.Do(func() {
		end, cancelEnd := context.WithTimeout(t.base, t.budget+t.reserve)
		ctx, cancel := context.WithTimeout(t.base, t.budget)
		t.ctx, t.end, t.cancel = ctx, end, func() { cancel(); cancelEnd() }
		context.AfterFunc(t.ctx, func() {
			if errors.Is(t.ctx.Err(), context.DeadlineExceeded) {
				t.log.Warn("fabricserver.teardown.budget_exceeded", slog.Duration("budget", t.budget),
					slog.String("reason", "a stop did not finish within the teardown budget; what is left gives up waiting (an erase or a node deletion in flight among it)"))
			}
		})
	})
	return t.ctx
}

// within is a part of the stop's context: at most d, and never past it.
func (t *teardown) within(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(t.context(), d)
}

// step runs one stop and waits for it: for at most half of the budget that is
// left, so that one which hangs leaves the stores' closes after it time, then
// another stepGrace, and never past the end of the whole stop. One that does
// not return by then, a close that takes no context, is left behind and logged:
// the process ends without it.
func (t *teardown) step(name string, stop func(context.Context) error) {
	ctx, cancel := t.context(), context.CancelFunc(func() {})
	if end, ok := ctx.Deadline(); ok {
		ctx, cancel = context.WithTimeout(ctx, max(time.Until(end)/2, stepGrace))
	}
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- stop(ctx) }()
	select {
	case err := <-done:
		t.failed(name, err)
		return
	case <-ctx.Done():
	}
	grace := time.NewTimer(stepGrace)
	defer grace.Stop()
	select {
	case err := <-done:
		t.failed(name, err)
	case <-grace.C:
		t.failed(name, errors.New("it did not return in time and is left behind"))
	case <-t.end.Done():
		t.failed(name, errors.New("the whole stop's time ran out: it is left behind"))
	}
}

// last runs what comes after every stop and may use all the time that is left.
func (t *teardown) last(name string, f func()) {
	t.context()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-t.end.Done():
		t.failed(name, errors.New("the whole stop's time ran out before it ended"))
	}
}

func (t *teardown) failed(name string, err error) {
	if err != nil {
		t.log.Warn("fabricserver.stop.failed", slog.String("part", name), slog.Any("error", err))
	}
}

// close releases the budget's timer; Run defers it first, so it runs
// after every stop, and its log line fabricserver.teardown.done is the
// daemon's last: an operator or a supervisor's stop check (the add-on
// image's CI stop step) reads it as "every stop has returned", where
// fabricserver.stopped is logged before the deferred stops run.
func (t *teardown) close() {
	t.release()
	t.log.Info("fabricserver.teardown.done")
}

// release is close without its log line: for a part of the daemon that is taken
// down alone.
func (t *teardown) release() {
	t.once.Do(func() {}) // a teardown nobody asked for has nothing to release
	if t.cancel != nil {
		t.cancel()
	}
}
