// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric-server/protocol"
)

// waitedNode is a node whose subscription and connection the test drives.
type waitedNode struct {
	s        *Server
	switcher autoSubscriber // has the setting in place of on, when set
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

func (n *waitedNode) SetAutoSubscribe(ctx context.Context, on bool) error {
	if n.switcher != nil {
		return n.switcher.SetAutoSubscribe(ctx, on)
	}
	n.on = on
	if n.onSet != nil {
		n.onSet(n)
	}
	return n.setErr
}

func (n *waitedNode) AutoSubscribe() bool {
	if n.switcher != nil {
		return n.switcher.AutoSubscribe()
	}
	return n.on
}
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
			if err := s.resyncAutoSubscription(context.Background(), "resync_icd", &switchedNode{on: true, errOn: errSet}, id); err == nil || err.ErrorCode != protocol.NodeNotReady {
				t.Errorf("resync_icd: %v", err)
			}
		}},
		{name: "a resync that is not saved", after: time.Minute, ok: true, later: func(s *Server, n *waitedNode, _ context.CancelFunc) {
			if err := s.resyncAutoSubscription(context.Background(), "resync_icd", &switchedNode{on: true, errOn: notSaved}, id); err != nil {
				t.Errorf("resync_icd: %v", err)
			}
			n.status(context.Background(), true)
		}},
		{name: "shutdown", after: time.Minute, code: protocol.UnknownError, later: func(s *Server, _ *waitedNode, _ context.CancelFunc) { s.endOfLife() }},
		{name: "the client hangs up", after: time.Minute, code: protocol.UnknownError, later: func(_ *Server, _ *waitedNode, hangUp context.CancelFunc) { hangUp() }},
		{name: "the switch fails", node: waitedNode{setErr: errSet}, code: protocol.UnknownError},
		{name: "not saved", node: waitedNode{setErr: errors.Join(nil, notSaved), active: true}, ok: true},
		{name: "the switch fails and is not saved", node: waitedNode{setErr: errors.Join(errSet, notSaved), active: true}, code: protocol.UnknownError},
		{name: "disabled during the switch", node: waitedNode{onSet: func(n *waitedNode) {
			if n.on {
				go func() {
					_ = n.s.disableAutoSubscription(context.Background(), "disable_auto_subscription", n, id)
				}()
				synctest.Wait() // it has recorded its request and waits for the turn
			}
		}}, code: protocol.NodeNotReady, off: true},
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
				n.s = s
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
				synctest.Wait() // a disable beside it has ended too
				if (err == nil) != c.ok || err != nil && err.ErrorCode != c.code {
					t.Errorf("answer %v, want code %v (ok %v)", err, c.code, c.ok)
				}
				if n.on == c.off {
					t.Errorf("switched on: %v", n.on)
				}
				if n.observed != 0 || len(s.autoSubWaits) != 0 || len(s.autoSubIntents) != 0 {
					t.Errorf("left behind: %d observers, %d waits, %d intents", n.observed, len(s.autoSubWaits), len(s.autoSubIntents))
				}
			})
		})
	}
}

// switchedNode is a node whose setting changes before its switch fails, as
// go-fabric's client.Node.SetAutoSubscribe does.
type switchedNode struct {
	mu            sync.Mutex
	on            bool
	calls         []bool
	errOn, errOff error
	// before and after run around the change of the setting.
	before, after func(on bool)
}

func (n *switchedNode) SetAutoSubscribe(ctx context.Context, on bool) error {
	if n.before != nil {
		n.before(on)
	}
	n.mu.Lock()
	n.on = on
	n.calls = append(n.calls, on)
	n.mu.Unlock()
	if n.after != nil {
		n.after(on)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if on {
		return n.errOn
	}
	return n.errOff
}

func (n *switchedNode) AutoSubscribe() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.on
}

func newSwitchServer(t *testing.T) *Server {
	t.Helper()
	s := &Server{log: slog.New(slog.DiscardHandler)}
	s.life, s.endOfLife = context.WithCancel(context.Background())
	t.Cleanup(s.endOfLife)
	return s
}

