// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/controller/dcl/snapshot"
	"thingfabric.dev/go-fabric/node"
	expvarmetrics "thingfabric.dev/go-fabric/node/metrics/expvar"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/protocol"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

func TestParseFlagsAndEnvironment(t *testing.T) {
	t.Setenv("FABRIC_SERVER_TOKEN", "from-env")
	t.Setenv("FABRIC_SERVER_LISTEN", "127.0.0.1:1")
	t.Setenv("FABRIC_SERVER_DISABLE_AUTO_SUBSCRIPTION", "true")
	c, err := ParseFlags([]string{"--listen", "127.0.0.1:5580"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:5580" || c.Token != "from-env" || !c.DisableAutoSubscription || !c.Controller || c.Trust != "production" ||
		c.Bridge || c.BridgePasscode != 0 || c.BridgeDiscriminator != 3840 || c.BridgeWindowWhileUnpaired || c.BridgeResultTimeout.Seconds() != 5 {
		t.Fatalf("%+v", c)
	}
	if c.NodeLimit != defaultNodeLimit {
		t.Fatalf("--node-limit %d", c.NodeLimit)
	}
	if c.ControllerDiagnosticsCapacity != 0 {
		t.Fatalf("--controller-diagnostics-capacity %d, want 0 (go-fabric's default)", c.ControllerDiagnosticsCapacity)
	}
	if c, err := ParseFlags([]string{"--controller-diagnostics-capacity", "1024"}, io.Discard); err != nil || c.ControllerDiagnosticsCapacity != 1024 {
		t.Fatalf("--controller-diagnostics-capacity 1024: %d %v", c.ControllerDiagnosticsCapacity, err)
	}
	// The flags the node registry replaced stop the start with their
	// migration, on the command line and through the environment.
	for _, args := range [][]string{{"--bridge-node", "second,listen=:5541"}, {"--node-default", "second"}} {
		if _, err := ParseFlags(args, io.Discard); err == nil || !strings.Contains(err.Error(), "create further device nodes in the pages") {
			t.Fatalf("%q: %v", args, err)
		}
	}
	if c, err := ParseFlags([]string{"--web-admin", "--web-admin-unauthenticated"}, io.Discard); err != nil || !c.WebAdminUnauthenticated {
		t.Fatalf("--web-admin-unauthenticated: %+v %v", c.WebAdminUnauthenticated, err)
	}
	t.Setenv("FABRIC_SERVER_BRIDGE_NODE", "second,listen=:5541")
	if _, err := ParseFlags(nil, io.Discard); err == nil || !strings.Contains(err.Error(), "FABRIC_SERVER_BRIDGE_NODE: removed: --bridge-node") {
		t.Fatalf("environment: %v", err)
	}
	t.Setenv("FABRIC_SERVER_BRIDGE_NODE", "")
	if _, err := ParseFlags(nil, io.Discard); err == nil {
		t.Fatal("an empty FABRIC_SERVER_BRIDGE_NODE is still the removed flag")
	}
	t.Setenv("FABRIC_SERVER_VENDOR_ID", "x")
	if _, err := ParseFlags(nil, io.Discard); err == nil {
		t.Fatal("a malformed environment value is an error")
	}
}

// TestActionFlagsNotFromEnvironment: --version and
// --health-check are actions, not configuration: FABRIC_SERVER_VERSION
// (a version string, or true) and FABRIC_SERVER_HEALTH_CHECK leave the
// daemon running as configured; on the command line they still act.
func TestActionFlagsNotFromEnvironment(t *testing.T) {
	for _, v := range []string{"0.11.0", "true"} {
		t.Setenv("FABRIC_SERVER_VERSION", v)
		t.Setenv("FABRIC_SERVER_HEALTH_CHECK", "http://127.0.0.1:1/health")
		c, err := ParseFlags([]string{"--listen", "127.0.0.1:0"}, io.Discard)
		if err != nil || c.ShowVersion || c.HealthCheck != "" {
			t.Fatalf("FABRIC_SERVER_VERSION=%s: version %v, health check %q, %v", v, c.ShowVersion, c.HealthCheck, err)
		}
	}
	c, err := ParseFlags([]string{"--version", "--health-check", "http://127.0.0.1:1/health"}, io.Discard)
	if err != nil || !c.ShowVersion || c.HealthCheck == "" {
		t.Fatalf("on the command line: %+v %v", c, err)
	}
}

// loopback is the name of the host's loopback interface.
func loopback(t *testing.T) string {
	t.Helper()
	all, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range all {
		if i.Flags&net.FlagLoopback != 0 {
			return i.Name
		}
	}
	t.Skip("the host has no loopback interface")
	return ""
}

// TestPrimaryInterface: the names of --primary-interface, from the flag or the
// environment, hold the controller; without them it has every interface.
func TestPrimaryInterface(t *testing.T) {
	held := func(args ...string) []string {
		t.Helper()
		c, err := ParseFlags(args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkInterfaces(c); err != nil {
			t.Fatal(err)
		}
		var cfg controller.Config
		if err := controllerFlags(&cfg, c, slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
		return cfg.Interfaces
	}
	if got := held(); got != nil {
		t.Errorf("without the flag: held to %q", got)
	}
	lo := loopback(t)
	if got := held("--primary-interface", " "+lo+" "); !slices.Equal(got, []string{lo}) {
		t.Errorf("the flag: held to %q, want %q", got, lo)
	}
	t.Setenv("FABRIC_SERVER_PRIMARY_INTERFACE", lo)
	if got := held(); !slices.Equal(got, []string{lo}) {
		t.Errorf("the environment: held to %q, want %q", got, lo)
	}
	var cfg controller.Config
	if err := controllerFlags(&cfg, Config{PrimaryInterface: "eth0, eth1"}, nil); err != nil || !slices.Equal(cfg.Interfaces, []string{"eth0", "eth1"}) {
		t.Errorf("two names: held to %q, %v", cfg.Interfaces, err)
	}
	// The controller half alone is held to them.
	if err := checkInterfaces(Config{PrimaryInterface: "no-such-if0"}); err != nil {
		t.Errorf("without the controller half: %v", err)
	}
}

func TestRunRefuses(t *testing.T) {
	ctx := context.Background()
	stubCentral(t, nil, errors.New("bluez: no such adapter"))
	for _, c := range []struct {
		cfg  Config
		want string
	}{
		{Config{Listen: "0.0.0.0:5580", LogLevel: "info", StoragePath: t.TempDir()}, "needs --token"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "loud", StoragePath: t.TempDir()}, "--log-level"},
		{Config{Listen: "127.0.0.1:0", Token: "token-of-the-test", LogLevel: "info", Bridge: true, StoragePath: t.TempDir()}, "bridge node: "},
		{Config{Listen: "127.0.0.1:0", Token: "token-of-the-test", LogLevel: "info", Bridge: true, BridgeVendorID: 70000, StoragePath: t.TempDir()}, "wider than its field"},
		{Config{Listen: "127.0.0.1:0", Token: "token-of-the-test", LogLevel: "info", Bridge: true, BridgeExtensions: "BD-nope", StoragePath: t.TempDir()}, `--bridge-extensions: "BD-nope" is no extension go-fabric declares; known: `},
		{Config{Listen: "127.0.0.1:0", Token: "token-of-the-test", LogLevel: "info", Bridge: true, BridgeSpecLevel: "1.5", StoragePath: t.TempDir()}, "--bridge-spec-level: "},
		{Config{Listen: "127.0.0.1:0", Token: "token-of-the-test", LogLevel: "info", Bridge: true, BridgeMDNSInterfaces: "eth0,", StoragePath: t.TempDir()}, "MDNSResponder.Interfaces[1] is empty"},
		{Config{Listen: "127.0.0.1:0", Token: "token-of-the-test", LogLevel: "info", Bridge: true, BridgeMDNSInterfaces: "eth0,eth0", StoragePath: t.TempDir()}, `MDNSResponder.Interfaces names "eth0" twice`},
		{Config{Listen: "127.0.0.1:0", Token: "token-of-the-test", LogLevel: "info", Bridge: true, BridgeProfile: "nope", StoragePath: t.TempDir()}, "--bridge-profile: "},
		{Config{Listen: "127.0.0.1:0", Token: "token-of-the-test", LogLevel: "info", Bridge: true, NodeLimit: -1, StoragePath: t.TempDir()}, "--node-limit -1 is negative"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Controller: true, Trust: "production", ControllerDiagnosticsCapacity: -1, StoragePath: t.TempDir()}, "--controller-diagnostics-capacity -1 is negative"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Controller: true, Trust: "production", PrimaryInterface: "no-such-if0", StoragePath: t.TempDir()}, `--primary-interface (FABRIC_SERVER_PRIMARY_INTERFACE) "no-such-if0": the host has no interface "no-such-if0"`},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Controller: true, Trust: "production", PrimaryInterface: loopback(t) + ",", StoragePath: t.TempDir()}, `--primary-interface (FABRIC_SERVER_PRIMARY_INTERFACE)`},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Controller: true, Trust: "production", PrimaryInterface: loopback(t) + ", " + loopback(t), StoragePath: t.TempDir()}, `stands twice`},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Controller: true, Trust: "none", StoragePath: t.TempDir()}, "--trust"},
		// --trust is checked with the test DCL and without --controller.
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Controller: true, Trust: "bogus", EnableTestNetDCL: true, StoragePath: t.TempDir()}, `--trust "bogus"`},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Trust: "bogus", StoragePath: t.TempDir()}, `--trust "bogus"`},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", VendorID: 70000, StoragePath: t.TempDir()}, "--vendor-id"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", ThreadRESTProbePort: 65536, StoragePath: t.TempDir()}, "--thread-rest-probe-port (FABRIC_SERVER_THREAD_REST_PROBE_PORT) 65536"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", CustomClusterPollInterval: 30, StoragePath: t.TempDir()}, "--custom-cluster-poll-interval (FABRIC_SERVER_CUSTOM_CLUSTER_POLL_INTERVAL) 30, want 60 to 86400 seconds, or 0"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", TimeZone: "Berlin", StoragePath: t.TempDir()}, `--time-zone (FABRIC_SERVER_TIME_ZONE) "Berlin"`},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", RegulatoryLocation: "Indoor", StoragePath: t.TempDir()}, `--regulatory-location (FABRIC_SERVER_REGULATORY_LOCATION) "Indoor", want indoor, outdoor or indoor-outdoor`},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", CountryCode: "de", StoragePath: t.TempDir()}, `--country-code (FABRIC_SERVER_COUNTRY_CODE) "de", want two letters A-Z`},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", CountryCode: "DEU", StoragePath: t.TempDir()}, `--country-code`},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", CountryCode: "Ü", StoragePath: t.TempDir()}, `--country-code`},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Controller: true, Trust: "production", MaxConnections: -1, StoragePath: t.TempDir()}, "--max-connections -1 is negative"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Controller: true, Trust: "production", BluetoothAdapter: "0", StoragePath: t.TempDir()}, "--bluetooth-adapter 0: bluez: no such adapter"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", Web: "127.0.0.1:0", WebAdminSource: "nope", StoragePath: t.TempDir()}, "--web-admin-source"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", SealKeyPreviousFile: "old.key", StoragePath: t.TempDir()}, "--seal-key-previous-file needs --seal-key-file"},
		{Config{Listen: "127.0.0.1:0", LogLevel: "info", SealKeyFile: filepath.Join(t.TempDir(), "none", "seal.key"), StoragePath: t.TempDir()}, "--seal-key-file: "},
	} {
		err := Run(ctx, c.cfg, io.Discard)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%+v: %v", c.cfg, err)
		}
	}
	var out bytes.Buffer
	if err := Run(ctx, Config{ShowVersion: true}, &out); err != nil || !strings.Contains(out.String(), "go-fabric-server") {
		t.Fatalf("%q %v", out.String(), err)
	}
}

