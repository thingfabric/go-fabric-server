// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/protocol"
)

type windowAnswer = fsclient.PairingWindow

// TestPairingCodesFollowTheOpenWindow: pairing_codes and the
// commissioning_window event name the window that is open, by kind and
// generation, with codes that pair with it — the configured ones for the
// node's own window, the fresh window's own for a window another surface
// opened with other credentials (node.Node.WindowCodes, go-fabric#665,
// #94); an administrator's enhanced window stays without codes, the node
// holding only its verifier.
func TestPairingCodesFollowTheOpenWindow(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	n := e.dev.Node()
	sp, err := n.SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	codes := func() windowAnswer {
		t.Helper()
		w, err := e.host.Pairing(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	own := codes()
	if own.QR == nil || *own.QR != sp.QR || own.Manual == nil || *own.Manual != sp.Manual || own.Window != "own" || own.Generation == 0 {
		t.Fatalf("the own window: %+v", own)
	}
	creds, err := node.NewWindowCredentials(0)
	if err != nil {
		t.Fatal(err)
	}
	freshQR, freshManual, err := n.PairingCodesFor(creds)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.OpenBasicWindow(e.ctx, creds); err != nil {
		t.Fatal(err)
	}
	ev := event(t, e.host.Client, "commissioning_window", func(raw json.RawMessage) bool {
		var w windowAnswer
		return json.Unmarshal(raw, &w) == nil && w.Window == "basic"
	})
	var w windowAnswer
	decode(t, ev, &w)
	if w.QR == nil || *w.QR != freshQR || w.Manual == nil || *w.Manual != freshManual || w.Generation <= own.Generation {
		t.Fatalf("the event of a fresh window: %s", ev)
	}
	basic := codes()
	if basic.QR == nil || *basic.QR != freshQR || basic.Manual == nil || *basic.Manual != freshManual ||
		*basic.QR == sp.QR || basic.Window != "basic" || basic.Generation != w.Generation {
		t.Fatalf("pairing_codes during a fresh window: %+v", basic)
	}
	if err := n.CloseWindow(e.ctx); err != nil {
		t.Fatal(err)
	}
	// A node without a fabric reopens its own window on the configured
	// codes.
	event(t, e.host.Client, "commissioning_window", func(raw json.RawMessage) bool {
		var w windowAnswer
		return json.Unmarshal(raw, &w) == nil && w.Window == "own" && w.QR != nil && *w.QR == sp.QR
	})
	if again := codes(); again.QR == nil || *again.QR != sp.QR || again.Generation <= basic.Generation {
		t.Fatalf("after the fresh window: %+v", again)
	}
}

// TestWindowCodesAcrossReconnectAndRestart: a client that connects while a
// fresh window runs gets that window and its codes (#94); after a restart the
// fresh window is gone and pairing_codes gives the configured codes. The
// generation counts within one run of the node and starts again after a
// restart, so it is not compared across the restart.
func TestWindowCodesAcrossReconnectAndRestart(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	n := e.dev.Node()
	sp, err := n.SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.host.Pairing(e.ctx); err != nil {
		t.Fatal(err)
	}
	creds, err := node.NewWindowCredentials(0)
	if err != nil {
		t.Fatal(err)
	}
	freshQR, _, err := n.PairingCodesFor(creds)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.OpenBasicWindow(e.ctx, creds); err != nil {
		t.Fatal(err)
	}
	ev := event(t, e.host.Client, "commissioning_window", func(raw json.RawMessage) bool {
		var w windowAnswer
		return json.Unmarshal(raw, &w) == nil && w.Window == "basic"
	})
	var w windowAnswer
	decode(t, ev, &w)
	// Reconnect: a new client while the fresh window runs.
	_ = e.host.Close()
	b2 := e.redialBridge(fsclient.Options{})
	got, err := b2.Pairing(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Window != "basic" || got.QR == nil || *got.QR != freshQR || got.Manual == nil || got.Generation != w.Generation {
		t.Errorf("after a reconnect during the fresh window: %+v (event generation %d)", got, w.Generation)
	}
	_ = b2.Close()
	// Restart: the fresh window does not survive; the node's own window
	// on the configured codes.
	b3 := e.restartHalf(t)
	after, err := b3.Pairing(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.QR == nil || *after.QR != sp.QR || after.Window == "basic" {
		t.Errorf("after a restart: %+v (configured %s)", after, sp.QR)
	}
}

// TestPairingWindowCommands: a client opens the window of a node that opens
// none by itself, gets the codes that pair, opens another in its place and
// closes it; without a window pairing_codes has no codes.
func TestPairingWindowCommands(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	if err := e.host.ClosePairingWindow(e.ctx); err != nil {
		t.Fatal(err)
	}
	closed, err := e.host.Pairing(e.ctx)
	if err != nil || closed.Window != "none" || closed.QR != nil || closed.Manual != nil {
		t.Fatalf("no window open: %+v %v", closed, err)
	}
	first, err := e.host.OpenPairingWindow(e.ctx, 5*time.Minute)
	if err != nil || first.Window != "basic" || first.QR == nil || first.Manual == nil {
		t.Fatalf("open: %+v %v", first, err)
	}
	if w := e.dev.Node().Window(); !w.Open || w.Timeout != 5*time.Minute {
		t.Fatalf("the node's window: %+v", w)
	}
	second, err := e.host.OpenPairingWindow(e.ctx, 0)
	if err != nil || second.QR == nil || *second.QR == *first.QR || second.Generation <= first.Generation {
		t.Fatalf("open again: %+v %v", second, err)
	}
	if now, err := e.host.Pairing(e.ctx); err != nil || now.QR == nil || *now.QR != *second.QR {
		t.Fatalf("pairing_codes of the second window: %+v %v", now, err)
	}
	for _, d := range []time.Duration{time.Millisecond, 179 * time.Second, 901 * time.Second, -time.Minute} {
		var perr *protocol.Error
		if _, err := e.host.OpenPairingWindow(e.ctx, d); !errors.As(err, &perr) || perr.ErrorCode != protocol.InvalidArguments {
			t.Errorf("timeout %s: %v, want InvalidArguments", d, err)
		}
	}
}