// TestLastRequestDecides: a disable_auto_subscription or
// enable_auto_subscription that arrives while a resync_icd restarts the
// node's subscription decides how the node ends, wherever in the restart it
// arrives (#180), and what each is answered.
func TestLastRequestDecides(t *testing.T) {
	const id = datatype.NodeID(7)
	fails := errors.New("the peer does not answer")
	for _, c := range []struct {
		name          string
		errOff, errOn error
		at            bool // the switch the requests arrive at
		after         bool // after it changed the setting, not before
		enable        bool // an enable follows the disable
		resyncFails   bool
	}{
		{name: "before the switch-off", at: false},
		{name: "between the switches", at: false, after: true},
		{name: "before the switch-on", at: true},
		{name: "after the switch-on", at: true, after: true},
		{name: "during a switch-off that fails", at: false, after: true, errOff: fails, resyncFails: true},
		{name: "during a switch-on that fails", at: true, errOn: fails},
		{name: "disabled and enabled between the switches", at: false, after: true, enable: true},
		{name: "disabled and enabled before the switch-on", at: true, enable: true},
		{name: "enabled and the switch-on fails", at: false, after: true, enable: true, errOn: fails, resyncFails: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newSwitchServer(t)
				defer s.endOfLife()
				n := &switchedNode{on: true, errOff: c.errOff, errOn: c.errOn}
				ctx := context.Background()
				disabled, enabled := make(chan *protocol.Error, 1), make(chan *protocol.Error, 1)
				first := make(chan *protocol.Error, 1)
				w := &waitedNode{switcher: n}
				go func() {
					first <- s.enableAutoSubscription(ctx, "enable_auto_subscription", w, id, func() bool { return true }, time.Hour)
				}()
				synctest.Wait()
				arrived := false
				hook := func(on bool) {
					if arrived || on != c.at {
						return
					}
					arrived = true
					go func() { disabled <- s.disableAutoSubscription(ctx, "disable_auto_subscription", n, id) }()
					synctest.Wait()
					if !c.enable {
						return
					}
					go func() {
						enabled <- s.enableAutoSubscription(ctx, "enable_auto_subscription", &waitedNode{switcher: n, active: c.errOn == nil}, id, func() bool { return true }, time.Hour)
					}()
					synctest.Wait()
				}
				if c.after {
					n.after = hook
				} else {
					n.before = hook
				}
				start := time.Now()
				if err := s.resyncAutoSubscription(ctx, "resync_icd", n, id); (err != nil) != c.resyncFails {
					t.Errorf("resync_icd: %v", err)
				}
				if !arrived {
					t.Fatal("the requests did not arrive")
				}
				if err := <-first; err == nil || err.ErrorCode != protocol.NodeNotReady {
					t.Errorf("the waiting enable: %v", err)
				}
				if err := <-disabled; err != nil {
					t.Errorf("disable: %v", err)
				}
				if c.enable {
					if err := <-enabled; (err != nil) != (c.errOn != nil) {
						t.Errorf("enable: %v", err)
					}
				}
				if took := time.Since(start); took != 0 {
					t.Errorf("answered after %v", took)
				}
				if n.on != c.enable {
					t.Errorf("the node ends switched on: %v, want %v (calls %v)", n.on, c.enable, n.calls)
				}
				if len(s.autoSubIntents) != 0 || len(s.autoSubWaits) != 0 {
					t.Errorf("left behind: %d intents, %d waits", len(s.autoSubIntents), len(s.autoSubWaits))
				}
			})
		})
	}
}

// TestRestartIsWhole: no other command switches the node on in the middle of
// a resync_icd's switch-off, where go-fabric would keep the old subscription;
// a second resync_icd restarts it again.
func TestRestartIsWhole(t *testing.T) {
	const id = datatype.NodeID(7)
	synctest.Test(t, func(t *testing.T) {
		s := newSwitchServer(t)
		defer s.endOfLife()
		n := &switchedNode{on: true}
		ctx := context.Background()
		second := make(chan *protocol.Error, 1)
		n.after = func(bool) {
			if len(n.calls) == 1 {
				go func() { second <- s.resyncAutoSubscription(ctx, "resync_icd", n, id) }()
				synctest.Wait()
				if len(n.calls) != 1 {
					t.Errorf("switched during the switch-off: %v", n.calls)
				}
			}
		}
		if err := s.resyncAutoSubscription(ctx, "resync_icd", n, id); err != nil {
			t.Error(err)
		}
		if err := <-second; err != nil {
			t.Error(err)
		}
		if want := []bool{false, true, false, true}; !slices.Equal(n.calls, want) {
			t.Errorf("calls %v, want %v", n.calls, want)
		}
	})
}

// TestTurnEndsWithTheCaller: a disable_auto_subscription whose client hangs
// up while another command switches returns, and still decides.
func TestTurnEndsWithTheCaller(t *testing.T) {
	const id = datatype.NodeID(7)
	synctest.Test(t, func(t *testing.T) {
		s := newSwitchServer(t)
		defer s.endOfLife()
		n := &switchedNode{on: true}
		n.after = func(bool) {
			if len(n.calls) != 1 {
				return
			}
			ctx, hangUp := context.WithCancel(context.Background())
			hangUp()
			if err := s.disableAutoSubscription(ctx, "disable_auto_subscription", n, id); err == nil {
				t.Error("no error for a request given up")
			}
		}
		if err := s.resyncAutoSubscription(context.Background(), "resync_icd", n, id); err != nil {
			t.Error(err)
		}
		if n.on || len(s.autoSubIntents) != 0 {
			t.Errorf("on %v, %d intents left", n.on, len(s.autoSubIntents))
		}
	})
}

