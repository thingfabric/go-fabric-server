// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

// Package arch holds the architecture guard of the module: go-fabric is
// used through its facades only, and the layers of the server keep their
// order (concept v8 B.1, E.3). It is the counterpart of go-fabric's
// script/archcheck, as a test.
package arch

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	module   = "thingfabric.dev/go-fabric-server"
	goFabric = "thingfabric.dev/go-fabric/"
)

// facade are the go-fabric packages the server may import: the roles'
// facades and what their exported signatures hand out (the client/*
// packages the controller exposes, the attestation and commissioner types
// of controller.Config and controller.PairOptions), the snapshot, the
// generated schema and the <cluster>def packages under cluster/spec/.
var facade = map[string]bool{
	"node":                true,
	"node/metrics/expvar": true,
	"device":              true,
	// The type of node.Config.Surface and node.Node.Surface's report
	// (go-fabric ADR 0030): the bridge node's surface policies.
	"surface":                 true,
	"contract":                true,
	"parity":                  true,
	"schema":                  true,
	"controller":              true,
	"controller/client":       true,
	"controller/commissioner": true,
	"controller/attestation":  true,
	// The embedded DCL snapshot's vendor names under get_vendor_names
	// (controllerapi dclVendors, snapshot.Vendors). The trust stores left
	// it with go-fabric v0.33.0's controller.Trust (go-fabric#667,
	// SR-P1-adpt-115); moving get_vendor_names onto dcl's
	// VendorInfoService, which would let it go, is a change of its own.
	"controller/dcl/snapshot": true,
	// The DCL client of get_vendor_names (brief S2 §2): the ledger's
	// vendor records, as matterjs-server's vendor info service reads them
	// (role-neutral package since go-fabric v0.26.0, brief S15 §2).
	"dcl": true,
	// The network graph of the controller's nodes (brief S §2): the
	// service get_network_topology and the controller pages answer from
	// (go-fabric-ui's gofabric.ControllerOptions.Topology takes it).
	"controller/topology": true,
	// The type of controller.Config.Diagnostics (brief S11 §3, go-fabric
	// #483): the diagnostic trace's capacity, --controller-diagnostics-capacity.
	"diag": true,
	// The controller side of cameras (brief S8, go-fabric #410): the
	// service camera_* and send_webrtc_provider_command map onto; #410
	// expects the server to import this package only.
	"controller/camera": true,
	// The daemon's log ring (brief S-U5 §3, go-fabric #393): the
	// slog.Handler in front of the daemon's own, whose records, level and
	// stream go-fabric-ui's Operations port reads.
	"logring": true,
	// The BLE central type of controller.PairOptions.BLE, and the Thread
	// dataset codec the CJ report names as the dataset reader (go-fabric
	// notes/briefs/reports/CJ.md, 1.13: then controller/thread.DecodeDataset;
	// moved to thread in go-fabric v0.13.7, CHANGELOG "Removed").
	"controller/ble": true,
	"ble/bluez":      true,
	// The central over ESPHome Bluetooth proxies (brief S5): the second
	// ble.Central platform, beside ble/bluez.
	"ble/esphome": true,
	// The first device node's Wi-Fi driver through wpa_supplicant (brief
	// S13, go-fabric ADR 0031): node.Network.WiFi's Driver,
	// --bridge-wifi-interface; ble/bluez above is also its BLE peripheral
	// (node.Network.GATT, --bridge-bluetooth-adapter).
	"wifi/wpasupplicant": true,
	"thread":             true,
	"client/discovery":   true,
	"client/exchange":    true,
	"client/handshake":   true,
}

// exceptions are imports below the facade one package may make, each a
// reported facade gap. go-fabric v0.12.1's JSON route
// (client.EncodeJSON/DecodeJSON) closed Q1 (S3), and internal/wire is gone.
var exceptions = map[string]map[string]string{
	"bridgeapi": {
		// go-fabric's codec of generated values (cluster/spec/specjson,
		// go-fabric#664, v0.33.0) takes the definition's *spec.Field, and
		// only cluster/spec builds one (spec.Lookup, spec.AttributeField,
		// spec.CommandField) and decodes an attribute's node
		// (spec.DecodeAttribute, spec.Convert). Facade gap: specjson names
		// no field by cluster and attribute or command id, as
		// controller/client.AttributeField does (thingfabric/go-fabric#674).
		"cluster/spec": "specjson's fields",
	},
}

// testOnly are the go-fabric packages a test may import besides.
var testOnly = map[string]bool{
	"fabrictest": true, "clock": true,
	// The in-process pairing through a fake ESPHome proxy (brief S5 §1):
	// the fake proxy, the peripheral it fronts, and the BTP side of the
	// site device that serves it — fabrictest has no BLE device (report
	// S5, Questions).
	"ble/esphome/esphometest": true, "controller/ble/bletest": true,
	// The border-router registry's entries (brief S9 §2, go-fabric #461):
	// the type of controller.Controller.BorderRouters and of
	// topology.Build's second input, which only a test builds (S14).
	"thread/brdiscovery": true,
	// go-fabric's test camera for a host's in-process tests (brief S9 §3,
	// go-fabric #460 (d)): the camera of the controllerapi env.
	"controller/camera/cameratest": true,
}

