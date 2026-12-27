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

// autoSubscriptionIntent is what the commands running for a node were last
// asked to leave its subscription as. enable_auto_subscription,
// disable_auto_subscription and resync_icd run at the same time, and one can
// arrive in the middle of another: a resync_icd has the node off for a
// moment, where a disable finds nothing to switch. Each records what it wants
// under autoSubMu, takes the turn and settles the node to the last record, so
// the last request decides in every order, as matterjs-server has it
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:2945-2965,
// :2982-2990, docs/websockets_api.md:938-939 at 8ceddf9a). It lives while one
// of them runs its switches; between them the node's setting is the record.
type autoSubscriptionIntent struct {
	calls int // the commands that switch or wait for the turn
	on    bool
	// turn is held around the switches of one command: go-fabric syncs to
	// the setting of the moment, so a switch-on in the middle of a
	// restart's switch-off would leave the old subscription standing.
	turn chan struct{}
}

// intendAutoSubscriptionLocked enters a command that switches the node; the
// caller holds autoSubMu and leaves with settleAutoSubscription or
// leaveAutoSubscriptionLocked.
func (s *Server) intendAutoSubscriptionLocked(n autoSubscriber, nodeID datatype.NodeID) *autoSubscriptionIntent {
	i := s.autoSubIntents[nodeID]
	if i == nil {
		if s.autoSubIntents == nil {
			s.autoSubIntents = map[datatype.NodeID]*autoSubscriptionIntent{}
		}
		i = &autoSubscriptionIntent{on: n.AutoSubscribe(), turn: make(chan struct{}, 1)}
		s.autoSubIntents[nodeID] = i
	}
	i.calls++
	return i
}

func (s *Server) leaveAutoSubscriptionLocked(nodeID datatype.NodeID, i *autoSubscriptionIntent) {
	i.calls--
	if i.calls == 0 {
		delete(s.autoSubIntents, nodeID)
	}
}

// takeAutoSubscriptionTurn waits for the turn. When ctx ends first it leaves
// the intent: the command that has the turn settles the node to what this one
// recorded.
func (s *Server) takeAutoSubscriptionTurn(ctx context.Context, nodeID datatype.NodeID, i *autoSubscriptionIntent) error {
	select {
	case i.turn <- struct{}{}:
		return nil
	default:
	}
	select {
	case i.turn <- struct{}{}:
		return nil
	case <-ctx.Done():
		s.autoSubMu.Lock()
		defer s.autoSubMu.Unlock()
		s.leaveAutoSubscriptionLocked(nodeID, i)
		return ctx.Err()
	}
}

// settleAutoSubscription switches the node until its setting is what was
// asked last, gives the turn back, leaves the intent and reports that
// setting, with the error of the last switch it made. The caller has the
// turn. It ends: SetAutoSubscribe changes the setting also when it fails, so
// another round needs another command's request. A switch-on that fails is
// told to the enable_auto_subscription calls that wait for the node, whoever
// asked for it.
func (s *Server) settleAutoSubscription(ctx context.Context, n autoSubscriber, nodeID datatype.NodeID, i *autoSubscriptionIntent) (on bool, err error) {
	for {
		s.autoSubMu.Lock()
		on = i.on
		if n.AutoSubscribe() == on {
			if on && err != nil && !onlyNotPersisted(err) {
				s.failAutoSubscriptionWaitsLocked(nodeID, protocol.Errorf(protocol.NodeNotReady, "Node %d is not ready: %v", nodeID, err))
			}
			<-i.turn
			s.leaveAutoSubscriptionLocked(nodeID, i)
			s.autoSubMu.Unlock()
			return on, err
		}
		s.autoSubMu.Unlock()
		err = n.SetAutoSubscribe(ctx, on)
	}
}

// keepsAutoSubscription reports whether the node has the server's
// subscription or a running command is switching it.
func (s *Server) keepsAutoSubscription(n autoSubscriber, nodeID datatype.NodeID) bool {
	s.autoSubMu.Lock()
	defer s.autoSubMu.Unlock()
	return n.AutoSubscribe() || s.autoSubIntents[nodeID] != nil
}

