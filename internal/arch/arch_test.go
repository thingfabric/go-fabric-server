// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

// Package arch holds the architecture guard of the module: go-fabric is
// used through its facades only, go-fabric-ui by the daemon only, and the
// layers of the server keep their order (CONCEPT.md B.1, E.3); every
// package of the module is ruled. It is the counterpart of go-fabric's
// script/archcheck, as a test. Beside it, guards on the tests themselves
// (tests_test.go).
package arch

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	module   = "thingfabric.dev/go-fabric-server"
	goFabric = "thingfabric.dev/go-fabric/"
	// goFabricRoot is go-fabric's root package (doc.go only), which the
	// goFabric prefix with its slash does not match.
	goFabricRoot = "thingfabric.dev/go-fabric"
	goFabricUI   = "thingfabric.dev/go-fabric-ui"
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
	"surface":  true,
	"contract": true,
	// The typed Matter identifiers every facade signature names since
	// go-fabric v0.36.0 (datatype.ClusterID, EndpointNumber, NodeID, …;
	// CHANGELOG "Typed identifiers"): contract itself imports it.
	"datatype": true,
	// The field and payload types cluster/spec/specjson's signatures hand
	// out (spec.Field, spec.Encodable) since go-fabric v0.36.0 removed
	// specjson's aliases of them (CHANGELOG "Seam leaves", the alias
	// table): a Go signature that passes them on must name the type, as
	// bdx below. The generated <cluster>def packages' signatures name
	// cluster/spec's types too.
	"cluster/spec": true,
	// The definition of a cluster for tests, the one cluster outside the
	// Matter model go-fabric publishes; the vendors' are this module's own
	// cluster/custom.
	"cluster/custom/unittesting": true,
	"parity":                     true,
	"schema":                     true,
	"controller":                 true,
	"controller/client":          true,
	"controller/commissioner":    true,
	"controller/attestation":     true,
	// The embedded DCL snapshot's vendor names under get_vendor_names
	// (controllerapi dclVendors, snapshot.Vendors). The trust stores left
	// it with go-fabric v0.33.0's controller.Trust (go-fabric#667); moving get_vendor_names onto dcl's
	// VendorInfoService, which would let it go, is a change of its own.
	"controller/dcl/snapshot": true,
	// The DCL client of get_vendor_names: the ledger's
	// vendor records (a role-neutral package since go-fabric v0.26.0).
	"dcl": true,
	// The network graph of the controller's nodes: the
	// service get_network_topology and the controller pages answer from
	// (go-fabric-ui's gofabric.ControllerOptions.Topology takes it).
	"controller/topology": true,
	// The reads of what a node does not report, on a schedule: go-fabric's
	// rule for the Thread tables and the daemon's for single products.
	"controller/refresh": true,
	// The type of controller.Config.Diagnostics (go-fabric #483): the diagnostic trace's capacity, --controller-diagnostics-capacity.
	"diag": true,
	// The diagnostic reports' types (go-fabric docs/guides/diagnostic-reports.md): the
	// type package the node and controller facades' report aliases point
	// at (node.DiagnosticReport = diagreport.Report, AddDiagnosticSection's
	// diagreport.SectionSource), which the daemon's server report builds
	// on; go-fabric-ui's import guard admits it for the same reason.
	"diagreport": true,
	// The controller's OTA push: the type of
	// controller.OTAConfig.Images and of Controller.SoftwareUpdates, the
	// update manager check_node_update and update_node map onto, and the
	// image store the server's file-backed store (internal/otastore)
	// serves (softwareupdate.Blobs, BlobStreamer).
	"controller/softwareupdate": true,
	// The type softwareupdate.BlobStreamer.OpenBlob hands out (bdx.Blob,
	// go-fabric controller/softwareupdate/images.go:142-153 at v0.34.0):
	// internal/otastore implements the interface, and a Go method set
	// must name the type.
	"bdx": true,
	// The controller side of cameras (go-fabric #410): the
	// service camera_* and send_webrtc_provider_command map onto; #410
	// expects the server to import this package only.
	"controller/camera": true,
	// The daemon's log ring (go-fabric #393): the
	// slog.Handler in front of the daemon's own, whose records, level and
	// stream go-fabric-ui's Operations port reads.
	"logring": true,
	// The BLE central type of controller.PairOptions.BLE, and the Thread
	// dataset codec that reads a set_thread_dataset (thread.DecodeDatasetHex;
	// in controller/thread before go-fabric v0.13.7, CHANGELOG "Removed").
	"controller/ble": true,
	"ble/bluez":      true,
	// The central over ESPHome Bluetooth proxies: the second
	// ble.Central platform, beside ble/bluez.
	"ble/esphome": true,
	// The first device node's Wi-Fi driver through wpa_supplicant (go-fabric ADR 0031): node.Network.WiFi's Driver,
	// --bridge-wifi-interface; ble/bluez above is also its BLE peripheral
	// (node.Network.GATT, --bridge-bluetooth-adapter).
	"wifi/wpasupplicant": true,
	"thread":             true,
	// The reasons of controller.ThreadDiagnosticsBatch, which controller has no
	// aliases for, and the transport that asks a border router over REST.
	"thread/netdiag":   true,
	"thread/otbr":      true,
	"client/discovery": true,
	"client/exchange":  true,
	"client/handshake": true,
}