// TestResyncDuringDisable: a resync_icd that starts while a
// disable_auto_subscription is about to switch the node off does not switch
// it on again.
func TestResyncDuringDisable(t *testing.T) {
	const id = datatype.NodeID(7)
	s := newSwitchServer(t)
	n := &switchedNode{on: true}
	resynced := false
	n.before = func(bool) {
		resynced = true
		if err := s.resyncAutoSubscription(context.Background(), "resync_icd", n, id); err != nil {
			t.Error(err)
		}
	}
	if err := s.disableAutoSubscription(context.Background(), "disable_auto_subscription", n, id); err != nil || !resynced {
		t.Fatal(err, resynced)
	}
	if n.on || len(n.calls) != 1 {
		t.Errorf("on %v, calls %v", n.on, n.calls)
	}
}

// TestResyncRestores pins resync_icd's restart of the server's subscription:
// a failed switch-off — the peer does not answer, or the client's context
// ends — is the answer and leaves the node on, one that was only not saved is
// no failure, and a node that is off stays off.
func TestResyncRestores(t *testing.T) {
	const id = datatype.NodeID(7)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []struct {
		name  string
		ctx   context.Context
		node  *switchedNode
		ok    bool
		on    bool
		calls int
	}{
		{name: "plain", node: &switchedNode{on: true}, ok: true, on: true, calls: 2},
		{name: "the switch-off fails", node: &switchedNode{on: true, errOff: errors.New("the peer does not answer")}, on: true, calls: 2},
		{name: "the client's context ends", ctx: ended, node: &switchedNode{on: true}, on: true, calls: 2},
		{name: "the switch-off is not saved", node: &switchedNode{on: true, errOff: fmt.Errorf("%w: disk full", client.ErrNotPersisted)}, ok: true, on: true, calls: 2},
		{name: "off", node: &switchedNode{}, ok: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newSwitchServer(t)
			ctx := c.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			n := c.node
			if err := s.resyncAutoSubscription(ctx, "resync_icd", n, id); (err == nil) != c.ok {
				t.Errorf("answer %v", err)
			}
			if n.on != c.on || len(n.calls) != c.calls || len(s.autoSubIntents) != 0 {
				t.Errorf("on %v, calls %v, %d intents left", n.on, n.calls, len(s.autoSubIntents))
			}
		})
	}
}

// TestResyncKeepsAutoSubscription: a node a resync_icd has switched off for a
// moment still counts as one with the server's subscription, so no client
// subscribes beside it; another node does not.
func TestResyncKeepsAutoSubscription(t *testing.T) {
	s := newSwitchServer(t)
	n := &switchedNode{on: true}
	looked := false
	n.after = func(on bool) {
		if on {
			return
		}
		looked = true
		if !s.keepsAutoSubscription(n, 7) {
			t.Error("off during the resync")
		}
		if s.keepsAutoSubscription(&switchedNode{}, 8) {
			t.Error("another node is taken as on")
		}
	}
	if err := s.resyncAutoSubscription(context.Background(), "resync_icd", n, 7); err != nil || !looked {
		t.Fatal(err, looked)
	}
}

// TestAutoSubscriptionRequestsAtOnce runs the three requests against one
// node from many goroutines: each returns, none races, and a later
// one is obeyed.
func TestAutoSubscriptionRequestsAtOnce(t *testing.T) {
	const id = datatype.NodeID(7)
	s := newSwitchServer(t)
	n := &switchedNode{on: true}
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { _ = s.resyncAutoSubscription(ctx, "resync_icd", n, id) })
		wg.Go(func() { _ = s.disableAutoSubscription(ctx, "disable_auto_subscription", n, id) })
		wg.Go(func() {
			_ = s.enableAutoSubscription(ctx, "enable_auto_subscription", &waitedNode{switcher: n, active: true}, id, func() bool { return true }, time.Minute)
		})
	}
	wg.Wait()
	if err := s.disableAutoSubscription(ctx, "disable_auto_subscription", n, id); err != nil || n.on || len(s.autoSubIntents) != 0 {
		t.Errorf("%v, on %v, %d intents left", err, n.on, len(s.autoSubIntents))
	}
}
