// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package protocol_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/protocol"
)

// frameFeed hands out n frames of size bytes, then blocks until ctx ends.
type frameFeed struct {
	size, n int
	read    atomic.Int64
}

func (f *frameFeed) next(ctx context.Context) ([]byte, error) {
	if int(f.read.Load()) >= f.n {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	f.read.Add(1)
	return make([]byte, f.size), nil
}

// TestServeRequestBudget is the guard of SR-P4-bound-83 in the loop both
// halves share: calls that wait hold their frames, so the reader admits
// only as many as the budget holds and stops reading — one frame beyond
// them waits in the reader — until a call returns.
func TestServeRequestBudget(t *testing.T) {
	c := protocol.NewConn(newSlowSocket(), protocol.ConnOptions{RequestBudget: 3000})
	defer c.Close()
	feed := &frameFeed{size: 1000, n: 16}
	gate := make(chan struct{})
	var running atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Serve(ctx, feed.next, 64, func(ctx context.Context, frame []byte, ready func()) {
			running.Add(1)
			defer running.Add(-1)
			ready()
			select {
			case <-gate:
			case <-ctx.Done():
			}
		})
	}()
	waitFor(t, "three calls", func() bool { return running.Load() == 3 })
	time.Sleep(50 * time.Millisecond)
	if r, n := running.Load(), feed.read.Load(); r != 3 || n != 4 {
		t.Fatalf("with a budget of 3000 bytes and frames of 1000: %d calls running, %d frames read; want 3 and 4 (one waiting in the reader)", r, n)
	}
	close(gate)
	waitFor(t, "every frame read", func() bool { return feed.read.Load() == 16 && running.Load() == 0 })
	cancel()
	<-done
}

// TestServeAdmitsOneLargeFrame: a frame above the budget runs alone, it is
// never refused.
func TestServeAdmitsOneLargeFrame(t *testing.T) {
	c := protocol.NewConn(newSlowSocket(), protocol.ConnOptions{RequestBudget: 100})
	defer c.Close()
	feed := &frameFeed{size: 1000, n: 2}
	gate := make(chan struct{})
	var running, ran atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Serve(ctx, feed.next, 64, func(ctx context.Context, frame []byte, ready func()) {
			running.Add(1)
			ran.Add(1)
			defer running.Add(-1)
			<-gate
		})
	}()
	waitFor(t, "the first call", func() bool { return running.Load() == 1 })
	time.Sleep(50 * time.Millisecond)
	if r := running.Load(); r != 1 {
		t.Fatalf("%d calls of 1000 bytes running under a budget of 100; want 1", r)
	}
	close(gate)
	waitFor(t, "both calls", func() bool { return ran.Load() == 2 })
	cancel()
	<-done
}

// TestServeEndsWithTheSendPath: a send path that ends (an overflow, a
// failed write) ends the reader and the calls, and Serve returns once they
// did.
func TestServeEndsWithTheSendPath(t *testing.T) {
	c := protocol.NewConn(newSlowSocket(), protocol.ConnOptions{})
	feed := &frameFeed{size: 10, n: 1}
	var mu sync.Mutex
	var callErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Serve(context.Background(), feed.next, 4, func(ctx context.Context, frame []byte, ready func()) {
			<-ctx.Done()
			mu.Lock()
			callErr = ctx.Err()
			mu.Unlock()
		})
	}()
	waitFor(t, "the frame", func() bool { return feed.read.Load() == 1 })
	c.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Serve still running after the send path ended")
	}
	mu.Lock()
	defer mu.Unlock()
	if !errors.Is(callErr, context.Canceled) {
		t.Fatalf("the call's context: %v, want canceled", callErr)
	}
}
