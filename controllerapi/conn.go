// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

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
	s  *Server
	id string
	ws *websocket.Conn
	// remote is the client's address (http.Request.RemoteAddr), which an
	// OTA upload id is bound to.
	remote string
	send   *protocol.Conn

	// listening is set once start_listening has answered; the server's
	// lock guards its reads and writes, so an event is emitted either
	// before the dump or after it.
	listening bool

	mu     sync.Mutex
	subs   map[subKey]*ownedSub
	closed atomic.Bool
	// done is closed once run returned: no call of the connection runs
	// any more.
	done chan struct{}

	// topology is set once the connection asked for get_network_topology: it
	// gets network_topology_updated from then on
	// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:147-149,
	// :819).
	topology atomic.Bool

	// thread is set once the connection issued a Thread command: it gets
	// thread_diagnostics_updated from then on (cmd_thread.go).
	thread atomic.Bool

	// cam is the connection's camera events and sessions (camera_events.go).
	cam connCamera

	// reports is set once the connection issued a report command: it
	// gets diagnostic_report from then on (reports.go).
	reports atomic.Bool
	// lastRead is the error the last read returned, for the end of the
	// connection the server's report records.
	lastRead atomic.Pointer[error]
}

// run sends server_info, then reads requests until the connection ends
// (protocol.Conn.Serve): each request runs on its own goroutine, at most
// MaxInFlight at once and within the connection's request budget, as
// matterjs-server answers requests concurrently. The next frame is read
// once this one's preamble ran (its decoding, its camera opt-ins, a camera
// start's or a keyed candidates' registration; call.ready): what a frame
// registers is in arrival order, while the calls themselves run
// concurrently.
func (c *wsConn) run(ctx context.Context) {
	defer close(c.done)
	// On connect the bare server_info object, before any response
	// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:857-861).
	c.send.SendReliable(protocol.MustEncode(c.s.serverInfo()))
	c.send.Serve(ctx, c.read, c.s.opts.MaxInFlight, func(ctx context.Context, frame []byte, ready func()) {
		c.s.handle(ctx, c, frame, ready)
	})
}

func (c *wsConn) read(ctx context.Context) ([]byte, error) {
	_, data, err := c.ws.Read(ctx)
	if err != nil {
		c.lastRead.Store(&err)
	}
	return data, err
}

// readErr is the error the last read returned, nil for none.
func (c *wsConn) readErr() error {
	if p := c.lastRead.Load(); p != nil {
		return *p
	}
	return nil
}

// reply sends the response v to the request id; one that does not encode is
// replaced by an UnknownError under the same id, so the caller's call
// resolves. matterjs-server logs such a response and sends nothing
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:841-848).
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
// (docs/websockets_api.md:877-880) — after the calls, so a subscribe that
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
