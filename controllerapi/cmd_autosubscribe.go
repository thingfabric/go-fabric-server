// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// autoSubscriptionTimeout bounds how long enable_auto_subscription waits
// for the subscription, 4 minutes 15 seconds as matterjs-server
// (docs/websockets_api.md:933-934 at 8ceddf9a).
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
		held := func() bool {
			_, _, err := s.node(c.req.Command, a.NodeID)
			return err == nil
		}
		return nil, s.enableAutoSubscription(ctx, c.req.Command, n, nodeID, held, autoSubscriptionTimeout)
	}
	return nil, s.disableAutoSubscription(ctx, c.req.Command, n, nodeID)
}

// disableAutoSubscription switches the server's subscription to a node off
// and fails the enable_auto_subscription calls that wait for it.
func (s *Server) disableAutoSubscription(ctx context.Context, command string, n autoSubscribeNode, nodeID datatype.NodeID) *protocol.Error {
	err := n.SetAutoSubscribe(ctx, false)
	s.autoSubMu.Lock()
	// An enable_auto_subscription that switched the node on again meanwhile
	// goes on waiting: it registers its wait after its switch, so none is
	// here that switched on after this look at the node.
	if !n.AutoSubscribe() {
		s.failAutoSubscriptionWaitsLocked(nodeID, disabledWhileWaiting(nodeID))
	}
	s.autoSubMu.Unlock()
	if err != nil {
		return nodeError(command, err)
	}
	return nil
}

func disabledWhileWaiting(nodeID datatype.NodeID) *protocol.Error {
	return protocol.Errorf(protocol.NodeNotReady, "Node %d is not ready: auto subscription was disabled while waiting", nodeID)
}

// autoSubscribeNode is the part of client.Node enableAutoSubscription uses.
type autoSubscribeNode interface {
	autoSubscriber
	AutoSubscribe() bool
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
// matterjs-server's (docs/websockets_api.md:924-941 at 8ceddf9a): the
// device newly found unreachable, the subscription not active within
// timeout, the node removed, the server shutting down, and
// disable_auto_subscription or a failed resync_icd meanwhile
// (failAutoSubscriptionWaitsLocked). After the first two the node stays switched
// on and go-fabric goes on trying.
//
// The observers are registered before the switch and the state is read after
// it, so an activation in between is not missed. They only tell the wait: a
// node's observer must not stop its node, which waits for it. The commands
// that fail a wait are heard from after the switch only: one that ended
// before it does not count, and what one did in between the state shows.
// held reports whether the server still holds the node.
func (s *Server) enableAutoSubscription(ctx context.Context, command string, n autoSubscribeNode, nodeID datatype.NodeID, held func() bool, timeout time.Duration) *protocol.Error {
	w := make(autoSubscriptionWait, 1)
	notExists := protocol.Errorf(protocol.NodeNotExists, "Node %d does not exist", nodeID)
	removed := func(context.Context) { w.tell(notExists) }
	stops := []func(){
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
		if !onlyNotPersisted(err) {
			return nodeError(command, err)
		}
		// Switched on all the same, until the next start.
		s.log.LogAttrs(ctx, slog.LevelWarn, "fabricserver.auto_subscription.not_persisted", slog.Uint64("node_id", uint64(nodeID)), slog.Any("error", err))
	}
	defer s.addAutoSubscriptionWait(nodeID, w)()
	s.mu.Lock()
	s.endNodeSubscriptions(nodeID)
	s.mu.Unlock()
	switch {
	case !held():
		return notExists
	case s.autoSubscriptionOff(n, nodeID):
		return disabledWhileWaiting(nodeID)
	case n.SubscriptionActive():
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

// onlyNotPersisted reports whether a SetAutoSubscribe error says no more
// than that the choice was not saved (client.ErrNotPersisted): it took
// effect. The error may be joined with one of the switch itself, which did
// not.
func onlyNotPersisted(err error) bool {
	switch e := err.(type) { //nolint:errorlint // walks the tree itself: errors.Is finds one leaf, not that there is no other
	case interface{ Unwrap() []error }:
		all := e.Unwrap()
		return slices.Contains(all, client.ErrNotPersisted) || !slices.ContainsFunc(all, func(e error) bool { return !onlyNotPersisted(e) })
	case interface{ Unwrap() error }:
		return onlyNotPersisted(e.Unwrap())
	}
	return errors.Is(err, client.ErrNotPersisted)
}

// addAutoSubscriptionWait registers w for failAutoSubscriptionWaitsLocked.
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

// autoSubscriptionOff reports whether the node is switched off. A resync_icd
// switches it off for a moment and on again, which does not count.
func (s *Server) autoSubscriptionOff(n autoSubscribeNode, nodeID datatype.NodeID) bool {
	s.autoSubMu.Lock()
	defer s.autoSubMu.Unlock()
	return s.autoSubResyncs[nodeID] == 0 && !n.AutoSubscribe()
}

// resyncAutoSubscription ends the server's subscription to a node and starts
// it again (resubscribe), for resync_icd.
func (s *Server) resyncAutoSubscription(ctx context.Context, command string, n autoSubscriber, nodeID datatype.NodeID) *protocol.Error {
	s.countResync(nodeID, 1)
	defer s.countResync(nodeID, -1)
	err := resubscribe(ctx, s.life, n)
	var off resubscribeOffError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &off):
		return nodeError(command, off.err)
	case onlyNotPersisted(err):
		// Switched on all the same, until the next start.
		s.log.LogAttrs(ctx, slog.LevelWarn, "fabricserver.auto_subscription.not_persisted", slog.Uint64("node_id", uint64(nodeID)), slog.Any("error", err))
		return nil
	}
	// The switch back on failed: an enable_auto_subscription waiting for the
	// node fails with it, as at matterjs-server
	// (docs/websockets_api.md:939-941 at 8ceddf9a). The node is then off
	// there; here the setting stays on without a subscription
	// (docs/protocol.md).
	notOn := protocol.Errorf(protocol.NodeNotReady, "%s: %v", command, err)
	s.autoSubMu.Lock()
	defer s.autoSubMu.Unlock()
	s.failAutoSubscriptionWaitsLocked(nodeID, notOn)
	return notOn
}

func (s *Server) countResync(nodeID datatype.NodeID, by int) {
	s.autoSubMu.Lock()
	defer s.autoSubMu.Unlock()
	if s.autoSubResyncs == nil {
		s.autoSubResyncs = map[datatype.NodeID]int{}
	}
	if s.autoSubResyncs[nodeID] += by; s.autoSubResyncs[nodeID] == 0 {
		delete(s.autoSubResyncs, nodeID)
	}
}

// failAutoSubscriptionWaitsLocked answers e to every enable_auto_subscription
// that waits for the node. The caller holds autoSubMu.
func (s *Server) failAutoSubscriptionWaitsLocked(nodeID datatype.NodeID, e *protocol.Error) {
	for w := range s.autoSubWaits[nodeID] {
		w.tell(e)
	}
}
