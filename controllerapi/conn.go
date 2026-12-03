// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/coder/websocket"

	"thingfabric.dev/go-fabric-server/protocol"
)

// wsConn is one client connection.
type wsConn struct {
	s    *Server
	id   string
	ws   *websocket.Conn
	send *protocol.Conn
	sem  chan struct{}

	// listening is set once start_listening has answered; the server's
	// lock guards its reads and writes, so an event is emitted either
	// before the dump or after it.
	listening bool

	mu     sync.Mutex
	subs   map[subKey]*ownedSub
	closed atomic.Bool
	wg     sync.WaitGroup
	// done is closed once run returned: no call of the connection runs
	// any more.
	done chan struct{}

	// topology is set once the connection asked for get_network_topology:
	// it gets network_topology_updated from then on
	// (WebSocketControllerHandler.ts:2220-2229).
	topology atomic.Bool

	// cam is the connection's camera events and sessions (camera_events.go).
	cam connCamera
}

// run sends server_info, then reads requests until the connection ends.
// Each request runs on its own goroutine, at most MaxInFlight at once, as
// matterjs-server answers requests concurrently.
func (c *wsConn) run(ctx context.Context) {
	defer close(c.done)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-c.send.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	// On connect the bare server_info object, before any response
	// (WebSocketControllerHandler.ts:862-866).
	c.send.SendReliable(protocol.MustEncode(c.s.serverInfo()))
	for {
		_, data, err := c.ws.Read(ctx)
		if err != nil {
			break
		}
		c.send.Received()
		select {
		case c.sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		// The next frame is read once this one's preamble ran (its
		// decoding, its camera opt-ins, a camera start's or a keyed
		// candidates' registration; call.ready): what a frame registers is
		// in arrival order, while the calls themselves run concurrently.
		ready := make(chan struct{})
		c.wg.Add(1)
		go func() {
			defer func() { <-c.sem; c.wg.Done() }()
			c.s.handle(ctx, c, data, ready)
		}()
		select {
		case <-ready:
		case <-ctx.Done():
		}
	}
	cancel()
	c.wg.Wait()
}

// reply sends the response v to the request id; one that does not encode
// is replaced by an UnknownError under the same id, so the caller's call
// resolves (WebSocketControllerHandler.ts:1152-1155).
func (c *wsConn) reply(id protocol.MessageID, v any) {
	b, err := protocol.Encode(v)
	if err != nil {
		c.s.log.Error("fabricserver.ws.encode", slog.String("conn", c.id), slog.Any("err", err))
		e := protocol.Errorf(protocol.UnknownError, "the response could not be encoded: %v", err)
		e.MessageID = id
		b = protocol.MustEncode(e)
	}
	c.send.SendReliable(b)
}

// close ends the connection: the send path stops, the socket closes,
// the calls in flight end with it (waited for within ctx), and then its
// subscriptions close without subscription_ended
// (docs/websockets_api.md:786-789) — after the calls, so a subscribe that
// returned meanwhile is closed too.
func (c *wsConn) close(ctx context.Context, code websocket.StatusCode, reason string) {
	if !c.closed.CompareAndSwap(false, true) {
		return
	}
	c.s.mu.Lock()
	delete(c.s.conns, c)
	c.s.mu.Unlock()
	c.s.releaseLabel(c)
	c.send.Close()
	_ = c.ws.Close(code, reason)
	select {
	case <-c.done:
	case <-ctx.Done():
	}
	c.closeSubs()
	c.s.cameraReleased(ctx, c)
}

// closeSubs closes the connection's subscriptions without
// subscription_ended; ServeHTTP calls it once more after run returned,
// for one a call registered after close gave up waiting.
func (c *wsConn) closeSubs() {
	c.mu.Lock()
	subs := c.subs
	c.subs = map[subKey]*ownedSub{}
	c.mu.Unlock()
	for _, o := range subs {
		o.close(false)
	}
}