// TestRegulatorySettings: the flags and their variables reach the server's
// options; without them the server's own defaults apply.
func TestRegulatorySettings(t *testing.T) {
	options := func(args ...string) controllerapi.Options {
		t.Helper()
		c, err := ParseFlags(args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkRegulatory(c); err != nil {
			t.Fatal(err)
		}
		return controllerOptions(c, slog.New(slog.DiscardHandler), new(slog.LevelVar), nil, nil, nil)
	}
	for value, want := range map[string]controller.RegulatoryLocation{"indoor": node.RegulatoryIndoor, "outdoor": node.RegulatoryOutdoor, "indoor-outdoor": node.RegulatoryIndoorOutdoor} {
		if o := options("--regulatory-location", value, "--country-code", "DE"); o.RegulatoryLocation == nil || *o.RegulatoryLocation != want || o.RegulatoryCountryCode != "DE" {
			t.Errorf("%s DE: %v %q", value, o.RegulatoryLocation, o.RegulatoryCountryCode)
		}
	}
	if o := options(); o.RegulatoryLocation == nil || *o.RegulatoryLocation != controllerapi.DefaultRegulatoryLocation || o.RegulatoryCountryCode != controllerapi.DefaultCountryCode {
		t.Errorf("without the flags: %v %q", o.RegulatoryLocation, o.RegulatoryCountryCode)
	}
	t.Setenv("FABRIC_SERVER_REGULATORY_LOCATION", "outdoor")
	t.Setenv("FABRIC_SERVER_COUNTRY_CODE", "NL")
	if o := options(); o.RegulatoryLocation == nil || *o.RegulatoryLocation != node.RegulatoryOutdoor || o.RegulatoryCountryCode != "NL" {
		t.Errorf("from the environment: %v %q", o.RegulatoryLocation, o.RegulatoryCountryCode)
	}
}

func TestMuxRoutes(t *testing.T) {
	srv := httptest.NewServer(muxRoutes(nil, newBridgeRoutes(), "", "v-test", nil))
	defer srv.Close()
	get := func(path string) (int, http.Header, []byte) {
		t.Helper()
		resp, err := http.Get(srv.URL + path) //nolint:noctx // a test
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, b
	}
	code, _, body := get("/health")
	if code != http.StatusServiceUnavailable || !strings.Contains(string(body), `"version":"v-test"`) {
		t.Fatalf("health without a controller: %d %s", code, body)
	}
	_, header, body := get("/schema")
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil || header.Get("X-Go-Fabric-Version") != schema.GoFabricVersion || doc["$schema"] == nil {
		t.Fatalf("schema: %v %v", header, err)
	}
	_, _, body = get("/schema/declaration")
	if err := json.Unmarshal(body, &doc); err != nil || doc["title"] != "go-fabric-server bridge declaration" {
		t.Fatalf("declaration schema: %v %v", doc["title"], err)
	}
	// GET /metrics: the daemon's variables and memstats only — never
	// cmdline, which holds the flags (--token, --bridge-passcode).
	expvarmetrics.New(metricsPrefix).Gauge(t.Context(), protocol.MetricConnections, 0)
	code, header, body = get("/metrics")
	var metrics map[string]json.RawMessage
	if code != http.StatusOK || header.Get("Content-Type") != "application/json; charset=utf-8" || json.Unmarshal(body, &metrics) != nil {
		t.Fatalf("metrics %d %v %s", code, header, body)
	}
	if metrics["memstats"] == nil || metrics["fabricserver.ws.connections"] == nil {
		t.Fatalf("metrics lack memstats or fabricserver.ws.connections: %s", body)
	}
	for key := range metrics {
		if key != "memstats" && !strings.HasPrefix(key, "fabricserver.") {
			t.Errorf("metrics publish %q", key)
		}
	}
	if metrics["cmdline"] != nil {
		t.Error("metrics publish cmdline")
	}
	if err := Run(context.Background(), Config{HealthCheck: srv.URL + "/health"}, io.Discard); err == nil {
		t.Fatal("an unhealthy server fails the probe")
	}
	if err := Run(context.Background(), Config{HealthCheck: srv.URL + "/metrics"}, io.Discard); err != nil {
		t.Fatalf("a 200 passes the probe: %v", err)
	}
	guarded := httptest.NewServer(muxRoutes(nil, newBridgeRoutes(), "t", "v-test", nil))
	defer guarded.Close()
	r, err := http.Get(guarded.URL + "/health") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the token guards every route: %d", r.StatusCode)
	}
}

