// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/surface"
)

// TestSurfacePolicies: the three flags become the bridge node's
// node.Config.Surface; an unknown register ID fails with every known one,
// an unknown level or profile with go-fabric's own error.
func TestSurfacePolicies(t *testing.T) {
	t.Setenv("FABRIC_SERVER_BRIDGE_SPEC_LEVEL", "1.4.2")
	c, err := ParseFlags([]string{"--bridge-extensions", " BD-chip-Thermostat-Schedules, BD-chip-Thermostat-Events ,", "--bridge-profile", "apple-home"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	p, err := surfacePolicies(c)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Extensions.IDs(), []string{"BD-chip-Thermostat-Events", "BD-chip-Thermostat-Schedules"}) || p.Level != "1.4.2" || !slices.Equal(p.Profiles, []string{"apple-home"}) {
		t.Fatalf("%+v", p)
	}
	cfg, err := bridgeConfig(c, primaryNode(c), nil, nil, nil)
	if err != nil || cfg.Surface.Digest() != p.Digest() || cfg.Network.MDNS.Interfaces != nil {
		t.Fatalf("bridgeConfig: %v %+v", err, cfg.Network)
	}
	if got := retiredExtensions(c); !slices.Equal(got, []string{"BD-chip-Thermostat-Schedules"}) {
		t.Errorf("retired %v, want [BD-chip-Thermostat-Schedules] (go-fabric v0.29.0)", got)
	}
	if got := retiredExtensions(Config{BridgeExtensions: "BD-chip-Thermostat-Events"}); got != nil {
		t.Errorf("retired %v, want none", got)
	}
	if p, err := surfacePolicies(Config{}); err != nil || p.Extensions != nil || p.Level != "" || p.Profiles != nil {
		t.Fatalf("zero flags: %+v %v", p, err)
	}
	_, err = surfacePolicies(Config{BridgeExtensions: "BD-chip-Thermostat-Schedules,BD-typo"})
	if err == nil || !strings.Contains(err.Error(), `"BD-typo"`) {
		t.Fatalf("unknown ID: %v", err)
	}
	for _, id := range extensionList() {
		if !strings.Contains(err.Error(), id) {
			t.Errorf("%v does not list %s", err, id)
		}
	}
	if _, err := surfacePolicies(Config{BridgeSpecLevel: "9.9"}); !errors.Is(err, surface.ErrLevelAbovePin) {
		t.Errorf("level above the pin: %v", err)
	}
	if _, err := surfacePolicies(Config{BridgeProfile: "nope"}); !errors.Is(err, surface.ErrUnknownProfile) || !strings.Contains(err.Error(), "apple-home") {
		t.Errorf("unknown profile: %v", err)
	}
}

// TestExtensionHelpFromGoFabric (SR-P3-doc-44): --bridge-extensions'
// help lists go-fabric's register IDs as go-fabric declares them: every
// ID that selects a feature as known, every retired one as retired, and
// no other.
func TestExtensionHelpFromGoFabric(t *testing.T) {
	help := extensionHelp()
	known, retired, _ := strings.Cut(help, "; retired")
	for _, id := range extensionList() {
		in := known
		if surface.ExtensionRetired(id) {
			in = retired
		}
		if !strings.Contains(in, id) {
			t.Errorf("%s is not where it belongs in %q", id, help)
		}
	}
	if len(surface.RetiredExtensions()) > 0 && retired == "" {
		t.Errorf("the help names no retired ID: %q", help)
	}
}

// registerID is an "Ahead of matter.js" register ID as the docs write it.
var registerID = regexp.MustCompile("`(BD-[A-Za-z0-9-]+)`")

// TestOperationsDocsNameGoFabricExtensions (SR-P3-doc-44): the
// --bridge-extensions row of docs/operations.md names exactly go-fabric's
// register IDs (node.AheadRows, the retired ones included), so the page
// moves with a go-fabric lift instead of keeping an old pin's list.
func TestOperationsDocsNameGoFabricExtensions(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "operations.md"))
	if err != nil {
		t.Fatal(err)
	}
	var row string
	for line := range strings.SplitSeq(string(b), "\n") {
		if strings.HasPrefix(line, "| `--bridge-extensions`") {
			row = line
		}
	}
	if row == "" {
		t.Fatal("docs/operations.md has no --bridge-extensions row")
	}
	var named []string
	for _, m := range registerID.FindAllStringSubmatch(row, -1) {
		named = append(named, m[1])
	}
	slices.Sort(named)
	named = slices.Compact(named)
	if want := extensionList(); !slices.Equal(named, want) {
		t.Errorf("docs/operations.md names %v, go-fabric declares %v", named, want)
	}
}

// TestBridgeMDNSInterfaces: --bridge-mdns-interfaces reaches every device
// node's node.MDNS.Interfaces — the configured node's and a registry
// node's — trimmed, an empty name kept for Config.Validate to refuse.
func TestBridgeMDNSInterfaces(t *testing.T) {
	c, err := ParseFlags([]string{"--bridge-mdns-interfaces", " enp1s0, wlan0"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []nodeSpec{primaryNode(c), {Listen: ":5541", Passcode: 20202022, Discriminator: 3841, VendorID: 0xFFF1, ProductID: 0x8001, Store: "nodes/n1"}} {
		cfg, err := bridgeConfig(c, s, nil, nil, nil)
		if err != nil || !slices.Equal(cfg.Network.MDNS.Interfaces, []string{"enp1s0", "wlan0"}) || cfg.Network.Listen != s.Listen {
			t.Fatalf("%+v: %+v %v", s, cfg.Network, err)
		}
	}
	if got := mdnsInterfaces("eth0,,eth1"); !slices.Equal(got, []string{"eth0", "", "eth1"}) {
		t.Fatalf("an empty name dropped: %q", got)
	}
}
