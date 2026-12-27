// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// waitedNode is a node whose subscription and connection the test drives.
type waitedNode struct {
	setErr   error
	removed  bool // the server holds the node no more
	active   bool
	onSet    func(n *waitedNode) // during SetAutoSubscribe
	on       bool
	observed int // observers registered and not stopped
	status   func(context.Context, bool)
	state    func(context.Context, client.ConnectionState)
	gone     func(context.Context)
	deleted  func(context.Context)
}

func (n *waitedNode) observe() (stop func()) { n.observed++; return func() { n.observed-- } }

func (n *waitedNode) SetAutoSubscribe(_ context.Context, on bool) error {
	n.on = on
	if n.onSet != nil {
		n.onSet(n)
	}
	return n.setErr
}
func (n *waitedNode) AutoSubscribe() bool      { return n.on }
func (n *waitedNode) SubscriptionActive() bool { return n.active }

func (n *waitedNode) OnSubscriptionStatusChanged(fn func(context.Context, bool)) func() {
	n.status = fn
	return n.observe()
}

func (n *waitedNode) OnConnectionStateChanged(fn func(context.Context, client.ConnectionState)) func() {
	n.state = fn
	return n.observe()
}

func (n *waitedNode) OnDecommissioned(fn func(context.Context)) func() {
	n.gone = fn
	return n.observe()
}

func (n *waitedNode) OnDeleted(fn func(context.Context)) func() {
	n.deleted = fn
	return n.observe()
}

