// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

// Structure: parallel to packages/ws-controller/src/server/WebSocketControllerHandler.ts (matterjs-server) — the order of its steps is the behaviour, held by TestSubscribeMode.

package controllerapi

import (
	"context"
	"strconv"
	"sync"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// subKey names a subscription by its node too: two devices may assign the same id
// (docs/websockets_api.md:865-867).
type subKey struct {
	node datatype.NodeID
	id   uint32
}

// ownedSub is a subscription a connection opened with subscribe. The
// priming report answers subscribe; later reports go to the owner as
// subscription_report, also when it does not listen, and only after the
// subscribe response was sent.
type ownedSub struct {
	conn   *wsConn
	node   *client.Node
	nodeID datatype.NodeID

	mu        sync.Mutex
	sub       *client.Subscription
	key       subKey
	opened    bool // Subscribe returned, the subscription open
	responded bool // the subscribe response was sent
	priming   []*client.Report
	pending   []*client.Report
	byUs      bool // closed by unsubscribe, the connection or shutdown
	lossy     bool // a report was dropped; guarded by the connection's send lock
	ended     bool
}

// onReport is the subscription's Updated: it queues or sends the report
// and never fails (go-fabric's Updated returns the caller's own
// processing error; this one has none).
func (o *ownedSub) onReport(_ context.Context, rep *client.Report) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case o.ended:
	case !o.opened:
		o.priming = append(o.priming, rep)
	case !o.responded:
		o.pending = append(o.pending, rep)
	default:
		o.sendReportLocked(rep)
	}
	return nil
}

// sendReportLocked sends subscription_report, droppable under
// backpressure (docs/websockets_api.md:2248-2252). A dropped one ends the
// subscription: what it reported may not come again, and the subscription_ended
// tells the client to subscribe anew.
func (o *ownedSub) sendReportLocked(rep *client.Report) {
	d := newReportData()
	d.add(o.node.Version(), o.nodeID, rep)
	data := struct {
		NodeID         uint64 `json:"node_id"`
		SubscriptionID uint32 `json:"subscription_id"`
		reportData
	}{uint64(o.nodeID), o.key.id, d}
	o.conn.send.SendDroppable(o.conn.s.eventFrame("subscription_report", data), func() {
		if !o.lossy {
			o.lossy = true
			go o.close(true)
		}
	})
}

// respondedNow flushes the reports that arrived between Subscribe and its
// response, and the end if that came too: the client knows the id by now.
func (o *ownedSub) respondedNow() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.responded = true
	for _, rep := range o.pending {
		o.sendReportLocked(rep)
	}
	o.pending = nil
	if o.ended && !o.byUs {
		o.sendEnded()
	}
}

// onClosed is the subscription's end: unless the connection itself ended it, it
// is announced with subscription_ended, never dropped
// (docs/websockets_api.md:2250, :2254-2263), after the subscribe response. An
// end before Subscribe returned is that command's to report.
func (o *ownedSub) onClosed() {
	o.mu.Lock()
	if o.ended {
		o.mu.Unlock()
		return
	}
	o.ended = true
	byUs, opened, responded := o.byUs, o.opened, o.responded
	o.mu.Unlock()
	if !opened {
		return
	}
	o.conn.mu.Lock()
	if o.conn.subs[o.key] == o {
		delete(o.conn.subs, o.key)
	}
	o.conn.mu.Unlock()
	if byUs || !responded {
		return
	}
	o.sendEnded()
}

func (o *ownedSub) sendEnded() {
	data := map[string]any{"node_id": o.nodeID, "subscription_id": o.key.id}
	o.conn.send.SendOrdered(o.conn.s.eventFrame("subscription_ended", data), false)
}

// close ends the subscription; announce sends subscription_ended (a node
// removal, a lost report), otherwise the end is the connection's own, also when
// both come at once.
func (o *ownedSub) close(announce bool) {
	o.mu.Lock()
	o.byUs = o.byUs || !announce
	sub := o.sub
	o.mu.Unlock()
	if sub != nil {
		sub.Close()
	}
	o.onClosed()
}

// endNodeSubscriptions ends every subscription to a removed node; the
// caller holds s.mu.
func (s *Server) endNodeSubscriptions(nodeID datatype.NodeID) {
	for c := range s.conns {
		c.mu.Lock()
		var subs []*ownedSub
		for k, o := range c.subs {
			if k.node == nodeID {
				subs = append(subs, o)
			}
		}
		c.mu.Unlock()
		for _, o := range subs {
			go o.close(true)
		}
	}
}