// layers are the module's own import rules: a package may import only the
// module packages its entry lists ("" is any).
var layers = map[string][]string{
	"protocol":        {},
	"protocol/schema": {},
	"internal/gen":    {},
	"internal/arch":   {},
	"client":          {"protocol"},
	"controllerapi":   {"protocol", "protocol/schema"},
	"bridgeapi":       {"protocol", "protocol/schema"},
}

// testLayers widen layers for a package's tests.
var testLayers = map[string][]string{
	"controllerapi": {"client", "internal/daemon"},
	"bridgeapi":     {"client", "internal/daemon", "controllerapi"},
}

func isDef(rel string) bool {
	return strings.HasPrefix(rel, "cluster/spec/") && !strings.Contains(strings.TrimPrefix(rel, "cluster/spec/"), "/")
}

func TestImports(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	files, judged := 0, 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == "testdata" || strings.HasPrefix(name, ".") && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		files++
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		pkg := filepath.ToSlash(rel)
		isTest := strings.HasSuffix(path, "_test.go")
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			where := filepath.ToSlash(strings.TrimPrefix(path, root+string(os.PathSeparator)))
			switch {
			case strings.HasPrefix(p, goFabric):
				judged++
				if !facadeImport(pkg, strings.TrimPrefix(p, goFabric), isTest) {
					t.Errorf("%s imports %s: below go-fabric's facade", where, p)
				}
			case p == module || strings.HasPrefix(p, module+"/"):
				dep := strings.TrimPrefix(strings.TrimPrefix(p, module), "/")
				allowed, ruled := layers[pkg]
				if !ruled {
					continue
				}
				ok := dep == pkg // an external test package imports its own
				for _, a := range append(allowed, testLayersFor(pkg, isTest)...) {
					if dep == a {
						ok = true
					}
				}
				if !ok {
					t.Errorf("%s imports %s: outside the layers of %s", where, p, pkg)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 20 {
		t.Fatalf("walked %d files: the root is wrong", files)
	}
	// The bite line: a go-fabric import under another prefix than goFabric
	// (a path not rewritten, a module that moved) is judged by nothing
	// above, so a walk that judged none has not checked the facade.
	if judged == 0 {
		t.Fatalf("judged no import of %s: the module path is wrong", goFabric)
	}
}

// facadeImport reports whether package pkg may import go-fabric's dep.
func facadeImport(pkg, dep string, isTest bool) bool {
	if facade[dep] || isDef(dep) || isTest && testOnly[dep] {
		return true
	}
	_, ok := exceptions[pkg][dep]
	return ok
}

// TestGuardRefuses holds the guard itself: what it must refuse, it does.
func TestGuardRefuses(t *testing.T) {
	for _, c := range []struct {
		pkg, dep string
		test     bool
	}{
		{"controllerapi", "tlv", false},
		{"controllerapi", "cluster/spec", false},
		{"controllerapi", "im", false},
		{"controllerapi", "fabrictest", false},
		{"controllerapi", "controller/camera/cameratest", false},
		{"protocol", "transport/udp", false},
		{"client", "secure/setup", true},
		{"controllerapi", "cluster/spec/onoff/internal", false},
		{"bridgeapi", "endpoint", false},
		{"bridgeapi", "bridge", false},
		{"bridgeapi", "im", false},
		// The Q1 exception is gone (S3): no package reads TLV.
		{"controllerapi", "tlv", false},
		{"internal/wire", "tlv", false},
		// Test-only since S14: no production file builds the registry.
		{"controllerapi", "thread/brdiscovery", false},
	} {
		if facadeImport(c.pkg, c.dep, c.test) {
			t.Errorf("%s may not import %s", c.pkg, c.dep)
		}
	}
	for _, c := range []struct {
		pkg, dep string
		test     bool
	}{
		{"controllerapi", "controller/client", false},
		{"controllerapi", "controller/topology", false},
		{"controllerapi", "cluster/spec/onoff", false},
		{"controllerapi", "fabrictest", true},
		{"controllerapi", "controller/camera/cameratest", true},
		{"controllerapi", "thread/brdiscovery", true},
		{"bridgeapi", "cluster/spec/powersource", false},
		// The exception above, and only for bridgeapi.
		{"bridgeapi", "cluster/spec", false},
		{"bridgeapi", "device", false},
		{"bridgeapi", "node", false},
		{"bridgeapi", "surface", false},
	} {
		if !facadeImport(c.pkg, c.dep, c.test) {
			t.Errorf("%s may import %s", c.pkg, c.dep)
		}
	}
}

func testLayersFor(pkg string, isTest bool) []string {
	if !isTest {
		return nil
	}
	return testLayers[pkg]
}

// TestProtocolKnowsNoGoFabric: protocol and its schema tables import no
// go-fabric package at all (concept v8 E.3: "protocol kennt kein Matter").
func TestProtocolKnowsNoGoFabric(t *testing.T) {
	for _, dir := range []string{"protocol", "protocol/schema"} {
		entries, err := os.ReadDir(filepath.Join("..", "..", dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", dir, e.Name()), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				if strings.Contains(imp.Path.Value, goFabric) {
					t.Errorf("%s/%s imports %s", dir, e.Name(), imp.Path.Value)
				}
			}
		}
	}
}
