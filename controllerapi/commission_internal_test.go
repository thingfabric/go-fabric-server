// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/client/discovery"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/commissioner"
)

// TestBLEChoice: commission_with_code's BLE decision over its four inputs
// — a central, the code (manual; QR with bit 1; QR without), network_only,
// a resolved Wi-Fi or Thread entry — and the reasons in their precedence,
// the names of go-fabric-ui's BLESkipReason (fabricui/controller.go:613-616
// at v0.7.1).
func TestBLEChoice(t *testing.T) {
	// A QR code without the BLE bit, decoded by go-fabric rather than
	// written as a bit: matterjs-server's documented example, whose
	// discovery_capabilities the compat fixture
	// protocol/testdata/compat/parse_onboarding_payload.value.json says is
	// 4 (on the IP network only).
	withoutBLE, err := controller.ParsePairingCode("MT:Y.K90AFN00KA0648G00")
	if err != nil || withoutBLE.Manual || withoutBLE.Capabilities != 4 {
		t.Fatalf("the documented QR code: %+v, %v", withoutBLE, err)
	}
	// A QR code with the BLE bit. go-fabric's facade has no encoder that
	// sets it (node/credentials.go:102 and controller/client/window.go:149
	// at v0.18.0 fix DiscoveryOnIP; secure/setup.QRCode is below the
	// facade, internal/arch), so this one is the decoded code above with
	// the bit go-fabric documents for BLE (controller/code.go:40-42 at
	// v0.18.0: bit 1) set — not a decoded payload.
	withBLE := withoutBLE
	withBLE.Capabilities |= capabilityBLE
	manual, err := controller.ParsePairingCode("34970112332")
	if err != nil || !manual.Manual || manual.Capabilities != 0 {
		t.Fatalf("the documented manual code: %+v, %v", manual, err)
	}
	wifi := &commissioner.WiFiNetwork{SSID: "lab", Credentials: "secret12"}
	thread := &commissioner.ThreadNetwork{OperationalDataset: []byte{0x0e, 0x08, 0x00}}

	for _, c := range []struct {
		name        string
		central     bool
		pc          controller.PairingCode
		networkOnly bool
		wifi        *commissioner.WiFiNetwork
		thread      *commissioner.ThreadNetwork
		use         bool
		reason      string
	}{
		{"manual code, Wi-Fi", true, manual, false, wifi, nil, true, ""},
		{"manual code, Thread", true, manual, false, nil, thread, true, ""},
		{"QR with bit 1, both networks", true, withBLE, false, wifi, thread, true, ""},
		{"no central", false, manual, false, wifi, nil, false, "no_central"},
		{"no central before every other reason", false, withoutBLE, true, nil, nil, false, "no_central"},
		{"network_only", true, manual, true, wifi, nil, false, "network_only"},
		{"network_only before the code and the network", true, withoutBLE, true, nil, nil, false, "network_only"},
		{"QR without bit 1", true, withoutBLE, false, wifi, thread, false, "code_without_ble"},
		{"QR without bit 1 before the network", true, withoutBLE, false, nil, nil, false, "code_without_ble"},
		{"manual code, no network", true, manual, false, nil, nil, false, "no_network"},
		{"QR with bit 1, no network", true, withBLE, false, nil, nil, false, "no_network"},
	} {
		use, reason := bleChoice(c.central, c.pc, c.networkOnly, c.wifi, c.thread)
		if use != c.use || reason != c.reason {
			t.Errorf("%s: bleChoice = (%v, %q), want (%v, %q)", c.name, use, reason, c.use, c.reason)
		}
	}
}

// TestBLELogAttrs: the two lines' attributes — the network kind and the
// entries' ids as named or "default", never the SSID, the password or the
// dataset; the reason, with the hint for no_network only.
func TestBLELogAttrs(t *testing.T) {
	wifi := &commissioner.WiFiNetwork{SSID: "lab", Credentials: "secret12"}
	thread := &commissioner.ThreadNetwork{OperationalDataset: []byte{0x0e, 0x08, 0x00}}
	named := "office"
	empty := ""
	for _, c := range []struct {
		name                      string
		wifi                      *commissioner.WiFiNetwork
		thread                    *commissioner.ThreadNetwork
		wifiArg, threadArg        *string
		network, wifiID, threadID string
	}{
		{"Wi-Fi by default", wifi, nil, nil, nil, "wifi", "default", ""},
		{"Wi-Fi by an empty id", wifi, nil, &empty, nil, "wifi", "default", ""},
		{"Wi-Fi by name", wifi, nil, &named, nil, "wifi", "office", ""},
		{"Thread by default", nil, thread, nil, nil, "thread", "", "default"},
		{"both", wifi, thread, &named, nil, "wifi+thread", "office", "default"},
	} {
		got := attrMap(bleUsed(c.wifi, c.thread, c.wifiArg, c.threadArg))
		if got["network"] != c.network || got["wifi_id"] != c.wifiID || got["thread_id"] != c.threadID {
			t.Errorf("%s: %v", c.name, got)
		}
		for k, v := range got {
			if strings.Contains(k, "ssid") || v == "lab" || v == "secret12" || strings.Contains(v, "0e08") {
				t.Errorf("%s: a credential in the log attributes: %s=%q", c.name, k, v)
			}
		}
	}
	for _, reason := range []string{bleSkipNoCentral, bleSkipNetworkOnly, bleSkipCode, bleSkipNoNetwork} {
		got := attrMap(bleSkipped(reason))
		if got["reason"] != reason || (got["hint"] != "") != (reason == bleSkipNoNetwork) {
			t.Errorf("%s: %v", reason, got)
		}
	}
}