// subscribeNode is a node's subscribe, and subscribed runs once the
// subscription is registered; variables for the tests, whose devices do not
// end one in between.
var (
	subscribeNode = (*client.Node).Subscribe
	subscribed    = func(*client.Subscription) {}
)

// cmdSubscribe opens a subscription owned by the connection
// (docs/websockets_api.md:821-884); only with --disable-auto-subscription.
func cmdSubscribe(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	if !s.opts.DisableAutoSubscription {
		return nil, invalidArgs(c.req.Command, "only available with the server running with --disable-auto-subscription")
	}
	var a struct {
		readArgs
		MinInterval       *uint16 `json:"min_interval"`
		MaxInterval       *uint16 `json:"max_interval"`
		KeepSubscriptions bool    `json:"keep_subscriptions"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	n, nodeID, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	// The server's own subscription of the node (enable_auto_subscription)
	// does not keep other subscriptions (docs/websockets_api.md:945-949).
	if s.keepsAutoSubscription(n, nodeID) {
		return nil, invalidArgs(c.req.Command, "node %d has the server's own subscription (enable_auto_subscription); disable it first", nodeID)
	}
	paths, perr := a.request(c.req.Command)
	if perr != nil {
		return nil, perr
	}
	if a.MinInterval == nil || a.MaxInterval == nil {
		return nil, invalidArgs(c.req.Command, "min_interval and max_interval are required")
	}
	if *a.MaxInterval < *a.MinInterval {
		return nil, invalidArgs(c.req.Command, "max_interval must not be below min_interval")
	}
	o := &ownedSub{conn: c.conn, node: n, nodeID: nodeID}
	req := client.SubscribeRequest{
		Attributes: paths.Attributes, Events: paths.Events, EventFilters: paths.EventFilters,
		DataVersionFilters: paths.DataVersionFilters, NoFabricFilter: paths.NoFabricFilter,
		ReplaceSubscriptions: !a.KeepSubscriptions,
		MinIntervalFloor:     client.Interval(time.Duration(*a.MinInterval) * time.Second),
		MaxIntervalCeiling:   client.Interval(time.Duration(*a.MaxInterval) * time.Second),
		Updated:              o.onReport,
		Closed:               func(context.Context) { o.onClosed() },
	}
	sub, err := subscribeNode(n, ctx, req)
	if err != nil {
		return nil, nodeError(c.req.Command, err)
	}
	o.mu.Lock()
	if o.ended {
		// Over already: the device lost it, or gave its id to another
		// subscription, which may be stored under that id.
		o.mu.Unlock()
		return nil, protocol.Errorf(protocol.UnknownError, "%s: the subscription ended while it was set up", c.req.Command)
	}
	o.sub, o.opened, o.key = sub, true, subKey{node: nodeID, id: sub.ID()}
	priming := o.priming
	o.priming = nil
	// Stored under o.mu, so an end from here on finds the entry.
	c.conn.mu.Lock()
	c.conn.subs[o.key] = o
	c.conn.mu.Unlock()
	o.mu.Unlock()
	c.after = o.respondedNow
	subscribed(sub)
	d := newReportData()
	for _, rep := range priming {
		d.add(n.Version(), nodeID, rep)
	}
	return struct {
		SubscriptionID uint32 `json:"subscription_id"`
		reportData
	}{sub.ID(), d}, nil
}

// cmdUnsubscribe ends a subscription of this connection; the device learns of it
// when its next report is refused, as the protocol has no message for it
// (docs/websockets_api.md:886-901).
func cmdUnsubscribe(_ context.Context, s *Server, c *call) (any, *protocol.Error) {
	if !s.opts.DisableAutoSubscription {
		return nil, invalidArgs(c.req.Command, "only available with the server running with --disable-auto-subscription")
	}
	var a struct {
		nodeArg
		SubscriptionID *uint32 `json:"subscription_id"`
	}
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.NodeID == nil || a.SubscriptionID == nil {
		return nil, invalidArgs(c.req.Command, "node_id and subscription_id are required")
	}
	key := subKey{node: datatype.NodeID(*a.NodeID), id: *a.SubscriptionID}
	c.conn.mu.Lock()
	o := c.conn.subs[key]
	c.conn.mu.Unlock()
	if o == nil {
		return nil, invalidArgs(c.req.Command, "this connection holds no subscription %s of node %d", strconv.FormatUint(uint64(key.id), 10), key.node)
	}
	o.close(false)
	return nil, nil
}
