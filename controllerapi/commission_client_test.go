// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"
	"thingfabric.dev/go-fabric/datatype"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
)

// heldPairing is a backend whose Pair reports steps and then waits for its
// context's end or release.
type heldPairing struct {
	controllerapi.Backend
	steps   []controller.PairingStep
	entered chan context.Context
	release chan struct{}
}

func (h *heldPairing) Pair(ctx context.Context, _ controller.PairTarget, opts controller.PairOptions) (*client.Node, error) {
	for _, st := range h.steps {
		if opts.Progress != nil {
			opts.Progress(ctx, st)
		}
	}
	h.entered <- ctx
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-h.release:
		return nil, controller.ErrNoDevice
	}
}

// TestCommissioningFollowsItsClient: the search for a device and the attempts
// on its passcode end with the client that asked, and its connection's slot is
// free; once a device took the passcode, its commissioning goes on without the
// client.
func TestCommissioningFollowsItsClient(t *testing.T) {
	step := func(id commissioner.StepID, phase controller.PairingPhase) controller.PairingStep {
		return controller.PairingStep{Name: id.Name, Phase: phase}
	}
	found := []controller.PairingStep{step(commissioner.DiscoveryStep, controller.PairingSucceeded), step(commissioner.PASEStep, controller.PairingStarted)}
	code := map[string]any{"code": "MT:Y.K90Q1212-10648G00", "network_only": true, "discovery_timeout_s": 172800}
	onNetwork := map[string]any{"setup_pin_code": 20202021, "discovery_timeout_s": 172800}
	for _, c := range []struct {
		name, command string
		args          map[string]any
		steps         []controller.PairingStep
		outlives      bool
	}{
		{"code, searching", "commission_with_code", code, []controller.PairingStep{step(commissioner.DiscoveryStep, controller.PairingStarted)}, false},
		{"passcode, searching", "commission_on_network", onNetwork, nil, false},
		{"passcode, a device tried", "commission_on_network", onNetwork, found, false},
		{"code, passcode taken", "commission_with_code", code, append(found, step(commissioner.PASEStep, controller.PairingSucceeded)), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := &heldPairing{steps: c.steps, entered: make(chan context.Context, 1), release: make(chan struct{})}
			e := newEnv(t, envOptions{backend: func(b controllerapi.Backend) controllerapi.Backend {
				h.Backend = b
				return h
			}})
			asking := e.dial(fsclient.Options{NoListen: true})
			go func() { _ = asking.Call(e.ctx, c.command, c.args, nil) }()
			pairing := <-h.entered
			_ = asking.Close()
			gone := func() {
				within(t, "the connection's end", 10*time.Second, func() error {
					for e.api.ActiveConnections() > 1 {
						time.Sleep(5 * time.Millisecond)
					}
					return nil
				})
			}
			if !c.outlives {
				gone()
				if pairing.Err() == nil {
					t.Fatal("the pairing goes on")
				}
				return
			}
			select {
			case <-pairing.Done():
				t.Fatal("the commissioning ended with its client")
			case <-time.After(200 * time.Millisecond):
			}
			close(h.release)
			gone()
		})
	}
}

// pairingBackend answers a pairing with what after makes of its outcome, or
// with what instead does in its place.
type pairingBackend struct {
	controllerapi.Backend
	instead func() (*client.Node, error)
	step    func(controller.PairingStep)
	after   func(*client.Node, error) (*client.Node, error)
}

func (p *pairingBackend) Pair(ctx context.Context, target controller.PairTarget, o controller.PairOptions) (*client.Node, error) {
	if p.instead != nil {
		return p.instead()
	}
	report := o.Progress
	o.Progress = func(ctx context.Context, st controller.PairingStep) {
		if p.step != nil {
			p.step(st)
		}
		if report != nil {
			report(ctx, st)
		}
	}
	n, err := p.Backend.Pair(ctx, target, o)
	if p.after != nil {
		return p.after(n, err)
	}
	return n, err
}

// TestCommissionedAllTheSame: a commissioning that fails after the device joined
// answers the node.
func TestCommissionedAllTheSame(t *testing.T) {
	commission := func(t *testing.T, e *env, command string) (fsclient.Node, error) {
		t.Helper()
		payload, err := e.dev.Node().SetupPayload()
		if err != nil {
			t.Fatal(err)
		}
		if command == "commission_with_code" {
			return e.client.CommissionWithCode(e.ctx, payload.QR, true)
		}
		pc, err := controller.ParsePairingCode(payload.QR)
		if err != nil {
			t.Fatal(err)
		}
		return e.client.CommissionOnNetwork(e.ctx, pc.Passcode, 0, 0, "")
	}
	backend := func(p *pairingBackend) envOptions {
		return envOptions{backend: func(b controllerapi.Backend) controllerapi.Backend {
			p.Backend = b
			return p
		}}
	}
	for _, command := range []string{"commission_with_code", "commission_on_network"} {
		t.Run("the first read fails, "+command, func(t *testing.T) {
			e := newEnv(t, backend(&pairingBackend{after: func(n *client.Node, _ error) (*client.Node, error) {
				return n, fmt.Errorf("the node's start: %w", context.DeadlineExceeded)
			}}))
			n, err := commission(t, e, command)
			if err != nil {
				t.Fatalf("the device joined, and the answer is %v", err)
			}
			if nodes, err := e.client.GetNodes(e.ctx, false); err != nil || len(nodes) != 1 || nodes[0].NodeID != n.NodeID {
				t.Errorf("answered node %d, get_nodes %+v %v", n.NodeID, nodes, err)
			}
		})
	}
	t.Run("the store refuses the node", func(t *testing.T) {
		var db *sql.DB
		p := &pairingBackend{step: func(st controller.PairingStep) {
			if st.Name == "GeneralCommissioning.Complete" && st.Phase == controller.PairingSucceeded {
				if _, err := db.Exec("PRAGMA query_only=ON"); err != nil {
					t.Error(err)
				}
			}
		}}
		var failed error
		p.after = func(n *client.Node, err error) (*client.Node, error) {
			failed = err
			return n, err
		}
		o := backend(p)
		o.configure = func(c *controller.Config) {
			db = c.DB
			db.SetMaxOpenConns(1)
		}
		e := newEnv(t, o)
		defer func() { _, _ = db.Exec("PRAGMA query_only=OFF") }()
		_, err := commission(t, e, "commission_with_code")
		if failed == nil {
			t.Fatal("the store took the node")
		}
		if err != nil {
			t.Errorf("the device joined, and the answer is %v", err)
		}
	})
	t.Run("a node that was there before", func(t *testing.T) {
		p := &pairingBackend{}
		e := newEnv(t, backend(p))
		n := e.commission()
		node := e.ctrl.Registry().GetByAddress(e.ctrl.Fabric().AddressOf(datatype.NodeID(n.NodeID)))
		for _, fail := range []error{client.ErrAlreadyCommissioned, client.ErrFabricOperationInProgress, client.ErrClosed, context.Canceled} {
			p.instead = func() (*client.Node, error) { return node, fail }
			if _, err := e.client.CommissionWithCode(e.ctx, "MT:Y.K90Q1212-10648G00", true); err == nil {
				t.Errorf("%v: answered as commissioned", fail)
			} else if pe := (*protocol.Error)(nil); !errors.As(err, &pe) || pe.ErrorCode != protocol.NodeCommissionFailed {
				t.Errorf("%v: %v", fail, err)
			}
		}
	})
}