// exceptions are imports below the facade one package may make, each a
// reported facade gap. go-fabric v0.12.1's JSON route
// (client.EncodeJSON/DecodeJSON) closed the value codec's, and internal/wire is gone.
// go-fabric v0.34.0's specjson lookup by ids (go-fabric#674) closed
// bridgeapi's cluster/spec exception. test/cert/dut's is no gap: a test tool's.
var exceptions = map[string]map[string]string{
	"bridgeapi": {
		"store": "the port doorlockdef.AuthStore names store.DoorLockAuth and store.SettingKey in its methods, and node has no aliases for them; the settings of node.Node.Store take a store.Setting",
	},
	"test/cert/dut": {
		"icd/checkin": "the certification suite reads a Check-In's payload, which the launcher encodes again from the counter go-fabric logs",
	},
}

// testOnly are the go-fabric packages a test may import besides.
var testOnly = map[string]bool{
	"fabrictest": true, "clock": true, "clock/clocktest": true,
	// The in-process pairing through a fake ESPHome proxy:
	// the fake proxy, the peripheral it fronts, and the BTP side of the
	// site device that serves it — fabrictest has no BLE device.
	"ble/esphome/esphometest": true, "controller/ble/bletest": true,
	// The border routers a test makes up: production code names the type
	// controller.BorderRouter.
	"thread/brdiscovery": true,
	// The fake border router's REST API, and the DNS-SD socket a test
	// announces it on.
	"thread/otbr/otbrtest": true, "mdns": true,
	// go-fabric's test camera for a host's in-process tests (go-fabric
	// #460): the camera of the controllerapi env.
	"controller/camera/cameratest": true,
	// The OTA image builder: the tests build the images they
	// store and upload; production code reads a header through
	// softwareupdate.UpdateInfoFromImage only.
	"bdx/otaimage": true,
	// The device's attestation chain: a test that writes a revocation set
	// needs the device's certificates, and one that trusts the CSA test PAA
	// needs that certificate; no facade hands out either.
	"secure/attestation": true,
	// The generic server of a definition, which cluster/custom has no servers
	// for: the test device that serves clusters outside the Matter model.
	"cluster/specserver": true,
}

// vendorRoot is the package that lists the vendor cluster definitions; each
// definition is a generated package directly below it.
const vendorRoot = "cluster/custom"

// isVendorDef reports whether the module's package pkg is a generated vendor
// cluster definition. They are ruled as one, not each in layers: they import
// no package of the module, and of go-fabric besides the facade the codec
// their structs encode with (vendorDefImport).
func isVendorDef(pkg string) bool {
	rest, ok := strings.CutPrefix(pkg, vendorRoot+"/")
	return ok && rest != "" && !strings.Contains(rest, "/")
}

