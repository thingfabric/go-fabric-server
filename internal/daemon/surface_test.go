// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/schema"
	"thingfabric.dev/go-fabric/surface"
)

// TestSurfacePolicies: the three flags become the bridge node's
// node.Config.Surface; an unknown register ID fails with every known one,
// an unknown level or profile with go-fabric's own error.
func TestSurfacePolicies(t *testing.T) {
	t.Setenv("FABRIC_SERVER_BRIDGE_SPEC_LEVEL", "1.4.2")
	c, err := ParseFlags([]string{"--bridge-extensions", " BD-chip-Valve-RulesInServer, BD-chip-Thermostat-Events ,", "--bridge-profile", "apple-home"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	p, err := surfacePolicies(c)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Extensions.IDs(), []string{"BD-chip-Thermostat-Events", "BD-chip-Valve-RulesInServer"}) || p.Level != "1.4.2" || !slices.Equal(p.Profiles, []string{"apple-home"}) {
		t.Fatalf("%+v", p)
	}
	cfg, err := bridgeConfig(c, primaryNode(c), nil, nil, nil)
	if err != nil || cfg.Surface.Digest() != p.Digest() || cfg.Network.MDNS.(node.MDNSResponder).Interfaces != nil {
		t.Fatalf("bridgeConfig: %v %+v", err, cfg.Network)
	}
	if p, err := surfacePolicies(Config{}); err != nil || p.Version != surface.Matter16 || p.Extensions != nil || p.Level != "" || p.Profiles != nil {
		t.Fatalf("zero flags: %+v %v", p, err)
	}
	_, err = surfacePolicies(Config{BridgeExtensions: "BD-chip-Thermostat-Events,BD-typo"})
	if err == nil || !strings.Contains(err.Error(), `"BD-typo"`) {
		t.Fatalf("unknown ID: %v", err)
	}
	// An ID an earlier release took and go-fabric has removed since selects
	// nothing and refuses no start; the others keep their effect.
	if p, err := surfacePolicies(Config{BridgeExtensions: "BD-chip-Thermostat-Schedules, BD-chip-Thermostat-Suggestions,BD-chip-Thermostat-Events"}); err != nil || !slices.Equal(p.Extensions.IDs(), []string{"BD-chip-Thermostat-Events"}) {
		t.Errorf("former IDs: %v %v", p.Extensions.IDs(), err)
	}
	if p, err := surfacePolicies(Config{BridgeExtensions: "BD-chip-Thermostat-Schedules"}); err != nil || p.Extensions != nil {
		t.Errorf("a former ID alone: %v %v", p.Extensions, err)
	}
	for id := range formerExtensions {
		if slices.Contains(extensionList(), id) {
			t.Errorf("%s is declared by go-fabric again", id)
		}
	}
	for _, id := range extensionList() {
		if !strings.Contains(err.Error(), id) {
			t.Errorf("%v does not list %s", err, id)
		}
	}
	if _, err := surfacePolicies(Config{BridgeSpecLevel: "9.9"}); !errors.Is(err, surface.ErrLevelAboveVersion) {
		t.Errorf("level above the version: %v", err)
	}
	// go-fabric knows the levels of later Matter versions too: one is refused
	// as a level it does not know is, and the help does not offer it.
	for _, l := range schema.Levels() {
		_, err := surfacePolicies(Config{BridgeSpecLevel: string(l)})
		offered := slices.Contains(strings.Split(levelList(), ", "), string(l))
		if of16 := strings.HasPrefix(string(l), "1.4") || strings.HasPrefix(string(l), "1.5") || strings.HasPrefix(string(l), "1.6"); (err == nil) != of16 || offered != of16 {
			t.Errorf("level %s: %v, offered %v", l, err, offered)
		}
	}
	if _, err := surfacePolicies(Config{BridgeSpecLevel: "1.7"}); !errors.Is(err, surface.ErrLevelAboveVersion) || !strings.HasPrefix(err.Error(), "--bridge-spec-level: ") || !strings.Contains(err.Error(), "1.6.1") {
		t.Errorf("level 1.7: %v", err)
	}
	if _, err := surfacePolicies(Config{BridgeProfile: "nope"}); !errors.Is(err, surface.ErrUnknownProfile) || !strings.Contains(err.Error(), "apple-home") {
		t.Errorf("unknown profile: %v", err)
	}
}

// TestFormerExtensionsLogged: the start names each former ID of
// --bridge-extensions once, and no other.
func TestFormerExtensionsLogged(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	warnFormerExtensions(Config{BridgeExtensions: "BD-chip-Thermostat-Schedules, BD-chip-Thermostat-Events"}, log)
	if got := logs.String(); strings.Count(got, "fabricserver.bridge.extension_dropped") != 1 || !strings.Contains(got, "id=BD-chip-Thermostat-Schedules") {
		t.Errorf("the log:\n%s", got)
	}
}

// TestExtensionHelpFromGoFabric: --bridge-extensions'
// help lists go-fabric's register IDs as go-fabric declares them, and no
// other.
func TestExtensionHelpFromGoFabric(t *testing.T) {
	help := extensionHelp()
	list, ok := strings.CutPrefix(help, "known: ")
	if named := strings.Split(list, ", "); !ok || !slices.Equal(named, extensionList()) {
		t.Errorf("the help %q, go-fabric declares %v", help, extensionList())
	}
}

// registerID is an ID of go-fabric's extension register as the docs write it.
var registerID = regexp.MustCompile("`(BD-[A-Za-z0-9-]+)`")

// TestOperationsDocsNameGoFabricExtensions: the
// --bridge-extensions row of docs/operations.md names exactly go-fabric's
// register IDs (node.AheadRows), so the page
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
// node's node.MDNSResponder.Interfaces — the configured node's and a registry
// node's — trimmed, an empty name kept for Config.Validate to refuse.
func TestBridgeMDNSInterfaces(t *testing.T) {
	c, err := ParseFlags([]string{"--bridge-mdns-interfaces", " enp1s0, wlan0"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []nodeSpec{primaryNode(c), {Listen: ":5541", Passcode: 20202022, Discriminator: 3841, VendorID: 0xFFF1, ProductID: 0x8001, Store: "nodes/n1"}} {
		cfg, err := bridgeConfig(c, s, nil, nil, nil)
		if err != nil || !slices.Equal(cfg.Network.MDNS.(node.MDNSResponder).Interfaces, []string{"enp1s0", "wlan0"}) || cfg.Network.Listen != s.Listen {
			t.Fatalf("%+v: %+v %v", s, cfg.Network, err)
		}
	}
	if got := interfaceNames("eth0,,eth1"); !slices.Equal(got, []string{"eth0", "", "eth1"}) {
		t.Fatalf("an empty name dropped: %q", got)
	}
}

// matter16 are the policies the devices of the tests are composed under.
var matter16 = surface.Policies{Version: matterVersion}