// logNotPersisted logs a switch that took effect but was not saved: it holds
// until the next start.
func (s *Server) logNotPersisted(ctx context.Context, nodeID datatype.NodeID, err error) {
	s.log.LogAttrs(ctx, slog.LevelWarn, "fabricserver.auto_subscription.not_persisted", slog.Uint64("node_id", uint64(nodeID)), slog.Any("error", err))
}

// disableAutoSubscription switches the server's subscription to a node off
// and fails the enable_auto_subscription calls that wait for it.
func (s *Server) disableAutoSubscription(ctx context.Context, command string, n autoSubscriber, nodeID datatype.NodeID) *protocol.Error {
	s.autoSubMu.Lock()
	i := s.intendAutoSubscriptionLocked(n, nodeID)
	i.on = false
	s.failAutoSubscriptionWaitsLocked(nodeID, disabledWhileWaiting(nodeID))
	s.autoSubMu.Unlock()
	if err := s.takeAutoSubscriptionTurn(ctx, nodeID, i); err != nil {
		return nodeError(command, err)
	}
	// One that was overruled meanwhile has no failure of its own.
	if on, err := s.settleAutoSubscription(ctx, n, nodeID, i); err != nil && !on {
		return nodeError(command, err)
	}
	return nil
}

func disabledWhileWaiting(nodeID datatype.NodeID) *protocol.Error {
	return protocol.Errorf(protocol.NodeNotReady, "Node %d is not ready: auto subscription was disabled while waiting", nodeID)
}