// vendorDefImport is what a vendor definition, and the tests of the
// definitions, may import below the facade.
const vendorDefImport = "tlv"

// layers are the module's own import rules: a package may import only the
// module packages its entry lists. Every package of the module has an
// entry (TestImports fails on one without, and on an entry without a
// package), so a new package is ruled when it is added.
var layers = map[string][]string{
	"protocol":          {},
	"protocol/schema":   {},
	vendorRoot:          {}, // and the definitions below it (layerImport)
	"internal/gen":      {vendorRoot},
	"internal/arch":     {},
	"internal/version":  {},
	"internal/sealfile": {},
	"internal/otastore": {},
	"client":            {"protocol"},
	"controllerapi":     {"protocol", "protocol/schema", "internal/sealfile", "internal/otastore", vendorRoot},
	"bridgeapi":         {"protocol", "protocol/schema"},
	"internal/daemon": {
		"protocol", "protocol/schema", "controllerapi", "bridgeapi", "internal/version", "internal/sealfile", "internal/otastore",
		vendorRoot + "/eve",
	}, // the rule for Eve's plug (refresh.go)
	"cmd/fabric-server":  {"internal/daemon"},
	"test/cert/dut":      {"client", "internal/daemon", "protocol/schema"},
	"test/soak":          {},
	"script/certline":    {},
	"script/coverfloor":  {},
	"script/citecheck":   {},
	"script/headercheck": {},
	"script/workflows":   {},
	// The snapshot's writer and its checks.
	"script/customsnapshot": {},
}

// testLayers widen layers for a package's tests. The halves' tests drive
// the daemon's surface through its one test seam, daemon.Mux.
var testLayers = map[string][]string{
	"controllerapi":   {"client", "internal/daemon", vendorRoot + "/heimansound"},
	"protocol/schema": {vendorRoot},
	"bridgeapi":       {"client", "internal/daemon", "controllerapi"},
	"internal/daemon": {"client"},
	// Both halves on the daemon's mux, as bridgeapi's tests.
	"test/soak": {"client", "internal/daemon", "controllerapi", "bridgeapi"},
}

// uiUsers are the packages that may import go-fabric-ui: the daemon,
// which serves its pages; the halves and the wire stay free of it.
var uiUsers = map[string]bool{"internal/daemon": true}

func isDef(rel string) bool {
	return strings.HasPrefix(rel, "cluster/spec/") && !strings.Contains(strings.TrimPrefix(rel, "cluster/spec/"), "/")
}

func TestImports(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if got := goModModule(t, root); got != module {
		t.Fatalf("go.mod names module %q, the guard %q", got, module)
	}
	fset := token.NewFileSet()
	files, judged, judgedLayers, judgedUI := 0, 0, 0, 0
	seen := map[string]bool{}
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
		seen[pkg] = true
		isTest := strings.HasSuffix(path, "_test.go")
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			where := filepath.ToSlash(strings.TrimPrefix(path, root+string(os.PathSeparator)))
			switch {
			case p == goFabricRoot || strings.HasPrefix(p, goFabric):
				judged++
				if !facadeImport(pkg, strings.TrimPrefix(strings.TrimPrefix(p, goFabricRoot), "/"), isTest) {
					t.Errorf("%s imports %s: below go-fabric's facade", where, p)
				}
			case p == goFabricUI || strings.HasPrefix(p, goFabricUI+"/"):
				judgedUI++
				if !uiUsers[pkg] {
					t.Errorf("%s imports %s: only %v may import go-fabric-ui", where, p, keys(uiUsers))
				}
			case p == module || strings.HasPrefix(p, module+"/"):
				judgedLayers++
				dep := strings.TrimPrefix(strings.TrimPrefix(p, module), "/")
				if !layerImport(pkg, dep, isTest) {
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
	// The same for the layers and go-fabric-ui: the daemon imports both.
	if judgedLayers == 0 {
		t.Fatalf("judged no import of %s: the module path is wrong", module)
	}
	if judgedUI == 0 {
		t.Fatalf("judged no import of %s: the module path is wrong", goFabricUI)
	}
	defs := 0
	for pkg := range seen {
		if isVendorDef(pkg) {
			defs++
			continue
		}
		if _, ok := layers[pkg]; !ok {
			t.Errorf("package %s has no entry in layers: rule it", pkg)
		}
	}
	if defs == 0 {
		t.Errorf("no definition below %s: the rule for them judges nothing", vendorRoot)
	}
	for pkg := range layers {
		if !seen[pkg] {
			t.Errorf("layers rule %s, which has no Go file", pkg)
		}
	}
}

// goModModule is the module path go.mod at root declares.
func goModModule(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if m, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(m)
		}
	}
	t.Fatal("go.mod names no module")
	return ""
}

