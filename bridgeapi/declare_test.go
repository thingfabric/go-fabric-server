// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi_test

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/internal/daemon"
)

// restartHalf stops the bridge half and its node, restarts the node on
// the same store (fabrictest.Device.Restart) and binds a fresh half to it
// behind a fresh listener: the daemon's restart, as far as /bridge sees
// it. It returns the new client.
func (e *env) restartHalf(t *testing.T) *fsclient.Bridge {
	t.Helper()
	_ = e.host.Close()
	e.br.Shutdown(e.ctx)
	if err := e.dev.Restart(e.ctx); err != nil {
		t.Fatal(err)
	}
	br := bridgeapi.New(bridgeapi.Options{Version: "test", GoFabricVersion: "v-test", Logger: logger(), SubscriptionPoll: 50 * time.Millisecond})
	if err := br.Start(e.ctx, e.dev.Node()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(daemon.MuxWith(e.api, br, "", "test"))
	t.Cleanup(func() { br.Shutdown(e.ctx); srv.Close() })
	b, err := fsclient.DialBridge(e.ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/bridge", fsclient.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// TestDeclareForgetsAcrossRestart (SR-P2-brdg-40): docs/protocol.md
// says the document is the whole topology and a key it no longer names is
// removed and its endpoint number forgotten. After a restart the half
// knows no device (s.devices is empty), so the first declaration that
// leaves a key out forgets nothing: the key keeps its number, and its
// reservation stays in the node's store for good — no later declaration
// names it as "old" either. The fix needs a listing of the node's stored
// reservations from go-fabric (decision 35); skipped until the lift that
// carries it.
func TestDeclareForgetsAcrossRestart(t *testing.T) {
	t.Skip("waits for go-fabric: list and forget a node's stored endpoint reservations (decision 35; the issue drafted in the phase-2 fix wave)")
	e := newEnv(t, bridgeapi.Options{})
	const ab = `{"devices":[{"key":"a","type":"OnOffLight"},{"key":"b","type":"OnOffLight"}]}`
	res, err := e.host.Declare(e.ctx, doc(ab))
	if err != nil {
		t.Fatal(err)
	}
	first := endpoints(t, res)

	host := e.restartHalf(t)
	res, err = host.Declare(e.ctx, doc(`{"devices":[{"key":"a","type":"OnOffLight"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("declare {a} after the restart: removed %v", res.Removed)
	res, err = host.Declare(e.ctx, doc(ab))
	if err != nil {
		t.Fatal(err)
	}
	again := endpoints(t, res)
	if again["b"] == first["b"] {
		t.Fatalf("b, left out of the first declaration after the restart, got its number %d back: it was not forgotten (docs/protocol.md: a key the document no longer names is forgotten)", again["b"])
	}
}

// TestRemoveCyclesHoldNumbers (SR-P2-bound-41): a client that cycles
// fresh keys through declare and remove leaves one stored reservation per
// key; nothing lists them, no declaration forgets them (they are not
// declared), and they survive a restart. The endpoint numbers march on
// and the node's store grows with every cycle (SR-P0-bound-67's
// persistence, which its caps per declaration did not cover). Skipped
// with TestDeclareForgetsAcrossRestart, for the same go-fabric issue.
func TestRemoveCyclesHoldNumbers(t *testing.T) {
	t.Skip("waits for go-fabric: list and forget a node's stored endpoint reservations (decision 35; the issue drafted in the phase-2 fix wave)")
	e := newEnv(t, bridgeapi.Options{})
	const cycles = 200
	var firstEP uint16
	for i := range cycles {
		key := fmt.Sprintf("k%d", i)
		res, err := e.host.Declare(e.ctx, doc(`{"devices":[{"key":"`+key+`","type":"OnOffLight"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			firstEP = endpoints(t, res)[key]
		}
		if err := e.host.Remove(e.ctx, key); err != nil {
			t.Fatal(err)
		}
	}
	host := e.restartHalf(t)
	// The owner's client after the restart: one device, and an empty
	// declaration before it ("removes every device").
	if _, err := host.Declare(e.ctx, doc(`{"devices":[]}`)); err != nil {
		t.Fatal(err)
	}
	res, err := host.Declare(e.ctx, doc(`{"devices":[{"key":"fresh","type":"OnOffLight"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	got := endpoints(t, res)["fresh"]
	// k0 still holds its number: a re-declare gets it back.
	res, err = host.Declare(e.ctx, doc(`{"devices":[{"key":"fresh","type":"OnOffLight"},{"key":"k0","type":"OnOffLight"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	k0 := endpoints(t, res)["k0"]
	t.Logf("first number %d, a fresh key after %d cycles and a restart %d, k0 re-declared %d", firstEP, cycles, got, k0)
	if k0 == firstEP {
		t.Fatalf("%d removed keys still hold their endpoint numbers after a restart and an empty declaration (k0 got %d back; the next fresh key got %d): the reservations accumulate without bound and no command lists or frees them short of forget by a key the client must remember", cycles, k0, got)
	}
}

// TestDeclaredStringsReachControllerCapped (a standing guard of the
// phase-2 review): a declared device's vendor beyond 32 bytes is refused
// at the door, and a name and addresses of 4 KiB each reach a controller
// as BridgedDeviceBasicInformation strings of at most 32 bytes.
func TestDeclaredStringsReachControllerCapped(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	long := strings.Repeat("v", 4096)
	// A vendor beyond the cap is refused at the door (go-fabric's kit).
	if _, err := e.host.Declare(e.ctx, map[string]any{"devices": []any{map[string]any{"key": "s", "type": "OnOffLight", "vendor": long}}}); err == nil || !strings.Contains(err.Error(), "max 32") {
		t.Fatalf("a vendor of 4 KiB: %v", err)
	}
	d := map[string]any{"devices": []any{map[string]any{"key": "s", "type": "OnOffLight", "name": long, "device_address": long, "channel_address": long}}}
	res, err := e.host.Declare(e.ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	ep := endpoints(t, res)["s"]
	id := e.controller()
	var n struct {
		Attributes map[string]any `json:"attributes"`
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		if err := e.ctl.Call(e.ctx, "get_node", map[string]any{"node_id": id}, &n); err != nil {
			t.Fatal(err)
		}
		if _, ok := n.Attributes[fmt.Sprintf("%d/57/5", ep)]; ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	var over []string
	for k, v := range n.Attributes {
		if s, ok := v.(string); ok && strings.HasPrefix(k, fmt.Sprintf("%d/57/", ep)) {
			t.Logf("%s: %d bytes", k, len(s))
			if len(s) > 32 {
				over = append(over, fmt.Sprintf("%s (%d bytes)", k, len(s)))
			}
		}
	}
	if len(over) > 0 {
		t.Fatalf("BridgedDeviceBasicInformation strings beyond the spec's 32 bytes reach the controller: %v", over)
	}
}
