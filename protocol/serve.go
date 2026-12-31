// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol

import (
	"context"
	"sync"
)

// DefaultRequestBudget is ConnOptions.RequestBudget's default: the bytes
// one connection's calls hold at once, each frame counted as what decoding
// makes of it ([DecodedBytes]). A call holds its
// frame, or the copy of its args the decode makes, until its handler returns —
// also while it waits for a lock or a device — so without a budget a
// connection holds MaxInFlight frames of up to the read limit (64 × 16 MiB). A
// client that sends its requests one by one, as the Home Assistant integration
// and a bridge host do, never reaches it.
const DefaultRequestBudget = 32 << 20

// The small-frame lane of [Conn.Serve]: a frame of at most SmallFrameLimit
// bytes is admitted into a reserve of SmallFrameSlots calls of its own when
// the slots and the byte budget are taken, so a short request — a bridge
// host's result, a server_info — is answered while long calls hold the
// connection's share. The lane is keyed on the size alone; the reader knows no
// command, so short requests that wait fill the lane as well, and past
// SmallFrameSlots of them a short request waits too. It holds at most
// SmallFrameSlots × SmallFrameLimit bytes of frames (1 MiB) past the budget,
// which is about 33 MiB when they are nothing but small elements
// ([DecodedBytes]).
const (
	SmallFrameLimit = 64 << 10
	SmallFrameSlots = 16
)

// Serve reads request frames with read until it fails or ctx ends, and
// answers each with handle on its own goroutine, as matterjs-server answers
// requests concurrently: at most maxInFlight calls at once, and a frame that
// would take the calls running past RequestBudget bytes, counted decoded
// ([DecodedBytes]), waits until one returns. A frame of at most SmallFrameLimit bytes that does
// not fit goes into the small-frame lane instead, while one of its
// SmallFrameSlots is free; only when that is full too does the reader
// stop reading (it is parked; a frame behind one the reader holds
// waits behind it, so frames are admitted in arrival order) — backpressure on the client, nothing is
// closed: while the reader is parked the keepalive does not count the
// pings it sends ([Conn.onKeepalive]), because a pong is read only by
// the reader. A peer that died during a park is found by the first read
// after it, and a park ends when a call of the server's returns. A single
// frame is always admitted, so a frame larger than the budget runs alone.
// The next frame is read once handle called ready (at the latest when it
// returns): what a frame registers before it runs is in arrival order.
// Serve ends when the send path does; it returns once every call
// returned. With the reply ceiling (ConnOptions.ReplyCeiling) a connection
// holds at most about RequestBudget + the lane + ReplyCeiling +
// SignalCeiling bytes, plus the one frame the reader holds while it waits.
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
	a := &admission{limit: budget, slots: maxInFlight, smallSlots: SmallFrameSlots, freed: make(chan struct{})}
	var wg sync.WaitGroup
	for {
		data, err := read(ctx)
		if err != nil {
			break
		}
		c.Received()
		n := DecodedBytes(data)
		fits := len(data) <= SmallFrameLimit
		small, ok := a.try(n, fits)
		if !ok {
			c.setParked(true)
			small, ok = a.wait(ctx, n, fits)
			c.setParked(false)
		}
		if !ok || ctx.Err() != nil {
			if ok {
				a.give(small, n)
			}
			break
		}
		ready := make(chan struct{})
		var once sync.Once
		release := func() { once.Do(func() { close(ready) }) }
		wg.Go(func() {
			defer a.give(small, n)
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

// admission is Serve's gate: the call slots and the byte budget, which
// always admit one call however large, and the small-frame lane past
// both.
type admission struct {
	mu         sync.Mutex
	held       int // bytes of the calls in the main share
	running    int // calls in the main share
	limit      int
	slots      int
	small      int // calls in the small-frame lane
	smallSlots int
	freed      chan struct{}
}

// try admits a frame counted as n bytes if it fits now, one that fits the lane
// there when the budget is taken; small reports the lane.
func (a *admission) try(n int, fits bool) (small, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.running < a.slots && (a.held == 0 || a.held+n <= a.limit):
		a.running++
		a.held += n
		return false, true
	case fits && a.small < a.smallSlots:
		a.small++
		return true, true
	}
	return false, false
}

// wait is try once the frame fits; ok is false when ctx ended first.
func (a *admission) wait(ctx context.Context, n int, fits bool) (small, ok bool) {
	for {
		a.mu.Lock()
		freed := a.freed
		a.mu.Unlock()
		if small, ok := a.try(n, fits); ok {
			return small, true
		}
		select {
		case <-freed:
		case <-ctx.Done():
			return false, false
		}
	}
}

func (a *admission) give(small bool, n int) {
	a.mu.Lock()
	if small {
		a.small--
	} else {
		a.running--
		a.held -= n
	}
	close(a.freed)
	a.freed = make(chan struct{})
	a.mu.Unlock()
}