// layerImport follows go-ha2fabric's layerAllows (internal/arch, 59eeca5);
// that repository's facade guard follows this file's. It
// reports whether the module package pkg may import the
// module package dep. A package without an entry in layers may import
// none.
func layerImport(pkg, dep string, isTest bool) bool {
	if dep == pkg && (isVendorDef(pkg) || layers[pkg] != nil) { // an external test package imports its own
		return true
	}
	allowed, ruled := layers[pkg]
	if !ruled { // a vendor definition too: it imports no package of the module
		return false
	}
	if pkg == vendorRoot && isVendorDef(dep) {
		return true
	}
	return slices.Contains(allowed, dep) || slices.Contains(testLayersFor(pkg, isTest), dep)
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// facadeImport reports whether package pkg may import go-fabric's dep.
func facadeImport(pkg, dep string, isTest bool) bool {
	if facade[dep] || isDef(dep) || isTest && testOnly[dep] || (isVendorDef(pkg) || isTest && pkg == vendorRoot) && dep == vendorDefImport {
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
		{"controllerapi", "cluster/wire", false},
		{"controllerapi", "im", false},
		{"controllerapi", "fabrictest", false},
		{"controllerapi", "controller/camera/cameratest", false},
		{"protocol", "transport/udp", false},
		{"client", "secure/setup", true},
		{"controllerapi", "cluster/spec/onoff/internal", false},
		{"bridgeapi", "endpoint", false},
		{"bridgeapi", "bridge", false},
		{"bridgeapi", "im", false},
		// An exception once held for cluster/spec's codec internals,
		// closed by go-fabric v0.34.0 (#674); its types are a facade
		// since v0.36.0, a nested package below it is not.
		{"bridgeapi", "cluster/spec/onoff/internal", false},
		// go-fabric's root package is no facade.
		{"controllerapi", "", false},
		// Test-only: controller has the type's alias.
		{"controllerapi", "thread/brdiscovery", false},
		// Test-only: a border router that is none.
		{"controllerapi", "thread/otbr/otbrtest", false},
		// Test-only: the device's attestation chain.
		{"internal/daemon", "secure/attestation", false},
		// The vendor definitions are this module's: go-fabric has none.
		{"controllerapi", "cluster/custom", false},
		{"controllerapi", "cluster/custom/heimansound", true},
		// Only a generated definition encodes with the codec.
		{"cluster/custom", "tlv", false},
		{"cluster/custom/eve", "im", false},
		{"cluster/custom/eve/internal", "tlv", false},
		{"controllerapi", "cluster/specserver", false},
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
		{"cluster/custom/heimansound", "tlv", false},
		{"cluster/custom", "tlv", true},
		{"controllerapi", "cluster/custom/unittesting", false},
		{"controllerapi", "fabrictest", true},
		{"controllerapi", "controller/camera/cameratest", true},
		{"controllerapi", "thread/otbr/otbrtest", true},
		{"controllerapi", "thread/brdiscovery", true},
		{"internal/daemon", "secure/attestation", true},
		{"bridgeapi", "cluster/spec/powersource", false},
		{"bridgeapi", "device", false},
		{"bridgeapi", "node", false},
		{"bridgeapi", "surface", false},
	} {
		if !facadeImport(c.pkg, c.dep, c.test) {
			t.Errorf("%s may import %s", c.pkg, c.dep)
		}
	}
}

// TestLayersRefuse holds the layer rule itself: what it
// must refuse, it does, and what it must allow, it does.
func TestLayersRefuse(t *testing.T) {
	for _, c := range []struct {
		pkg, dep string
		test     bool
	}{
		{"protocol", "controllerapi", false},
		{"protocol", "protocol/schema", false},
		{"protocol/schema", "protocol", false},
		{"client", "controllerapi", false},
		{"controllerapi", "bridgeapi", false},
		{"controllerapi", "internal/daemon", false},
		{"controllerapi", "client", false},
		{"bridgeapi", "controllerapi", false},
		{"bridgeapi", "internal/daemon", false},
		{"internal/daemon", "client", false},
		{"cmd/fabric-server", "controllerapi", false},
		{"protocol", "internal/daemon", true},
		{"protocol", "cluster/custom", false},
		{"protocol/schema", "cluster/custom", false},
		// A vendor's package comes in through cluster/custom, all or none.
		{"controllerapi", "cluster/custom/heimansound", false},
		{"cluster/custom", "controllerapi", false},
		{"controllerapi", "cluster/custom/eve", false},
		{"cluster/custom/eve", "cluster/custom", false},
		{"cluster/custom/eve", "cluster/custom/heiman", false},
		// A package without an entry is refused everything.
		{"protocol/wire", "protocol", false},
		{"protocol/wire", "controllerapi", false},
	} {
		if layerImport(c.pkg, c.dep, c.test) {
			t.Errorf("%s may not import %s (test %v)", c.pkg, c.dep, c.test)
		}
	}
	for _, c := range []struct {
		pkg, dep string
		test     bool
	}{
		{"client", "protocol", false},
		{"controllerapi", "protocol/schema", false},
		{"controllerapi", "controllerapi", true},
		{"controllerapi", "cluster/custom", false},
		{"controllerapi", "cluster/custom/heimansound", true},
		{"cluster/custom", "cluster/custom/eve", false},
		{"internal/gen", "cluster/custom", false},
		{"protocol/schema", "cluster/custom", true},
		{"controllerapi", "internal/daemon", true},
		{"bridgeapi", "controllerapi", true},
		{"internal/daemon", "bridgeapi", false},
		{"internal/daemon", "client", true},
		{"internal/daemon", "cluster/custom/eve", false},
		{"cmd/fabric-server", "internal/daemon", false},
	} {
		if !layerImport(c.pkg, c.dep, c.test) {
			t.Errorf("%s may import %s (test %v)", c.pkg, c.dep, c.test)
		}
	}
	for _, pkg := range []string{"controllerapi", "bridgeapi", "protocol", "client"} {
		if uiUsers[pkg] {
			t.Errorf("%s may not import go-fabric-ui", pkg)
		}
	}
}

func testLayersFor(pkg string, isTest bool) []string {
	if !isTest {
		return nil
	}
	return testLayers[pkg]
}

// TestProtocolKnowsNoGoFabric: protocol and every package under it
// import no go-fabric or go-fabric-ui package at all (CONCEPT.md E.3).
func TestProtocolKnowsNoGoFabric(t *testing.T) {
	read := 0
	err := filepath.WalkDir(filepath.Join("..", "..", "protocol"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		read++
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == goFabricRoot || strings.HasPrefix(p, goFabricRoot+"/") || strings.HasPrefix(p, goFabricUI) {
				t.Errorf("%s imports %s", filepath.ToSlash(path), p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if read == 0 {
		t.Fatal("read no file of protocol")
	}
}