// autoSubscriber is the part of client.Node that has the server's
// subscription and switches it.
type autoSubscriber interface {
	SetAutoSubscribe(ctx context.Context, on bool) error
	AutoSubscribe() bool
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
// matterjs-server's (docs/websockets_api.md:924-941 at 8ceddf9a): the
// device newly found unreachable, the subscription not active within
// timeout, the node removed, the server shutting down, and
// disable_auto_subscription or a failed resync_icd meanwhile
// (failAutoSubscriptionWaitsLocked). After the first two the node stays switched
// on and go-fabric goes on trying.
//
// The observers are registered before the switch and the state is read after
// it, so an activation in between is not missed. They only tell the wait: a
// node's observer must not stop its node, which waits for it. The wait is
// registered with the request itself, so a command that ended before it does
// not count and one that comes after it is heard.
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
	s.autoSubMu.Lock()
	i := s.intendAutoSubscriptionLocked(n, nodeID)
	i.on = true
	s.addAutoSubscriptionWaitLocked(nodeID, w)
	s.autoSubMu.Unlock()
	defer s.removeAutoSubscriptionWait(nodeID, w)
	if err := s.takeAutoSubscriptionTurn(ctx, nodeID, i); err != nil {
		return nodeError(command, err)
	}
	on, err := s.settleAutoSubscription(ctx, n, nodeID, i)
	switch {
	case onlyNotPersisted(err):
		s.logNotPersisted(ctx, nodeID, err)
	case on && err != nil:
		return nodeError(command, err)
	}
	if on {
		s.mu.Lock()
		s.endNodeSubscriptions(nodeID)
		s.mu.Unlock()
	}
	switch {
	case !held():
		return notExists
	case !on:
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

// addAutoSubscriptionWaitLocked registers w for
// failAutoSubscriptionWaitsLocked. The caller holds autoSubMu.
func (s *Server) addAutoSubscriptionWaitLocked(nodeID datatype.NodeID, w autoSubscriptionWait) {
	if s.autoSubWaits[nodeID] == nil {
		if s.autoSubWaits == nil {
			s.autoSubWaits = map[datatype.NodeID]map[autoSubscriptionWait]struct{}{}
		}
		s.autoSubWaits[nodeID] = map[autoSubscriptionWait]struct{}{}
	}
	s.autoSubWaits[nodeID][w] = struct{}{}
}

func (s *Server) removeAutoSubscriptionWait(nodeID datatype.NodeID, w autoSubscriptionWait) {
	s.autoSubMu.Lock()
	defer s.autoSubMu.Unlock()
	delete(s.autoSubWaits[nodeID], w)
	if len(s.autoSubWaits[nodeID]) == 0 {
		delete(s.autoSubWaits, nodeID)
	}
}

// restoreBudget bounds resyncAutoSubscription's restore after a failed
// switch-off; go-fabric persists the choice before it syncs, so the restore
// holds even when its sync runs out.
const restoreBudget = 30 * time.Second

// resyncAutoSubscription ends the server's subscription to a node and starts
// it again, for resync_icd; a node that is off, or is being switched off,
// stays off. What a disable_auto_subscription or enable_auto_subscription
// asks meanwhile holds (autoSubscriptionIntent).
//
// go-fabric changes the setting before its sync
// (client.Node.SetAutoSubscribe), so a failed switch-off — a node whose
// first read is still due fails it while the peer sleeps, or the client's
// context ends — would leave the node off. It is settled again beyond the
// request's context before the error is answered. That also ends when the
// server's life does (Shutdown): the choice is persisted before its sync.
func (s *Server) resyncAutoSubscription(ctx context.Context, command string, n autoSubscriber, nodeID datatype.NodeID) *protocol.Error {
	s.autoSubMu.Lock()
	i := s.intendAutoSubscriptionLocked(n, nodeID)
	if !i.on {
		s.leaveAutoSubscriptionLocked(nodeID, i)
		s.autoSubMu.Unlock()
		return nil
	}
	s.autoSubMu.Unlock()
	if err := s.takeAutoSubscriptionTurn(ctx, nodeID, i); err != nil {
		return nodeError(command, err)
	}
	if err := n.SetAutoSubscribe(ctx, false); err != nil {
		if !onlyNotPersisted(err) {
			rctx, cancel := detachedFrom(ctx, s.life, restoreBudget)
			defer cancel()
			_, _ = s.settleAutoSubscription(rctx, n, nodeID, i) // the switch-off's error is the answer
			return nodeError(command, err)
		}
		// Switched off all the same, which is all the restart needs.
		s.logNotPersisted(ctx, nodeID, err)
	}
	on, err := s.settleAutoSubscription(ctx, n, nodeID, i)
	switch {
	case err == nil:
		return nil
	case onlyNotPersisted(err):
		s.logNotPersisted(ctx, nodeID, err)
		return nil
	case !on:
		return nodeError(command, err)
	}
	// The switch back on failed: an enable_auto_subscription waiting for the
	// node fails with it (settleAutoSubscription), as at matterjs-server
	// (docs/websockets_api.md:939-941 at 8ceddf9a). The node is then off
	// there; here the setting stays on without a subscription
	// (docs/protocol.md).
	return protocol.Errorf(protocol.NodeNotReady, "%s: %v", command, err)
}

// failAutoSubscriptionWaitsLocked answers e to every enable_auto_subscription
// that waits for the node. The caller holds autoSubMu.
func (s *Server) failAutoSubscriptionWaitsLocked(nodeID datatype.NodeID, e *protocol.Error) {
	for w := range s.autoSubWaits[nodeID] {
		w.tell(e)
	}
}

// switchStoredNodesOn gives every node stored without the server's
// subscription one again, as matterjs-server does at every start
// (packages/ws-controller/src/controller/restoredPeers.ts:100-118 at
// 8ceddf9a). The default mode has no command for it: without
// this, a node that was paired or switched off under
// --disable-auto-subscription, or that a resync_icd left stored as off,
// would stay without a subscription for good. It is called before the
// registry starts the nodes, where this changes their settings only.
func (s *Server) switchStoredNodesOn(ctx context.Context, nodes []*client.Node) {
	for _, n := range nodes {
		if n.LoadError() != nil || n.AutoSubscribe() {
			continue
		}
		if err := n.SetAutoSubscribe(ctx, true); err != nil {
			addr, _ := n.PeerAddress()
			s.logNotPersisted(ctx, addr.NodeID, err)
		}
	}
}
