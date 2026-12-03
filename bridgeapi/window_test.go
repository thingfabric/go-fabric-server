// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi_test

import (
	"encoding/json"
	"testing"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
)

type windowAnswer = fsclient.PairingWindow

// TestPairingCodesFollowTheOpenWindow: pairing_codes and the
// commissioning_window event name the window that is open, by kind and
// generation, with codes that pair with it — the configured ones for the
// node's own window, none for a window opened with other credentials
// (another surface's fresh window, an administrator's), whose codes the
// node does not give (decision 30).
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
	if err := n.OpenBasicWindow(e.ctx, creds); err != nil {
		t.Fatal(err)
	}
	ev := event(t, e.host.Client, "commissioning_window", func(raw json.RawMessage) bool {
		var w windowAnswer
		return json.Unmarshal(raw, &w) == nil && w.Window == "basic"
	})
	var w windowAnswer
	decode(t, ev, &w)
	if w.QR != nil || w.Manual != nil || w.Generation <= own.Generation {
		t.Fatalf("the event of a fresh window: %s", ev)
	}
	basic := codes()
	if basic.QR != nil || basic.Manual != nil || basic.Window != "basic" || basic.Generation != w.Generation {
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
