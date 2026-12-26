// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// autoSubscriptionTimeout bounds how long enable_auto_subscription waits
// for the subscription, 4 minutes 15 seconds as matterjs-server
// (docs/websockets_api.md:932-933 at 8ceddf9a).
const autoSubscriptionTimeout = 4*time.Minute + 15*time.Second

// cmdSetAutoSubscription turns the subscription this server holds to a node
// on or off (client.Node.SetAutoSubscribe) — only with
// --disable-auto-subscription, as matterjs-server
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2975-3049
// at 8ceddf9a). Turning it on answers once the subscription is active
// (enableAutoSubscription) and ends the clients' own subscriptions to the
// node (each gets subscription_ended); subscribe to the node is refused
// while it is on. go-fabric persists the choice in the node's settings,
// matterjs-server does not keep it across a restart (:2967-2969).
func cmdSetAutoSubscription(ctx context.Context, s *Server, c *call) (any, *protocol.Error) {
	if !s.opts.DisableAutoSubscription {
		return nil, invalidArgs(c.req.Command, "requires the server to run with --disable-auto-subscription")
	}
	var a nodeArg
	if err := c.args(&a); err != nil {
		return nil, err
	}
	if a.NodeID != nil && isTestNodeID(uint64(*a.NodeID)) {
		return nil, protocol.Errorf(protocol.InvalidArguments, "Auto subscription commands are not supported for test nodes")
	}
	n, nodeID, perr := s.node(c.req.Command, a.NodeID)
	if perr != nil {
		return nil, perr
	}
	if c.req.Command == "enable_auto_subscription" {
		return nil, s.enableAutoSubscription(ctx, c.req.Command, n, nodeID, autoSubscriptionTimeout)
	}
	err := n.SetAutoSubscribe(ctx, false)
	// After the switch: an enable_auto_subscription that switched the node
	// on again meanwhile goes on waiting.
	if !n.AutoSubscribe() {
		s.failAutoSubscriptionWaits(nodeID, protocol.Errorf(protocol.NodeNotReady, "Node %d is not ready: auto subscription was disabled while waiting", nodeID))
	}
	if err != nil {
		return nil, nodeError(c.req.Command, err)
	}
	return nil, nil
}

// autoSubscribeNode is the part of client.Node enableAutoSubscription uses.
type autoSubscribeNode interface {
	autoSubscriber
	SubscriptionActive() bool
	OnSubscriptionStatusChanged(fn func(ctx context.Context, active bool)) (stop func())
	OnConnectionStateChanged(fn func(ctx context.Context, s client.ConnectionState)) (stop func())
	OnDecommissioned(fn func(ctx context.Context)) (stop func())
	OnDeleted(fn func(ctx context.Context)) (stop func())
}

// autoSubscriptionWait is one enable_auto_subscription that waits: the
// first outcome told to it is its answer, nil for an active subscription.
type autoSubscriptionWait chan *protocol.Error

func (w autoSubscriptionWait) tell(e *protocol.Error) {
	select {
	case w <- e:
	default:
	}
}

// enableAutoSubscription switches the server's subscription to a node on and
// waits until it is active, at once when it already is. The failures are
// matterjs-server's (docs/websockets_api.md:925-942 at 8ceddf9a): the
// device newly found unreachable, the subscription not active within
// timeout, the node removed, the server shutting down, and
// disable_auto_subscription or a failed resync_icd meanwhile
// (failAutoSubscriptionWaits). After the first two the node stays switched
// on and go-fabric goes on trying.
//
// The observers are registered before the switch and the state is read after
// it, so an activation in between is not missed. They only tell the wait: a
// node's observer must not stop its node, which waits for it.
func (s *Server) enableAutoSubscription(ctx context.Context, command string, n autoSubscribeNode, nodeID datatype.NodeID, timeout time.Duration) *protocol.Error {
	w := make(autoSubscriptionWait, 1)
	removed := func(context.Context) {
		w.tell(protocol.Errorf(protocol.NodeNotExists, "Node %d does not exist", nodeID))
	}
	stops := []func(){
		s.addAutoSubscriptionWait(nodeID, w),
		n.OnSubscriptionStatusChanged(func(_ context.Context, active bool) {
			if active {
				w.tell(nil)
			}
		}),
		n.OnConnectionStateChanged(func(_ context.Context, st client.ConnectionState) {
			if st == client.WaitingForDeviceDiscovery {
				w.tell(protocol.Errorf(protocol.NodeNotResolving, "Node %d is not resolving: the device is unreachable", nodeID))
			}
		}),
		n.OnDecommissioned(removed),
		n.OnDeleted(removed),
	}
	defer func() {
		for _, stop := range stops {
			stop()
		}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	if err := n.SetAutoSubscribe(ctx, true); err != nil {
		return nodeError(command, err)
	}
	s.mu.Lock()
	s.endNodeSubscriptions(nodeID)
	s.mu.Unlock()
	if n.SubscriptionActive() {
		return nil
	}
	select {
	case e := <-w:
		return e
	case <-timer.C:
		return protocol.Errorf(protocol.NodeNotReady, "Node %d is not ready: the subscription was not active within %v", nodeID, timeout)
	case <-s.life.Done():
		return protocol.Errorf(protocol.UnknownError, "The controller is shutting down")
	case <-ctx.Done():
		return nodeError(command, ctx.Err())
	}
}

// addAutoSubscriptionWait registers w for failAutoSubscriptionWaits.
func (s *Server) addAutoSubscriptionWait(nodeID datatype.NodeID, w autoSubscriptionWait) (remove func()) {
	s.autoSubMu.Lock()
	defer s.autoSubMu.Unlock()
	if s.autoSubWaits[nodeID] == nil {
		if s.autoSubWaits == nil {
			s.autoSubWaits = map[datatype.NodeID]map[autoSubscriptionWait]struct{}{}
		}
		s.autoSubWaits[nodeID] = map[autoSubscriptionWait]struct{}{}
	}
	s.autoSubWaits[nodeID][w] = struct{}{}
	return func() {
		s.autoSubMu.Lock()
		defer s.autoSubMu.Unlock()
		delete(s.autoSubWaits[nodeID], w)
		if len(s.autoSubWaits[nodeID]) == 0 {
			delete(s.autoSubWaits, nodeID)
		}
	}
}

// failAutoSubscriptionWaits answers e to every enable_auto_subscription that
// waits for the node.
func (s *Server) failAutoSubscriptionWaits(nodeID datatype.NodeID, e *protocol.Error) {
	s.autoSubMu.Lock()
	defer s.autoSubMu.Unlock()
	for w := range s.autoSubWaits[nodeID] {
		w.tell(e)
	}
}