// TestEnableAutoSubscriptionWaits pins when enable_auto_subscription
// answers and with what: null once the subscription is active, never
// before, and the error of each failure.
func TestEnableAutoSubscriptionWaits(t *testing.T) {
	const id = datatype.NodeID(7)
	errSet := errors.New("no session")
	notSaved := fmt.Errorf("%w: settings: %w", client.ErrNotPersisted, errors.New("disk full"))
	for _, c := range []struct {
		name string
		node waitedNode
		// later runs a minute into the wait; nil when the call must answer
		// at once.
		later func(s *Server, n *waitedNode, hangUp context.CancelFunc)
		after time.Duration
		code  protocol.ErrorCode
		ok    bool
		off   bool // the node ends switched off
	}{
		{name: "already active", node: waitedNode{active: true}, ok: true},
		{name: "active during the switch", node: waitedNode{onSet: func(n *waitedNode) { n.status(context.Background(), true) }}, ok: true},
		{name: "active later", after: time.Minute, ok: true, later: func(_ *Server, n *waitedNode, _ context.CancelFunc) {
			n.status(context.Background(), true)
		}},
		{name: "never active", after: autoSubscriptionTimeout, code: protocol.NodeNotReady, later: func(_ *Server, n *waitedNode, _ context.CancelFunc) {
			n.status(context.Background(), false)
			n.state(context.Background(), client.Reconnecting)
		}},
		{name: "unreachable", after: time.Minute, code: protocol.NodeNotResolving, later: func(_ *Server, n *waitedNode, _ context.CancelFunc) {
			n.state(context.Background(), client.WaitingForDeviceDiscovery)
		}},
		{name: "decommissioned", after: time.Minute, code: protocol.NodeNotExists, later: func(_ *Server, n *waitedNode, _ context.CancelFunc) {
			n.gone(context.Background())
			n.deleted(context.Background())
		}},
		{name: "deleted", after: time.Minute, code: protocol.NodeNotExists, later: func(_ *Server, n *waitedNode, _ context.CancelFunc) {
			n.deleted(context.Background())
		}},
		{name: "disabled", after: time.Minute, code: protocol.NodeNotReady, off: true, later: func(s *Server, n *waitedNode, _ context.CancelFunc) {
			// Another node's changes nothing here.
			_ = s.disableAutoSubscription(context.Background(), "disable_auto_subscription", &waitedNode{}, id+1)
			if err := s.disableAutoSubscription(context.Background(), "disable_auto_subscription", n, id); err != nil {
				t.Error(err)
			}
		}},
		{name: "a failed resync", after: time.Minute, code: protocol.NodeNotReady, later: func(s *Server, _ *waitedNode, _ context.CancelFunc) {
			if err := s.resyncAutoSubscription(context.Background(), "resync_icd", &resyncedNode{errOn: errSet}, id); err == nil || err.ErrorCode != protocol.NodeNotReady {
				t.Errorf("resync_icd: %v", err)
			}
		}},
		{name: "a resync that is not saved", after: time.Minute, ok: true, later: func(s *Server, n *waitedNode, _ context.CancelFunc) {
			if err := s.resyncAutoSubscription(context.Background(), "resync_icd", &resyncedNode{errOn: notSaved}, id); err != nil {
				t.Errorf("resync_icd: %v", err)
			}
			n.status(context.Background(), true)
		}},
		{name: "shutdown", after: time.Minute, code: protocol.UnknownError, later: func(s *Server, _ *waitedNode, _ context.CancelFunc) { s.endOfLife() }},
		{name: "the client hangs up", after: time.Minute, code: protocol.UnknownError, later: func(_ *Server, _ *waitedNode, hangUp context.CancelFunc) { hangUp() }},
		{name: "the switch fails", node: waitedNode{setErr: errSet}, code: protocol.UnknownError},
		{name: "not saved", node: waitedNode{setErr: errors.Join(nil, notSaved), active: true}, ok: true},
		{name: "the switch fails and is not saved", node: waitedNode{setErr: errors.Join(errSet, notSaved), active: true}, code: protocol.UnknownError},
		{name: "disabled during the switch", node: waitedNode{onSet: func(n *waitedNode) { n.on = false }}, code: protocol.NodeNotReady, off: true},
		{name: "removed before it was observed", node: waitedNode{removed: true}, code: protocol.NodeNotExists},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &Server{log: slog.New(slog.DiscardHandler)}
				s.life, s.endOfLife = context.WithCancel(context.Background())
				defer s.endOfLife()
				ctx, hangUp := context.WithCancel(context.Background())
				defer hangUp()
				n := c.node
				start := time.Now()
				done := make(chan *protocol.Error, 1)
				go func() {
					done <- s.enableAutoSubscription(ctx, "enable_auto_subscription", &n, id, func() bool { return !n.removed }, autoSubscriptionTimeout)
				}()
				if c.later != nil {
					time.Sleep(time.Minute)
					synctest.Wait()
					select {
					case err := <-done:
						t.Fatalf("answered before the subscription was active: %v", err)
					default:
					}
					c.later(s, &n, hangUp)
				}
				err := <-done
				if took := time.Since(start); took != c.after {
					t.Errorf("answered after %v, want %v", took, c.after)
				}
				if (err == nil) != c.ok || err != nil && err.ErrorCode != c.code {
					t.Errorf("answer %v, want code %v (ok %v)", err, c.code, c.ok)
				}
				if n.on == c.off {
					t.Errorf("switched on: %v", n.on)
				}
				if n.observed != 0 || len(s.autoSubWaits) != 0 {
					t.Errorf("left behind: %d observers, %d waits", n.observed, len(s.autoSubWaits))
				}
			})
		})
	}
}

// resyncedNode is a node whose switch back on fails with errOn.
type resyncedNode struct {
	errOn error
	onOff func()
}

func (n *resyncedNode) SetAutoSubscribe(_ context.Context, on bool) error {
	if on {
		return n.errOn
	}
	if n.onOff != nil {
		n.onOff()
	}
	return nil
}

// TestResyncIsNoDisable: the moment a resync_icd has the node switched off is
// not taken for a disable_auto_subscription.
func TestResyncIsNoDisable(t *testing.T) {
	s := &Server{log: slog.New(slog.DiscardHandler), life: context.Background()}
	off := &waitedNode{}
	looked := false
	n := &resyncedNode{onOff: func() {
		looked = true
		if s.autoSubscriptionOff(off, 7) {
			t.Error("off during the resync")
		}
		if !s.autoSubscriptionOff(off, 8) {
			t.Error("another node is not taken as off")
		}
	}}
	if err := s.resyncAutoSubscription(context.Background(), "resync_icd", n, 7); err != nil || !looked {
		t.Fatal(err, looked)
	}
	if !s.autoSubscriptionOff(off, 7) {
		t.Error("not off after the resync")
	}
}