func attrMap(attrs []slog.Attr) map[string]string {
	m := make(map[string]string, len(attrs))
	for _, a := range attrs {
		m[a.Key] = a.Value.String()
	}
	return m
}

// TestDiscoveryTimeoutBound pins discovery_timeout_s against the
// time.Duration conversion: a value beyond 48 hours is
// refused before it is converted, never wrapped into a negative duration
// that falls back to the default.
func TestDiscoveryTimeoutBound(t *testing.T) {
	for _, v := range []string{"1e10", "9.3e9", "1e300", "172800.000001", "0", "-1", `"5"`} {
		if d, perr := discoveryTimeout("commission_with_code", json.RawMessage(v)); perr == nil {
			t.Errorf("%s accepted as %v", v, d)
		} else if !strings.Contains(perr.Details, "above 0 and at most 172800, got") {
			t.Errorf("%s: %q, want matterjs-server's text", v, perr.Details)
		}
	}
	for v, want := range map[string]time.Duration{"172800": 48 * time.Hour, "0.5": 500 * time.Millisecond, "null": 0} {
		if d, perr := discoveryTimeout("commission_with_code", json.RawMessage(v)); perr != nil || d != want {
			t.Errorf("%s: %v %v, want %v", v, d, perr, want)
		}
	}
}

// TestSearchTimeoutBoundsTheSearchOnly (#95):
// discovery_timeout_s, else the daemon's PairTimeout (go-fabric's
// DefaultPairTimeout unless set), bounds the search; the commissioning's
// context carries no deadline of its own.
func TestSearchTimeoutBoundsTheSearchOnly(t *testing.T) {
	s := &Server{opts: Options{PairTimeout: controller.DefaultPairTimeout}, life: t.Context()}
	if d := s.searchTimeout(0); d != controller.DefaultPairTimeout {
		t.Errorf("default search bound %v, want %v", d, controller.DefaultPairTimeout)
	}
	if d := s.searchTimeout(2 * time.Second); d != 2*time.Second {
		t.Errorf("discovery_timeout_s 2: %v", d)
	}
	ctx, cancel := s.commissionContext(t.Context())
	defer cancel()
	if _, ok := ctx.Deadline(); ok {
		t.Error("the commissioning's context has a deadline")
	}
}

// TestCommissionBackstop pins the server's bound on a commissioning a
// device can stretch (go-fabric v0.33.0 lift): generous, above the search
// and above go-fabric's own handshake budgets. That every commissioning
// carries it is TestCommissionOptionsReachTheBackend's.
func TestCommissionBackstop(t *testing.T) {
	if CommissionBackstop < 10*time.Minute || CommissionBackstop <= controller.DefaultPairTimeout {
		t.Errorf("CommissionBackstop %v is not generous", CommissionBackstop)
	}
}

// TestCommissionFilter pins commission_on_network's filter: a filter_type
// outside 1 to 4 commissions without a filter, as matterjs-server
// (packages/ws-controller/src/server/WebSocketControllerHandler.ts:1428-1432);
// a filter beyond its field's width is refused, not truncated.
func TestCommissionFilter(t *testing.T) {
	i := func(v int) *int { return &v }
	u := func(v uint64) *uint64 { return &v }
	for _, ft := range []*int{nil, i(0), i(5), i(-1)} {
		id, perr := commissionFilter("commission_on_network", ft, nil)
		if perr != nil || id != discovery.AnyCommissionable() {
			t.Errorf("filter_type %v: %v %v, want any commissionable", ft, id, perr)
		}
	}
	if id, perr := commissionFilter("commission_on_network", i(1), u(5)); perr != nil || id != discovery.ByShortDiscriminator(5) {
		t.Errorf("short 5: %v %v", id, perr)
	}
	for _, c := range []struct {
		ft     int
		filter uint64
	}{{1, 16}, {1, 261}, {2, 4096}, {3, 0x10000}, {4, 0x1_0000_0000}} {
		if id, perr := commissionFilter("commission_on_network", i(c.ft), u(c.filter)); perr == nil {
			t.Errorf("filter_type %d filter %d accepted as %v", c.ft, c.filter, id)
		}
	}
	for _, c := range []struct {
		ft     int
		filter uint64
	}{{1, 15}, {2, 4095}, {3, 0xFFFF}, {4, 0xFFFF_FFFF}} {
		if _, perr := commissionFilter("commission_on_network", i(c.ft), u(c.filter)); perr != nil {
			t.Errorf("filter_type %d filter %d: %v", c.ft, c.filter, perr)
		}
	}
	if _, perr := commissionFilter("commission_on_network", i(2), nil); perr == nil {
		t.Error("filter_type 2 without a filter accepted")
	}
}
