// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"context"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/commissioner"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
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
