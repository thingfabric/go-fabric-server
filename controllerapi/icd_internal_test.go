// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"errors"
	"testing"
)

// fakeAutoSubscriber persists the choice before its sync fails, as
// go-fabric's client.Node.SetAutoSubscribe does.
type fakeAutoSubscriber struct {
	on      bool
	failOff bool
	calls   []bool
}

func (f *fakeAutoSubscriber) SetAutoSubscribe(ctx context.Context, on bool) error {
	f.calls = append(f.calls, on)
	f.on = on
	if err := ctx.Err(); err != nil {
		return err
	}
	if !on && f.failOff {
		return errors.New("the peer does not answer")
	}
	return nil
}

// TestResubscribeRestores pins resync_icd's restart of the server's
// subscription: a failed switch-off — the peer does not
// answer, or the client's context ends — still leaves the node with its
// subscription on, so it is never persisted off.
func TestResubscribeRestores(t *testing.T) {
	f := &fakeAutoSubscriber{on: true, failOff: true}
	if err := resubscribe(context.Background(), context.Background(), f); err == nil {
		t.Fatal("the failed switch-off is not reported")
	}
	if !f.on {
		t.Fatalf("auto-subscribe left off after a failed switch-off (calls %v)", f.calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f = &fakeAutoSubscriber{on: true}
	if err := resubscribe(ctx, context.Background(), f); err == nil {
		t.Fatal("the cancelled context is not reported")
	}
	if !f.on {
		t.Fatalf("auto-subscribe left off after the context ended (calls %v)", f.calls)
	}
	f = &fakeAutoSubscriber{on: true}
	if err := resubscribe(context.Background(), context.Background(), f); err != nil || !f.on || len(f.calls) != 2 {
		t.Fatalf("plain resync: %v on=%v calls %v", err, f.on, f.calls)
	}
}
