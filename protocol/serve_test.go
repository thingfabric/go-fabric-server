// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package protocol_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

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

// TestServeRequestBudget holds the request budget in the loop both halves
// share: calls that wait hold their frames, so the reader admits only as many
// as the budget holds and stops reading — one frame beyond them waits in the
// reader — until a call returns.
func TestServeRequestBudget(t *testing.T) {
	// Frames above the small-frame limit, so the lane takes none of them.
	size := protocol.SmallFrameLimit + 1
	c := protocol.NewConn(t.Context(), newSlowSocket(), protocol.ConnOptions{RequestBudget: 3 * size})
	defer c.Close()
	feed := &frameFeed{size: size, n: 16}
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
		t.Fatalf("with a budget of three frames: %d calls running, %d frames read; want 3 and 4 (one waiting in the reader)", r, n)
	}
	close(gate)
	waitFor(t, "every frame read", func() bool { return feed.read.Load() == 16 && running.Load() == 0 })
	cancel()
	<-done
}

// TestServeCountsElements: a frame of small elements counts as what decoding
// makes of it, so few of them fill a budget that holds many of their bytes.
func TestServeCountsElements(t *testing.T) {
	frame := []byte("[" + strings.Repeat("0,", protocol.SmallFrameLimit) + "0]")
	c := protocol.NewConn(t.Context(), newSlowSocket(), protocol.ConnOptions{RequestBudget: 2 * protocol.DecodedBytes(frame)})
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	var running, read atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Serve(ctx, func(ctx context.Context) ([]byte, error) {
			if read.Add(1) > 8 {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return frame, nil
		}, 64, func(ctx context.Context, _ []byte, ready func()) {
			running.Add(1)
			ready()
			<-ctx.Done()
		})
	}()
	waitFor(t, "a frame waiting in the reader", func() bool { return read.Load() >= 3 && running.Load() >= 2 })
	time.Sleep(50 * time.Millisecond)
	if r, n := running.Load(), read.Load(); r != 2 || n != 3 {
		t.Errorf("%d calls running, %d frames read; want 2 and 3", r, n)
	}
	cancel()
	<-done
}

// TestServeAdmitsOneLargeFrame: a frame above the budget runs alone, it is
// never refused.
func TestServeAdmitsOneLargeFrame(t *testing.T) {
	c := protocol.NewConn(t.Context(), newSlowSocket(), protocol.ConnOptions{RequestBudget: 100})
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
	c := protocol.NewConn(t.Context(), newSlowSocket(), protocol.ConnOptions{})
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

// scriptedFeed hands out the frames sent on it, one by one.
type scriptedFeed struct {
	frames chan []byte
	read   atomic.Int64
}

func (f *scriptedFeed) next(ctx context.Context) ([]byte, error) {
	select {
	case d := <-f.frames:
		f.read.Add(1)
		return d, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TestServeSmallFrameLane holds the small-frame lane: a small frame is
// answered while large calls hold every slot or the byte budget — a bridge
// host's result behind sets that wait for a declare — and the lane is bounded:
// past its SmallFrameSlots calls a small frame waits as well, until a call
// returns.
func TestServeSmallFrameLane(t *testing.T) {
	large := protocol.SmallFrameLimit + 1
	for _, tc := range []struct {
		name          string
		budget, slots int
		fill          int64 // large calls that take the main share
	}{
		{"slots full", 0, 2, 2},
		{"budget full", large, 64, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := protocol.NewConn(t.Context(), newSlowSocket(), protocol.ConnOptions{RequestBudget: tc.budget})
			defer c.Close()
			feed := &scriptedFeed{frames: make(chan []byte, 64)}
			gate := make(chan struct{})
			var largeRunning, smallRunning, answered atomic.Int64
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				c.Serve(ctx, feed.next, tc.slots, func(ctx context.Context, frame []byte, ready func()) {
					ready()
					switch {
					case len(frame) > protocol.SmallFrameLimit:
						largeRunning.Add(1)
						defer largeRunning.Add(-1)
					case frame[0] == 'w':
						smallRunning.Add(1)
						defer smallRunning.Add(-1)
					default:
						answered.Add(1)
						return
					}
					select {
					case <-gate:
					case <-ctx.Done():
					}
				})
			}()
			for range tc.fill {
				feed.frames <- make([]byte, large)
			}
			waitFor(t, "the main share taken", func() bool { return largeRunning.Load() == tc.fill })
			feed.frames <- []byte("result")
			waitFor(t, "a small frame answered behind the full share", func() bool { return answered.Load() == 1 })
			for range protocol.SmallFrameSlots {
				feed.frames <- []byte("wait")
			}
			waitFor(t, "the lane taken", func() bool { return smallRunning.Load() == protocol.SmallFrameSlots })
			feed.frames <- []byte("result")
			time.Sleep(50 * time.Millisecond)
			if n := answered.Load(); n != 1 {
				t.Fatalf("%d small frames answered with the lane full; want 1 (the lane is bounded)", n)
			}
			close(gate)
			waitFor(t, "the waiting small frame answered", func() bool { return answered.Load() == 2 })
			cancel()
			<-done
		})
	}
}

// TestServeParkedReaderKeepsConnection runs over a real WebSocket pair: a peer
// that answers every ping is not terminated while the reader is parked behind
// calls that do not return — the pongs are not read then — and the connection
// serves again once they return.
func TestServeParkedReaderKeepsConnection(t *testing.T) {
	const keepalive = 100 * time.Millisecond
	gate := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(gate) }) }
	defer open()
	conns := make(chan *protocol.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ws.SetReadLimit(1 << 20)
		c := protocol.NewConn(t.Context(), protocol.WebSocket(ws), protocol.ConnOptions{Keepalive: keepalive})
		defer c.Close()
		conns <- c
		c.Serve(r.Context(), func(ctx context.Context) ([]byte, error) {
			_, d, err := ws.Read(ctx)
			return d, err
		}, 1, func(ctx context.Context, frame []byte, ready func()) {
			ready()
			if len(frame) > protocol.SmallFrameLimit {
				select {
				case <-gate:
				case <-ctx.Done():
				}
			}
			c.SendReliable([]byte("answer"))
		})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer cl.CloseNow()
	answers := make(chan struct{}, 8)
	go func() { // the client reads, so it answers every ping
		for {
			if _, _, err := cl.Read(ctx); err != nil {
				return
			}
			answers <- struct{}{}
		}
	}()
	c := <-conns
	big := make([]byte, protocol.SmallFrameLimit+1)
	for range 2 { // one call holds the only slot, the reader parks on the next
		if err := cl.Write(ctx, websocket.MessageText, big); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-c.Done():
		t.Fatal("the connection was terminated while the reader was parked and the peer answered every ping")
	case <-time.After(20 * keepalive):
	}
	open()
	for range 2 {
		select {
		case <-answers:
		case <-ctx.Done():
			t.Fatal("no answer after the park ended")
		}
	}
	if err := cl.Write(ctx, websocket.MessageText, []byte("small")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-answers:
	case <-ctx.Done():
		t.Fatal("the connection does not serve after the park")
	}
}