// TestRunRegistry runs the daemon with the bridge half only, on loopback
// and a Unix socket, twice on one storage path: a client declares a
// device into the default node and reads the pairing codes; the pages
// create a registry node, whose /bridge/<key> a client dials with
// client.Options.Node; the restart keeps it; the pages delete it, and its
// route, store and entry are gone. The daemon stops with its context.
func TestRunRegistry(t *testing.T) {
	if runtime.GOOS != "linux" {
		// The bridge node opens real sockets and mDNS; the CI legs on
		// macOS and Windows run the half in process (bridgeapi's tests).
		t.Skip("the daemon's bridge node on the host network: linux only")
	}
	dir := t.TempDir()
	// A short socket path: sun_path holds about 100 bytes.
	sockDir, err := os.MkdirTemp("", "fsb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "fs.sock")
	web := freeTCP(t)
	pages := "http://" + web + "/api/v1"
	cfg := Config{
		Listen: "unix:" + sock, LogLevel: "info", StoragePath: dir, Bridge: true,
		BridgeListen: "[::1]:0", BridgePasscode: 20202021, BridgeDiscriminator: 3840,
		BridgeVendorID: 0xFFF1, BridgeProductID: 0x8001, BridgeLabel: "test", BridgeResultTimeout: time.Second, BridgeWindowWhileUnpaired: true,
		NodeLimit: defaultNodeLimit, Web: web, WebAdminSource: "127.0.0.1", WebAdminUnauthenticated: true,
	}
	run := func() (*fsclient.Bridge, func()) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- Run(ctx, cfg, io.Discard) }()
		var b *fsclient.Bridge
		for i := 0; ; i++ {
			var err error
			dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
			b, err = fsclient.DialBridge(dctx, "unix:"+sock, fsclient.Options{})
			dcancel()
			if err == nil {
				break
			}
			if i > 100 {
				cancel()
				t.Fatalf("dial: %v (run: %v)", err, <-done)
			}
			time.Sleep(50 * time.Millisecond)
		}
		return b, func() {
			cancel()
			select {
			case ev := <-b.Events():
				if ev.Event != "server_shutdown" {
					t.Fatalf("event %s", ev.Event)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no server_shutdown")
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
	}
	rctx, rcancel := context.WithTimeout(context.Background(), time.Minute)
	defer rcancel()

	b, stop := run()
	if _, err := b.Declare(rctx, map[string]any{"devices": []any{map[string]any{"key": "l", "type": "OnOffLight"}}}); err != nil {
		t.Fatal(err)
	}
	qr, manual, err := b.PairingCodes(rctx)
	if err != nil || !strings.HasPrefix(qr, "MT:") || manual == "" {
		t.Fatalf("pairing codes %q %q %v", qr, manual, err)
	}
	if _, err := fsclient.DialBridge(rctx, "unix:"+sock, fsclient.Options{Node: "second"}); err == nil {
		t.Fatal("/bridge/second before its creation")
	}
	var created struct {
		Key string `json:"key"`
	}
	if code := pageWrite(t, http.MethodPost, pages+"/nodes", "", `{"label":"Second"}`, &created); code != http.StatusCreated || created.Key != "second" {
		t.Fatalf("POST /nodes: %d %+v", code, created)
	}
	second, err := fsclient.DialBridge(rctx, "unix:"+sock, fsclient.Options{Node: "second"})
	if err != nil {
		t.Fatal(err)
	}
	qr2, _, err := second.PairingCodes(rctx)
	if err != nil || second.Info().Node != "second" || qr2 == qr {
		t.Fatalf("second node %q %q %v", second.Info().Node, qr2, err)
	}
	_ = second.Close()
	if _, err := os.Stat(filepath.Join(dir, "bridge-second.db")); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, registryFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%s: %v %v", registryFile, fi, err)
	}
	stop()

	// The restart keeps the registry node: the same key, the same
	// pairing code.
	b, stop = run()
	defer func() { _ = b.Close() }()
	second, err = fsclient.DialBridge(rctx, "unix:"+sock, fsclient.Options{Node: "second"})
	if err != nil {
		t.Fatalf("after the restart: %v", err)
	}
	if again, _, err := second.PairingCodes(rctx); err != nil || again != qr2 {
		t.Fatalf("after the restart the second node's code %q, want %q (%v)", again, qr2, err)
	}
	var list struct {
		Nodes []struct {
			Key string `json:"key"`
		} `json:"nodes"`
	}
	getJSON(t, pages+"/nodes", &list)
	if len(list.Nodes) != 2 || list.Nodes[1].Key != "second" {
		t.Fatalf("GET /nodes after the restart %+v", list)
	}

	// Delete: the client is shut down, the route, the store and the
	// entry are gone.
	if code := pageWrite(t, http.MethodDelete, pages+"/nodes/second", "", "", nil); code != http.StatusNoContent {
		t.Fatalf("DELETE /nodes/second: %d", code)
	}
	awaitShutdown(rctx, t, second)
	_ = second.Close()
	if _, err := fsclient.DialBridge(rctx, "unix:"+sock, fsclient.Options{Node: "second"}); err == nil {
		t.Fatal("/bridge/second after its deletion")
	}
	if _, err := os.Stat(filepath.Join(dir, "bridge-second.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the deleted node's store: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, registryFile)); err != nil || strings.Contains(string(raw), "second") {
		t.Fatalf("%s after the deletion: %s %v", registryFile, raw, err)
	}
	stop()

	// A registry file the daemon cannot read stops the start, naming it.
	if err := os.WriteFile(filepath.Join(dir, registryFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Run(rctx, cfg, io.Discard); err == nil || !strings.Contains(err.Error(), "node registry") {
		t.Fatalf("a malformed %s: %v", registryFile, err)
	}
}

// freeTCP is a loopback address no listener holds now.
func freeTCP(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// TestRunReportsTheBoundAddress: with port 0 in --listen, Config.Ready
// gets the bound address, the API answers there, and
// fabricserver.listening names the same address.
func TestRunReportsTheBoundAddress(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the daemon's controller half needs mDNS: not on windows")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var log syncBuffer
	ready := make(chan net.Addr, 2)
	done := make(chan error, 1)
	cfg := Config{Listen: "127.0.0.1:0", LogLevel: "info", StoragePath: t.TempDir(), Controller: true, Trust: "production", Ready: func(a net.Addr) { ready <- a }}
	go func() { done <- Run(ctx, cfg, &log) }()
	var bound net.Addr
	select {
	case bound = <-ready:
	case err := <-done:
		t.Fatalf("Run returned before it was ready: %v\n%s", err, log.String())
	}
	if a, ok := bound.(*net.TCPAddr); !ok || a.Port == 0 {
		t.Fatalf("bound address %v, want a TCP address with its port", bound)
	}
	if err := probe(ctx, "http://"+bound.String()+"/health", ""); err != nil {
		t.Fatalf("the API at the bound address: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if want := "msg=fabricserver.listening listen=" + bound.String(); !strings.Contains(log.String(), want) {
		t.Fatalf("no %q in\n%s", want, log.String())
	}
	if len(ready) != 0 {
		t.Fatal("Ready was called more than once")
	}
	// A start that fails calls it never.
	cfg.LogLevel = "loud"
	if err := Run(context.Background(), cfg, io.Discard); err == nil || len(ready) != 0 {
		t.Fatalf("a refused start: err %v, Ready calls %d", err, len(ready))
	}
}

// TestRunChecksBeforeTheController pins the order of the start checks:
// a device node's configuration, --node-limit and a
// malformed nodes.json refuse the start before the controller's database
// is created.
func TestRunChecksBeforeTheController(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	badRegistry := t.TempDir()
	if err := os.WriteFile(filepath.Join(badRegistry, registryFile), []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		cfg  Config
		want string
	}{
		{Config{BridgeExtensions: "NOPE-typo", StoragePath: t.TempDir()}, "--bridge-extensions"},
		{Config{BridgeProfile: "nope", StoragePath: t.TempDir()}, "--bridge-profile"},
		{Config{BridgeSpecLevel: "1.5", StoragePath: t.TempDir()}, "--bridge-spec-level"},
		{Config{NodeLimit: -1, StoragePath: t.TempDir()}, "--node-limit -1 is negative"},
		{Config{BridgeMDNSInterfaces: "eth0,", StoragePath: t.TempDir()}, "MDNSResponder.Interfaces[1] is empty"},
		{Config{StoragePath: badRegistry}, registryFile},
		{Config{RevocationSetsDir: filepath.Join(badRegistry, "none"), StoragePath: t.TempDir()}, "--revocation-sets-dir: "},
	} {
		cfg := c.cfg
		cfg.Listen, cfg.Token, cfg.LogLevel, cfg.Trust = "127.0.0.1:0", "token-of-the-test", "info", "production"
		cfg.Controller, cfg.Bridge = true, true
		cfg.BridgePasscode, cfg.BridgeDiscriminator, cfg.BridgeVendorID, cfg.BridgeProductID = 20202021, 3840, 0xFFF1, 0x8001
		err := Run(ctx, cfg, io.Discard)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%+v: %v, want %q", c.cfg, err, c.want)
		}
		if _, err := os.Stat(filepath.Join(cfg.StoragePath, "fabric-server.db")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%+v: the controller's database was created before the refusal: %v", c.cfg, err)
		}
	}
}

// TestTrustStoreMalformedSnapshot pins trust on a snapshot that does not
// load: refused in both modes, not a partial store.
func TestTrustStoreMalformedSnapshot(t *testing.T) {
	saved := buildTrust
	t.Cleanup(func() { buildTrust = saved })
	// controller.Trust returns the entries loaded so far beside the error.
	buildTrust = func(mode attestation.TrustMode, o controller.TrustOptions) (*controller.TrustStore, error) {
		s, _ := saved(mode, o)
		return s, fmt.Errorf("controller: %w", snapshot.ErrMalformed)
	}
	for _, trust := range []string{"development", "production"} {
		if store, err := trustStore(t.Context(), Config{Trust: trust}, slog.New(slog.DiscardHandler)); err == nil || store != nil || !errors.Is(err, snapshot.ErrMalformed) {
			t.Fatalf("%s on a malformed snapshot: %v %v", trust, store, err)
		}
	}
}

func TestTrustStore(t *testing.T) {
	for _, c := range []Config{{Trust: "production"}, {Trust: "development"}, {Trust: "production", EnableTestNetDCL: true}} {
		store, err := trustStore(t.Context(), c, slog.New(slog.DiscardHandler))
		if err != nil || store == nil {
			t.Fatalf("%+v: %v", c, err)
		}
		if want := c.Trust == "development" || c.EnableTestNetDCL; store.AcceptsTestCertificates() != want {
			t.Fatalf("%+v: accepts test certificates %v", c, !want)
		}
	}
}

// TestWebAdmin: the node pages' admin rule — read-only by default, the
// page's token mode with --web-admin, the Ingress proxy's address with
// --web-admin-source.
func TestWebAdmin(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/node/window", http.NoBody)
	r.RemoteAddr = "172.30.32.2:41000"
	other := httptest.NewRequest(http.MethodPost, "/api/v1/node/window", http.NoBody)
	other.RemoteAddr = "192.168.1.9:41000"
	ro, err := webAdmin(Config{})
	if err != nil || ro == nil || ro(r) {
		t.Fatalf("read-only: %v", err)
	}
	tok, err := webAdmin(Config{WebAdmin: true})
	if err != nil || tok != nil {
		t.Fatalf("token mode is a nil Admin: %v", err)
	}
	src, err := webAdmin(Config{WebAdminSource: "172.30.32.2"})
	if err != nil || !src(r) || src(other) {
		t.Fatalf("source check: %v", err)
	}
	// The pages answer without a node: the family disabled.
	h, err := webHandler(Config{}, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v1/node/status", http.NoBody))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/", http.NoBody))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<") {
		t.Fatalf("shell %d", rec.Code)
	}
	// Behind the Ingress only the proxy is answered.
	ing, err := webHandler(Config{WebAdminSource: "172.30.32.2"}, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]int{"172.30.32.2:1234": http.StatusOK, "192.168.1.9:1234": http.StatusForbidden} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v1/node/status", http.NoBody)
		req.RemoteAddr = addr
		rec = httptest.NewRecorder()
		ing.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: %d, want %d", addr, rec.Code, want)
		}
	}
}

// TestRunLeavesTheNextSocket pins the end of a run on a Unix socket:
// the listener's close unlinks its own socket file, and
// nothing removes the path after it, so the socket of an instance that
// bound the path in between survives.
func TestRunLeavesTheNextSocket(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "s.sock")
	ctx, cancel := context.WithCancel(context.Background())
	var next net.Listener
	saved := afterAPIShutdown
	t.Cleanup(func() {
		afterAPIShutdown = saved
		if next != nil {
			_ = next.Close()
		}
	})
	afterAPIShutdown = func() {
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Errorf("the next instance's bind: %v", err)
			return
		}
		next = ln
	}
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{Listen: "unix:" + sock, LogLevel: "info", StoragePath: filepath.Join(dir, "store")}, io.Discard)
	}()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if c, err := net.Dial("unix", sock); err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the daemon did not listen")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if next == nil {
		t.Fatal("no next instance bound")
	}
	if _, err := os.Lstat(sock); err != nil {
		t.Fatalf("the next instance's socket was removed: %v", err)
	}
}

