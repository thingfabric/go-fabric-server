// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package protocol

import (
	"context"
	"sync"
)

// DefaultRequestBudget is ConnOptions.RequestBudget's default: the bytes
// of request frames one connection's calls hold at once (SR-P4-bound-83,
// decision 54). A call holds its frame, or the copy of its args the
// decode makes, until its handler returns — also while it waits for a
// lock or a device — so without a budget a connection holds MaxInFlight
// frames of up to the read limit (64 × 16 MiB). A client that sends its
// requests one by one, as the Home Assistant integration and a bridge host
// do, never reaches it.
const DefaultRequestBudget = 32 << 20

// Serve reads request frames with read until it fails or ctx ends, and
// answers each with handle on its own goroutine, as matterjs-server answers
// requests concurrently: at most maxInFlight calls at once, and while the
// calls running hold more than RequestBudget bytes of frames the reader
// stops reading until one returns — backpressure on the client, nothing is
// closed. A single frame is always admitted, so a frame larger than the
// budget runs alone. The next frame is read once handle called ready (at
// the latest when it returns): what a frame registers before it runs is in
// arrival order. Serve ends when the send path does; it returns once every
// call returned. With the reply ceiling (ConnOptions.ReplyCeiling) a
// connection holds at most about RequestBudget + ReplyCeiling bytes, plus
// the one frame the reader holds while it waits.
func (c *Conn) Serve(ctx context.Context, read func(context.Context) ([]byte, error), maxInFlight int, handle func(ctx context.Context, frame []byte, ready func())) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-c.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	if maxInFlight <= 0 {
		maxInFlight = 1
	}
	budget := c.opts.RequestBudget
	if budget <= 0 {
		budget = DefaultRequestBudget
	}
	b := &byteBudget{limit: budget, freed: make(chan struct{})}
	sem := make(chan struct{}, maxInFlight)
	var wg sync.WaitGroup
	for {
		data, err := read(ctx)
		if err != nil {
			break
		}
		c.Received()
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil || !b.take(ctx, len(data)) {
			break
		}
		ready := make(chan struct{})
		var once sync.Once
		release := func() { once.Do(func() { close(ready) }) }
		n := len(data)
		wg.Go(func() {
			defer func() { b.give(n); <-sem }()
			defer release()
			handle(ctx, data, release)
		})
		select {
		case <-ready:
		case <-ctx.Done():
		}
	}
	cancel()
	wg.Wait()
}

// byteBudget is a weighted semaphore over bytes that always admits one
// holder, however large.
type byteBudget struct {
	mu    sync.Mutex
	held  int
	limit int
	freed chan struct{}
}

// take waits until n bytes fit (or nothing is held) and takes them; false
// when ctx ended first.
func (b *byteBudget) take(ctx context.Context, n int) bool {
	for {
		b.mu.Lock()
		if b.held == 0 || b.held+n <= b.limit {
			b.held += n
			b.mu.Unlock()
			return true
		}
		freed := b.freed
		b.mu.Unlock()
		select {
		case <-freed:
		case <-ctx.Done():
			return false
		}
	}
}

func (b *byteBudget) give(n int) {
	b.mu.Lock()
	b.held -= n
	close(b.freed)
	b.freed = make(chan struct{})
	b.mu.Unlock()
}
