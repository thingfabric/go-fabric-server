// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/surface"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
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

// TestTermsAndConditions: a device that requires terms and conditions is
// refused with what it asks for, by both commands, and stays
// uncommissioned; an acknowledgement of a lower version changes nothing, one
// that lacks a bit the device requires is refused by the device, and the
// right one commissions it.
func TestTermsAndConditions(t *testing.T) {
	deadline := uint32(4_000_000_000)
	policies := surface.Policies{Version: surface.Matter16, Extensions: surface.NewExtensions("BD-chip-GeneralCommissioning-TermsAndConditions")}
	requiring := func(cfg *node.Config) {
		cfg.Surface = policies
		cfg.Commissioning.TermsAndConditions = &node.TermsAndConditions{Version: 2, Acknowledgements: 0b11, UpdateDeadline: &deadline}
	}
	for _, command := range []string{"commission_with_code", "commission_on_network"} {
		t.Run(command, func(t *testing.T) {
			e := newEnv(t, envOptions{device: requiring, surface: policies})
			payload, err := e.dev.Node().SetupPayload()
			if err != nil {
				t.Fatal(err)
			}
			commission := func(terms *fsclient.Terms) (fsclient.Node, error) {
				pin, disc := e.dev.Passcode(), uint64(e.dev.Discriminator())
				switch {
				case command == "commission_with_code" && terms == nil:
					return e.client.CommissionWithCode(e.ctx, payload.QR, true)
				case command == "commission_with_code":
					return e.client.CommissionWithCodeAndTerms(e.ctx, payload.QR, true, *terms)
				case terms == nil:
					return e.client.CommissionOnNetwork(e.ctx, pin, 2, disc, "")
				}
				return e.client.CommissionOnNetworkWithTerms(e.ctx, pin, 2, disc, "", *terms)
			}
			refused := func(name string, terms *fsclient.Terms, reason string) *protocol.Error {
				t.Helper()
				_, err := commission(terms)
				pe := wantCode(t, err, protocol.NodeCommissionFailed, "")
				if pe.Reason == nil || *pe.Reason != reason {
					t.Fatalf("%s: %+v, want reason %s", name, pe, reason)
				}
				if fs, err := e.dev.Node().FabricInfos(e.ctx); err != nil || len(fs) != 0 {
					t.Fatalf("%s: the device has the fabrics %+v (%v)", name, fs, err)
				}
				return pe
			}
			for name, terms := range map[string]*fsclient.Terms{"no acknowledgement": nil, "a lower version": {Version: 1, Acknowledgements: 0b11}} {
				pe := refused(name, terms, protocol.ReasonTermsRequired)
				if pe.Terms == nil || pe.Terms.Version != 2 || pe.Terms.Deadline == nil || *pe.Terms.Deadline != deadline {
					t.Fatalf("%s: terms %+v, want version 2 and the deadline", name, pe.Terms)
				}
			}
			if pe := refused("a bit missing", &fsclient.Terms{Version: 2, Acknowledgements: 0b01}, protocol.ReasonOther); pe.Terms != nil || !strings.Contains(pe.Details, "RequiredTcNotAccepted") {
				t.Fatalf("a bit missing: %+v", pe)
			}
			n, err := commission(&fsclient.Terms{Version: 2, Acknowledgements: 0b11})
			if err != nil || n.NodeID == 0 {
				t.Fatalf("with the acknowledgement: node %d, %v", n.NodeID, err)
			}
			// TCAcceptedVersion and TCAcknowledgements.
			got, err := e.client.ReadAttribute(e.ctx, n.NodeID, "0/48/5", "0/48/7")
			if err != nil || fmt.Sprint(got["0/48/5"]) != "2" || fmt.Sprint(got["0/48/7"]) != "3" {
				t.Fatalf("the device recorded %v (%v), want version 2 and the bits 3", got, err)
			}
		})
	}
}

// TestTermsArguments: the two arguments are uint16 and come together.
func TestTermsArguments(t *testing.T) {
	e := newEnv(t, envOptions{})
	for command, args := range map[string]map[string]any{
		"commission_with_code":  {"code": "MT:Y.K90AFN00KA0648G00"},
		"commission_on_network": {"setup_pin_code": e.dev.Passcode()},
	} {
		for _, c := range []struct {
			terms   map[string]any
			details string
		}{
			{map[string]any{"tc_version": 1}, "together"},
			{map[string]any{"tc_acknowledgements": 1}, "together"},
			{map[string]any{"tc_version": 1, "tc_acknowledgements": 65536}, ""},
			{map[string]any{"tc_version": -1, "tc_acknowledgements": 1}, ""},
		} {
			maps.Copy(c.terms, args)
			wantCode(t, e.client.Call(e.ctx, command, c.terms, nil), protocol.InvalidArguments, c.details)
		}
	}
}