// TestRunServeFailureShutsDown: an API listener that
// fails ends the daemon through the same shutdown as a signal — the
// halves' clients get server_shutdown — and Run returns the error after
// it. Before, Run returned at once, under live connections.
func TestRunServeFailureShutsDown(t *testing.T) {
	if runtime.GOOS == "windows" {
		// The controller half opens go-fabric's mDNS discovery, which does
		// not join multicast groups on windows (not implemented there).
		t.Skip("the daemon's controller half needs mDNS: not on windows")
	}
	dir := t.TempDir()
	sock := filepath.Join(dir, "s.sock")
	failed := errors.New("accept: the listener failed")
	fail := make(chan struct{})
	saved := serveAPI
	t.Cleanup(func() { serveAPI = saved })
	serveAPI = func(srv *http.Server, ln net.Listener) error {
		go func() { _ = srv.Serve(ln) }()
		<-fail
		return failed
	}
	done := make(chan error, 1)
	go func() {
		done <- Run(context.Background(), Config{Listen: "unix:" + sock, LogLevel: "info", StoragePath: filepath.Join(dir, "store"), Controller: true, Trust: "production"}, io.Discard)
	}()
	var c *fsclient.Client
	deadline := time.Now().Add(20 * time.Second)
	for {
		dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
		var err error
		c, err = fsclient.Dial(dctx, "unix:"+sock, fsclient.Options{})
		dcancel()
		if err == nil {
			break
		}
		select {
		case rerr := <-done:
			t.Fatalf("Run returned before the listener failed: %v", rerr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("dial: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer c.Close()
	close(fail)
	got := false
	timeout := time.After(10 * time.Second)
	for !got {
		select {
		case ev, ok := <-c.Events():
			if !ok {
				t.Fatal("the client's events ended without server_shutdown")
			}
			got = ev.Event == "server_shutdown"
		case <-timeout:
			t.Fatal("no server_shutdown after the listener failed")
		}
	}
	select {
	case err := <-done:
		if !errors.Is(err, failed) {
			t.Fatalf("Run: %v, want the listener's error", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not return after the listener failed")
	}
}
