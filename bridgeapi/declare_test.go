// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/internal/daemon"
	"thingfabric.dev/go-fabric-server/protocol"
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
	br := bridgeapi.New(bridgeapi.Options{Surface: matter16, Version: "test", GoFabricVersion: "v-test", Logger: logger(), SubscriptionPoll: 50 * time.Millisecond})
	if err := br.Start(e.ctx, e.dev.Node()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(daemon.Mux(e.api, br, ""))
	t.Cleanup(func() { br.Shutdown(e.ctx); srv.Close() })
	b, err := fsclient.DialBridge(e.ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/bridge", fsclient.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// TestDeclaredStringsReachControllerCapped: a declared device's vendor beyond
// 32 bytes is refused at the door, and a name of 4 KiB reaches a controller as
// BridgedDeviceBasicInformation strings of at most 32 bytes.
func TestDeclaredStringsReachControllerCapped(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	long := strings.Repeat("v", 4096)
	// A vendor beyond the cap is refused at the door (go-fabric's kit).
	if res, err := e.host.Declare(e.ctx, map[string]any{"devices": []any{map[string]any{"key": "s", "type": "OnOffLight", "vendor": long}}}); !strings.Contains(refusal(res, err), "max 32") {
		t.Fatalf("a vendor of 4 KiB: %q", refusal(res, err))
	}
	d := map[string]any{"devices": []any{map[string]any{"key": "s", "type": "OnOffLight", "name": long}}}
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

// TestDeviceKey (go-fabric v0.37.0, #129): device_key groups the declarations
// that are one physical device (device.KeyOf) and is part of what a
// declaration declares, so a changed key replaces the device; one beyond
// MaxKeyBytes is refused. The retired device_address and channel_address are
// refused, by declare as any unknown member and by host by name.
func TestDeviceKey(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	two := func(key string) json.RawMessage {
		return doc(fmt.Sprintf(`{"devices":[{"key":"a","type":"OnOffLight","device_key":%q},{"key":"b","type":"OnOffLight","device_key":"one"}]}`, key))
	}
	res, err := e.host.Declare(e.ctx, two("one"))
	if err != nil || res.Devices[0].Action != "added" || res.Devices[1].Action != "added" {
		t.Fatalf("declare %+v %v", res, err)
	}
	if res, err = e.host.Declare(e.ctx, two("one")); err != nil || res.Devices[0].Action != "unchanged" || res.Devices[1].Action != "unchanged" {
		t.Fatalf("the same declaration %+v %v", res, err)
	}
	if res, err = e.host.Declare(e.ctx, two("other")); err != nil || res.Devices[0].Action != "replaced" || res.Devices[1].Action != "unchanged" {
		t.Fatalf("a changed device_key %+v %v", res, err)
	}
	long := strings.Repeat("k", bridgeapi.MaxKeyBytes+1)
	if res, err := e.host.Declare(e.ctx, two(long)); !strings.Contains(refusal(res, err), "devices[0].device_key: 257 bytes, at most 256") {
		t.Fatalf("a device_key beyond the cap: %q", refusal(res, err))
	}
	for _, member := range []string{"device_address", "channel_address"} {
		res, err := e.host.Declare(e.ctx, doc(fmt.Sprintf(`{"devices":[{"key":"a","type":"OnOffLight",%q:"SN1"}]}`, member)))
		if got := refusal(res, err); !strings.Contains(got, member) {
			t.Fatalf("declare with %s: %q", member, got)
		}
		err = e.host.Call(e.ctx, "host", map[string]any{"device": "a", member: "SN1"}, nil)
		var perr *protocol.Error
		if !errors.As(err, &perr) || perr.ErrorCode != protocol.InvalidArguments || !strings.Contains(perr.Details, "device_key") {
			t.Fatalf("host with %s: %v", member, err)
		}
	}
}

// TestBridgedIdentityStated (go-fabric v0.37.0, #129): a bridged device's
// BridgedDeviceBasicInformation serves VendorID, ProductID and ProductName
// only where the declaration states them (the declared cluster's initial), no
// longer a fallback of go-fabric's; a stated VendorID 0 or above 0xFFF4, or
// ProductID 0, refuses the device.
func TestBridgedIdentityStated(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	res, err := e.host.Declare(e.ctx, doc(`{"devices":[
	 {"key":"plain","type":"OnOffLight","name":"Plain","vendor":"V"},
	 {"key":"stated","type":"OnOffLight","name":"Stated","clusters":{"BridgedDeviceBasicInformation":{"initial":{"vendorId":4996,"productId":5,"productName":"PN"}}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	eps := endpoints(t, res)
	id := e.controller()
	var n struct {
		Attributes map[string]any `json:"attributes"`
	}
	at := func(key, attr string) string { return fmt.Sprintf("%d/57/%s", eps[key], attr) }
	deadline := time.Now().Add(20 * time.Second)
	for {
		if err := e.ctl.Call(e.ctx, "get_node", map[string]any{"node_id": id}, &n); err != nil {
			t.Fatal(err)
		}
		_, a := n.Attributes[at("plain", "5")]
		_, b := n.Attributes[at("stated", "5")]
		if a && b || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, attr := range []string{"2", "3", "4", "14"} { // VendorID, ProductName, ProductID, ProductLabel
		if v, ok := n.Attributes[at("plain", attr)]; ok {
			t.Errorf("%s = %v on a device that states none", at("plain", attr), v)
		}
	}
	if n.Attributes[at("plain", "1")] != "V" {
		t.Errorf("VendorName %v, want V", n.Attributes[at("plain", "1")])
	}
	for attr, want := range map[string]string{"2": "4996", "3": "PN", "4": "5"} {
		if got := fmt.Sprint(n.Attributes[at("stated", attr)]); got != want {
			t.Errorf("%s = %v, want %v", at("stated", attr), got, want)
		}
	}
	for _, init := range []string{`{"vendorId":0}`, `{"vendorId":65525}`, `{"productId":0}`} {
		if res, err := e.host.Declare(e.ctx, doc(`{"devices":[{"key":"x","type":"OnOffLight","clusters":{"BridgedDeviceBasicInformation":{"initial":`+init+`}}}]}`)); !strings.Contains(refusal(res, err), "identity") {
			t.Errorf("%s: %q, want refused", init, refusal(res, err))
		}
	}
}
