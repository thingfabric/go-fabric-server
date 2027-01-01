// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"thingfabric.dev/go-fabric/client/exchange"
	"thingfabric.dev/go-fabric/controller/client"
)

// fakeRemover ends a decommission with err and counts what it forgets.
type fakeRemover struct {
	err       error
	forgotten int
}

func (f *fakeRemover) Decommission(context.Context, *client.Node) error { return f.err }
func (f *fakeRemover) Forget(context.Context, *client.Node) error       { f.forgotten++; return nil }

// TestRemoveNodeForgetsOnlyAnInterruptedRemoval: a node is forgotten without its
// device only when an earlier removal of it was cut short and the device is not
// reached. A device that refuses, or that no removal was sent to before, keeps
// its node.
func TestRemoveNodeForgetsOnlyAnInterruptedRemoval(t *testing.T) {
	silent := fmt.Errorf("peer: %w", exchange.ErrRetransmissionLimit)
	refused := errors.New("removing the node failed with status 11")
	for name, c := range map[string]struct {
		err        error
		unfinished bool
		forget     bool
		ended      bool // the request's context ended
		forgotten  int
	}{
		"cut short before, not reached":         {err: silent, unfinished: true, forgotten: 1},
		"cut short before, refused":             {err: refused, unfinished: true},
		"cut short before, the request ended":   {err: silent, unfinished: true, ended: true},
		"cut short before, removed":             {unfinished: true},
		"cut short before, the registry closed": {err: fmt.Errorf("%w: %w", client.ErrClosed, silent), unfinished: true},
		"not reached":                           {err: silent},
		"forget, not reached":                   {err: silent, forget: true, forgotten: 1},
		"forget, asleep":                        {err: &client.ICDPeerAsleepError{}, forget: true, forgotten: 1},
		"forget, refused":                       {err: refused, forget: true, forgotten: 1},
		"forget, removed":                       {forget: true},
		"forget, the registry closed":           {err: client.ErrClosed, forget: true},
		"forget, another removal under way":     {err: client.ErrFabricOperationInProgress, forget: true},
		"forget, the store refuses":             {err: client.ErrNotPersisted, forget: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if c.ended {
				cancel()
			}
			s := &Server{log: slog.New(slog.DiscardHandler)}
			reg := &fakeRemover{err: c.err}
			err := s.removeNode(ctx, reg, new(client.Node), c.unfinished, c.forget)
			want := c.err
			if c.forgotten > 0 {
				want = nil
			}
			if !errors.Is(err, want) || (want == nil && err != nil) || reg.forgotten != c.forgotten {
				t.Errorf("error %v, forgotten %d; want %v, %d", err, reg.forgotten, want, c.forgotten)
			}
		})
	}
}
