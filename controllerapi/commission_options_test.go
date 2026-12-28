// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"context"
	"fmt"
	"testing"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/controllerapi"
)

// acceptingWiFi is a Wi-Fi driver that finds and joins every network.
type acceptingWiFi struct{}

func (acceptingWiFi) ScanNetworks(_ context.Context, ssid []byte) (status uint8, debugText string, results []contract.WiFiScanResult) {
	return 0, "", []contract.WiFiScanResult{{SSID: append([]byte(nil), ssid...), BSSID: make([]byte, 6), Channel: 6}}
}

func (acceptingWiFi) ConnectNetwork(context.Context, []byte, []byte) (status uint8, debugText string, errorValue int32) {
	return 0, "", 0
}

// withWiFi puts a Wi-Fi network on every commissioning, which the server
// itself does over BLE only: the test's device has Wi-Fi and is found on the
// site's network.
type withWiFi struct{ controllerapi.Backend }

func (b withWiFi) Pair(ctx context.Context, target controller.PairTarget, opts controller.PairOptions) (*client.Node, error) {
	opts.WiFi = &controller.WiFiNetwork{SSID: "lab", Credentials: "secret12"}
	return b.Backend.Pair(ctx, target, opts)
}

// TestRegulatoryConfiguration: a device with Wi-Fi stores the location and
// the country code of the server's settings, read back from it over /ws:
// RegulatoryConfig (0/48/2) and Location (0/40/6). Without a setting they are
// IndoorOutdoor and "XX".
func TestRegulatoryConfiguration(t *testing.T) {
	indoor := node.RegulatoryIndoor
	for _, c := range []struct {
		name     string
		server   controllerapi.Options
		location controller.RegulatoryLocation
		country  string
	}{
		{"set", controllerapi.Options{RegulatoryLocation: &indoor, RegulatoryCountryCode: "NL"}, node.RegulatoryIndoor, "NL"},
		{"unset", controllerapi.Options{}, node.RegulatoryIndoorOutdoor, "XX"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, envOptions{
				server:  c.server,
				device:  func(cfg *node.Config) { cfg.Network.WiFi = &node.WiFi{Driver: acceptingWiFi{}} },
				backend: func(b controllerapi.Backend) controllerapi.Backend { return withWiFi{b} },
			})
			n := e.commission()
			got, err := e.client.ReadAttribute(e.ctx, n.NodeID, "0/48/2", "0/40/6")
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got["0/48/2"]) != fmt.Sprint(uint8(c.location)) || got["0/40/6"] != c.country {
				t.Fatalf("the device has RegulatoryConfig %v and Location %v, want %d and %s", got["0/48/2"], got["0/40/6"], c.location, c.country)
			}
			if o := e.api.PairOptions(); o.RegulatoryLocation == nil || *o.RegulatoryLocation != c.location || o.RegulatoryCountryCode != c.country {
				t.Errorf("the pages' template: %v %q", o.RegulatoryLocation, o.RegulatoryCountryCode)
			}
		})
	}
}
