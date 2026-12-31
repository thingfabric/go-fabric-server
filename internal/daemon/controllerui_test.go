// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0.

package daemon

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric-ui/fabricui/gofabric"
	"thingfabric.dev/go-fabric/bdx/otaimage"
	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/ble"
	"thingfabric.dev/go-fabric/controller/softwareupdate"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

// pagesEnv is the daemon's composition of the controller half and the
// controller pages on a fabrictest site (go-fabric-ui's
// fabricui/gofabric/e2e_test.go is the pattern): one controller, the
// half's hooks with the pages' chained after them, /ws and the pages'
// handler side by side.
type pagesEnv struct {
	t   *testing.T
	ctx context.Context
	// site is where a test adds a device beside dev.
	site *fabrictest.Site
	dev  *fabrictest.Device
	api  *controllerapi.Server
	ws   *fsclient.Client
	// httpURL is the API listener's (Mux: /ws, /health, /metrics).
	httpURL string
	pages   *httptest.Server
	token   string
	events  chan fabricui.ControllerEvent
	// log is the daemon's logger (newLogger over out), lvl its one level
	// source: the half's LogLevel and the pages' Operations. The
	// controller logs to it too, as in Run.
	log *slog.Logger
	lvl *slog.LevelVar
	out *lockedBuffer
	// ota is the OTA push, as Run opens it; nil unless the test's
	// Config names a storage path.
	ota *otaWiring
}

func newPagesEnv(t *testing.T, c Config) *pagesEnv {
	t.Helper()
	return newPagesEnvWith(t, c, nil, nil)
}

// newPagesEnvWith is newPagesEnv with the device's configuration widened
// by configure and the half's BLE central made by central (nil: none), as
// Run hands bleCentral's to controllerOptions; a central gives the device
// its BLE radio (fabrictest.Topology.BLE), which fabrictest.Device.BLE
// requires.
func newPagesEnvWith(t *testing.T, c Config, configure func(*node.Config), central func(*fabrictest.Device) ble.Central) *pagesEnv {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	// The daemon's logger and level source, as Run builds them; the
	// site keeps a silent one, so the ring holds the daemon's records.
	lvl := new(slog.LevelVar)
	out := &lockedBuffer{}
	log, ring := newLogger(out, lvl)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: slog.New(slog.DiscardHandler)})
	plug, err := device.NewOnOffPlugInUnit(ctx, device.Options{Surface: matter16, StableKey: device.StringKey("plug:1"), Name: "Plug"})
	if err != nil {
		t.Fatal(err)
	}
	dev := site.AddDevice(fabrictest.Topology{Bridged: []node.Endpoint{plug}, Configure: configure, BLE: central != nil})
	var bleCentral ble.Central
	if central != nil {
		bleCentral = central(dev)
	}
	api, err := controllerapi.New(controllerapi.Options{
		MatterVersion: matterVersion,
		Version:       "test", GoFabricVersion: "v-test", StoragePath: t.TempDir(), Logger: log, LogLevel: lvl,
		DefaultFabricLabel: c.DefaultFabricLabel,
		BLE:                bleCentral,
	})
	if err != nil {
		t.Fatal(err)
	}
	hooks := gofabric.NewHooks()
	cfg := site.ControllerConfig(fabrictest.ControllerOptions{Logger: log})
	cfg.Label = api.FabricLabel() // as Run opens the fabric: no label push races the first status read
	cfg.ManualStart = true        // as Run: the observers register before the nodes start
	controllerTelemetry(&cfg, c)  // as Run sets them
	if c.Trust != "" {            // else the site's own trust store
		if cfg.Attestation, err = trustStore(ctx, c, log); err != nil {
			t.Fatal(err)
		}
	}
	cfg.KeepOnboardingCodes = c.ControllerKeepOnboardingCodes
	// OTA as Run opens it, where the test names a storage path (the
	// other tests run without one, so their controller has no update
	// manager).
	var ota *otaWiring
	if c.StoragePath != "" {
		ota, err = openOTA(c, nil, log)
		if err != nil {
			t.Fatal(err)
		}
		if ota != nil {
			cfg.OTA = ota.config
		}
	}
	ctrl, err := controller.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	api.Observe(ctrl.Registry())
	topo := topology.New(ctrl, topology.Config{Clock: cfg.Clock})
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		topo.Close()  // as Run closes it
		hooks.Close() // as Run closes them
		_ = ctrl.Close(cctx)
	})
	if err := api.Start(ctx, ctrl, controllerapi.Services{Topology: topo, OTA: ota.services(ctrl)}); err != nil {
		t.Fatal(err)
	}
	ws := httptest.NewServer(Mux(api, nil, ""))
	src := controllerSource(ctrl, topo, api, hooks, ota.imageStore(), c.ControllerKeepOnboardingCodes, nil, log)
	if err := ctrl.Registry().Start(ctx); err != nil { // as Run, once every observer is registered
		t.Fatal(err)
	}
	h, err := webHandler(c, nil, nil, nil, src, operations{ring: ring, started: time.Now()}, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	pages := httptest.NewServer(h)
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		api.Shutdown(sctx)
		ws.Close()
		pages.Close()
	})
	e := &pagesEnv{t: t, ctx: ctx, site: site, dev: dev, api: api, ota: ota, httpURL: ws.URL, pages: pages, events: make(chan fabricui.ControllerEvent, 256), log: log, lvl: lvl, out: out}
	e.ws, err = fsclient.Dial(ctx, "ws"+strings.TrimPrefix(ws.URL, "http")+"/ws", fsclient.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.ws.Close() })
	src.Observe(func(_ context.Context, ev fabricui.ControllerEvent) {
		select {
		case e.events <- ev:
		default:
		}
	})
	var st struct {
		CSRFToken string `json:"csrf_token"`
	}
	e.json(http.MethodGet, "/controller/status", "", http.StatusOK, &st)
	e.token = st.CSRFToken
	return e
}

// call sends one request to the pages with the page's token.
func (e *pagesEnv) call(method, path, body string) (status int, out []byte) {
	e.t.Helper()
	var rd io.Reader = http.NoBody
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(e.ctx, method, e.pages.URL+fabricui.DefaultPrefix+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set(fabricui.RequestHeader, "1")
	if e.token != "" {
		req.Header.Set(fabricui.TokenHeader, e.token)
	}
	resp, err := e.pages.Client().Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, err = io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp.StatusCode, out
}

func (e *pagesEnv) json(method, path, body string, want int, v any) {
	e.t.Helper()
	status, out := e.call(method, path, body)
	if status != want {
		e.t.Fatalf("%s %s: %d, want %d: %s", method, path, status, want, out)
	}
	if v != nil {
		if err := json.Unmarshal(out, v); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, out)
		}
	}
}

// waitPageEvent waits for a controller stream event of the type.
func (e *pagesEnv) waitPageEvent(typ string) fabricui.ControllerEvent {
	e.t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case ev := <-e.events:
			if ev.Type == typ {
				return ev
			}
		case <-deadline:
			e.t.Fatalf("no %s on the controller stream", typ)
		}
	}
}

// TestControllerPages: the daemon's web handler serves the controller
// family over the daemon's controller — status, a node commissioned over
// /ws in the pages' list, and the composed hooks: node_added reaches both
// the /ws client and the pages' stream.
func TestControllerPages(t *testing.T) {
	e := newPagesEnv(t, Config{WebAdmin: true})
	var st struct {
		Enabled      bool   `json:"enabled"`
		Label        string `json:"label"`
		NodeCount    int    `json:"node_count"`
		Capabilities struct {
			BLE          bool `json:"ble"`
			Credentials  bool `json:"credentials"`
			UpdateImages bool `json:"update_images"`
		} `json:"capabilities"`
	}
	e.json(http.MethodGet, "/controller/status", "", http.StatusOK, &st)
	if !st.Enabled || st.Label != "HomeAssistant" || st.NodeCount != 0 || !st.Capabilities.Credentials || st.Capabilities.BLE || st.Capabilities.UpdateImages {
		t.Fatalf("status %+v", st)
	}

	payload, err := e.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	qr := payload.QR
	n, err := e.ws.CommissionWithCode(e.ctx, qr, true)
	if err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	if ev := e.waitPageEvent(fabricui.EventNodeAdded); ev.Node != datatype.NodeID(n.NodeID) {
		t.Fatalf("node_added on the stream names %d, want %d", ev.Node, n.NodeID)
	}
	waitWSEvent(t, e.ws, "node_added")

	var list struct {
		Nodes []struct {
			NodeIDHex string `json:"node_id_hex"`
		} `json:"nodes"`
	}
	e.json(http.MethodGet, "/controller/nodes", "", http.StatusOK, &list)
	want := fmt.Sprintf("%016X", n.NodeID)
	if len(list.Nodes) != 1 || list.Nodes[0].NodeIDHex != want {
		t.Fatalf("nodes %+v, want %s", list.Nodes, want)
	}
	e.json(http.MethodGet, "/controller/nodes/"+want, "", http.StatusOK, nil)

	// The pages' graph is the one get_network_topology answers from
	// (ControllerOptions.Topology): served, with the node as a peer of
	// the controller.
	type graphNode struct {
		Kind      string `json:"kind"`
		NodeIDHex string `json:"node_id_hex"`
	}
	var graph struct {
		Nodes []graphNode `json:"nodes"`
	}
	e.json(http.MethodGet, "/controller/topology?refresh=true", "", http.StatusOK, &graph)
	if !slices.Contains(graph.Nodes, graphNode{Kind: "peer", NodeIDHex: want}) {
		t.Fatalf("topology %+v, want peer %s", graph, want)
	}

	// The pages' label is the half's: stored, read back over /ws.
	e.json(http.MethodPut, "/controller/fabric/label", `{"label":"Pages"}`, http.StatusNoContent, nil)
	var label struct {
		FabricLabel string `json:"fabric_label"`
	}
	if err := e.ws.Call(e.ctx, "get_fabric_label", nil, &label); err != nil || label.FabricLabel != "Pages" {
		t.Fatalf("get_fabric_label %+v, %v", label, err)
	}
	e.json(http.MethodGet, "/controller/status", "", http.StatusOK, &st)
	if st.Label != "Pages" {
		t.Fatalf("status label %q", st.Label)
	}

	// The pages' ping is go-fabric-ui's adapter's (ControllerNode.Ping,
	// the daemon passes nothing), /ws ping_node the half's: both reach
	// the node.
	var ping struct {
		Method    string `json:"method"`
		Reachable bool   `json:"reachable"`
	}
	e.json(http.MethodPost, "/controller/nodes/"+want+"/ping", "", http.StatusOK, &ping)
	if ping.Method != "matter-read" || !ping.Reachable {
		t.Fatalf("pages ping %+v", ping)
	}
	addrs, err := e.ws.PingNode(e.ctx, n.NodeID)
	if err != nil || len(addrs) == 0 {
		t.Fatalf("ping_node %v %v", addrs, err)
	}
	for a, ok := range addrs {
		if !ok {
			t.Fatalf("ping_node: %s unreachable", a)
		}
	}

	// The pages' decommission is remove_node: /ws hears node_removed.
	e.json(http.MethodDelete, "/controller/nodes/"+want, "", http.StatusNoContent, nil)
	waitWSEvent(t, e.ws, "node_removed")
}

// TestControllerPagesUpdateImages: with OTA on, the pages' Updates tab
// reads the daemon's OTA image store (issue #126, go-fabric-ui
// ControllerOptions.Images): capabilities.update_images is true and an
// image stored as /ota-upload stores one is listed; without OTA (every
// other pages test) the capability is false and the list answers 501.
func TestControllerPagesUpdateImages(t *testing.T) {
	off := newPagesEnv(t, Config{WebAdmin: true})
	if status, out := off.call(http.MethodGet, "/controller/updates/images", ""); status != http.StatusNotImplemented {
		t.Fatalf("images without OTA: %d, want 501: %s", status, out)
	}

	e := newPagesEnv(t, Config{WebAdmin: true, StoragePath: t.TempDir(), DCLOffline: true})
	var st struct {
		Capabilities struct {
			UpdateImages bool `json:"update_images"`
		} `json:"capabilities"`
	}
	e.json(http.MethodGet, "/controller/status", "", http.StatusOK, &st)
	if !st.Capabilities.UpdateImages {
		t.Fatal("capabilities.update_images is false with OTA on")
	}
	img, err := otaimage.Create(otaimage.CreateOptions{
		VendorID: 0xFFF1, ProductID: 0x8001, SoftwareVersion: 2, SoftwareVersionString: "v2",
		Payload: bytes.Repeat([]byte{0x5A, 0xA5}, 1024),
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := softwareupdate.UpdateInfoFromImage(bytes.NewReader(img), softwareupdate.LocalImageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := e.ota.images.Store(e.ctx, img, softwareupdate.ModeLocal, &info)
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Images []struct {
			Filename        string `json:"filename"`
			VendorID        int    `json:"vendor_id"`
			SoftwareVersion int64  `json:"software_version"`
		} `json:"images"`
	}
	e.json(http.MethodGet, "/controller/updates/images", "", http.StatusOK, &list)
	if len(list.Images) != 1 || list.Images[0].Filename != stored.Filename || list.Images[0].VendorID != 0xFFF1 || list.Images[0].SoftwareVersion != 2 {
		t.Fatalf("images %+v, want %s", list.Images, stored.Filename)
	}
}

// TestControllerPagesPinnedLabel: --default-fabric-label refuses the
// pages' label change (409), as it makes set_default_fabric_label a no-op.
func TestControllerPagesPinnedLabel(t *testing.T) {
	e := newPagesEnv(t, Config{WebAdmin: true, DefaultFabricLabel: "Pinned"})
	e.json(http.MethodPut, "/controller/fabric/label", `{"label":"Pages"}`, http.StatusConflict, nil)
}

// TestControllerPagesReadOnly: without --web-admin the controller's admin
// routes are refused like the node pages' writes.
func TestControllerPagesReadOnly(t *testing.T) {
	e := newPagesEnv(t, Config{})
	e.json(http.MethodGet, "/controller/status", "", http.StatusOK, nil)
	e.json(http.MethodPut, "/controller/credentials", `{"kind":"wifi","id":"home","ssid":"HomeNet","passphrase":"secret-pass"}`, http.StatusForbidden, nil)
	e.json(http.MethodPut, "/controller/fabric/label", `{"label":"Pages"}`, http.StatusForbidden, nil)
}

// openThreadDemo is the OpenThreadDemo dataset of connectedhomeip's
// examples (examples/lighting-app/telink/README.md:167 at 043d5633) with
// another mesh-local prefix.
const openThreadDemo = "0e080000000000010000000300000f35060004001fffe0020811111111222222220708fd000000000000000510001122334455667788" +
	"99aabbccddeeff030e4f70656e54687265616444656d6f010212340410445f2b5ca6f2a93a55ce570a70efeecb0c0402a0f7f8"

// TestControllerPagesCredentials: one credential list — a Wi-Fi entry set
// over /ws is in the pages' list by name only, a Thread dataset set on the
// pages is in get_all_credentials, and the pages remove what /ws stored.
func TestControllerPagesCredentials(t *testing.T) {
	e := newPagesEnv(t, Config{WebAdmin: true})
	if err := e.ws.Call(e.ctx, "set_wifi_credentials", map[string]any{"id": "home", "ssid": "HomeNet", "credentials": "secret-pass"}, nil); err != nil {
		t.Fatal(err)
	}
	status, out := e.call(http.MethodGet, "/controller/credentials", "")
	if status != http.StatusOK || strings.Contains(string(out), "secret-pass") {
		t.Fatalf("credentials %d %s", status, out)
	}
	var list struct {
		Credentials []struct{ ID, Kind, Name string } `json:"credentials"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Credentials) != 1 || list.Credentials[0] != (struct{ ID, Kind, Name string }{"home", "wifi", "HomeNet"}) {
		t.Fatalf("credentials %+v", list.Credentials)
	}

	e.json(http.MethodPut, "/controller/credentials", `{"kind":"thread","id":"mesh","dataset_hex":"`+openThreadDemo+`"}`, http.StatusOK, nil)
	e.json(http.MethodPut, "/controller/credentials", `{"kind":"thread","id":"bad","dataset_hex":"0e"}`, http.StatusBadRequest, nil)
	e.json(http.MethodPut, "/controller/credentials", `{"kind":"wifi","id":"new","ssid":"Other"}`, http.StatusBadRequest, nil)
	all, err := e.ws.GetAllCredentials(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(all["thread"]); !strings.Contains(got, "id:mesh") || !strings.Contains(got, "networkName:OpenThreadDemo") || strings.Contains(got, "445f2b5c") {
		t.Fatalf("get_all_credentials thread %s", got)
	}
	if got := fmt.Sprint(all["wifi"]); !strings.Contains(got, "id:home") || !strings.Contains(got, "ssid:HomeNet") {
		t.Fatalf("get_all_credentials wifi %s", got)
	}
	e.json(http.MethodGet, "/controller/credentials", "", http.StatusOK, &list)
	if len(list.Credentials) != 2 || list.Credentials[1].Name != "OpenThreadDemo" {
		t.Fatalf("credentials %+v", list.Credentials)
	}
	if ds, ok := (credentialStore{e.api}).Thread(e.ctx, "mesh"); !ok || hex.EncodeToString(ds) != openThreadDemo {
		t.Fatal("the pages' dataset is not the half's")
	}

	// An older dataset of the network is stored with the warning set_thread_dataset
	// answers, and each entry says which one it is.
	var stored struct {
		Warning string `json:"warning"`
	}
	newer := strings.Replace(openThreadDemo, "0e080000000000010000", "0e080000000000040000", 1)
	e.json(http.MethodPut, "/controller/credentials", `{"kind":"thread","id":"now","dataset_hex":"`+newer+`"}`, http.StatusOK, &stored)
	if stored.Warning != "" {
		t.Errorf("the newer dataset warned: %q", stored.Warning)
	}
	e.json(http.MethodPut, "/controller/credentials", `{"kind":"thread","id":"mesh","dataset_hex":"`+openThreadDemo+`"}`, http.StatusOK, &stored)
	if !strings.Contains(stored.Warning, `"now"`) || strings.Contains(stored.Warning, "445f2b5c") {
		t.Errorf("warning %q", stored.Warning)
	}
	type identity struct {
		Channel         int    `json:"channel"`
		PANID           string `json:"pan_id"`
		ExtPANID        string `json:"ext_pan_id"`
		ActiveTimestamp string `json:"active_timestamp"`
		Damaged         bool   `json:"damaged"`
	}
	var identities struct {
		Credentials []struct {
			ID      string    `json:"id"`
			Dataset *identity `json:"dataset"`
		} `json:"credentials"`
	}
	e.json(http.MethodGet, "/controller/credentials", "", http.StatusOK, &identities)
	for _, c := range identities.Credentials {
		want := map[string]*identity{
			"mesh": {Channel: 15, PANID: "1234", ExtPANID: "1111111122222222", ActiveTimestamp: "65536"},
			"now":  {Channel: 15, PANID: "1234", ExtPANID: "1111111122222222", ActiveTimestamp: "262144"},
		}[c.ID]
		if (c.Dataset == nil) != (want == nil) || want != nil && *c.Dataset != *want {
			t.Errorf("%s: dataset %+v, want %+v", c.ID, c.Dataset, want)
		}
	}

	e.json(http.MethodDelete, "/controller/credentials?kind=wifi&id=home", "", http.StatusNoContent, nil)
	e.json(http.MethodDelete, "/controller/credentials?kind=wifi&id=home", "", http.StatusNotFound, nil)
	all, err = e.ws.GetAllCredentials(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(all["wifi"]); strings.Contains(got, "home") {
		t.Fatalf("get_all_credentials wifi after the pages' remove %s", got)
	}
}

// waitWSEvent waits for a /ws event of the name.
func waitWSEvent(t *testing.T, c *fsclient.Client, name string) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case ev := <-c.Events():
			if ev.Event == name {
				return
			}
		case <-deadline:
			t.Fatalf("no %s on /ws", name)
		}
	}
}

// TestControllerTelemetry: --controller-diagnostics-capacity bounds the
// trace the pages' Diagnostics tab reads (GET /controller/events), the
// tab's routes answer through controllerSource, and GET /metrics carries
// go-fabric's controller metric names under fabricserver.controller.
func TestControllerTelemetry(t *testing.T) {
	const capacity = 3
	e := newPagesEnv(t, Config{WebAdmin: true, ControllerDiagnosticsCapacity: capacity})
	var st struct {
		Capabilities struct {
			Diagnostics bool `json:"diagnostics"`
		} `json:"capabilities"`
	}
	e.json(http.MethodGet, "/controller/status", "", http.StatusOK, &st)
	if !st.Capabilities.Diagnostics {
		t.Fatal("capabilities.diagnostics is false")
	}
	payload, err := e.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ws.CommissionWithCode(e.ctx, payload.QR, true); err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	var trace struct {
		Events []json.RawMessage `json:"events"`
	}
	e.json(http.MethodGet, "/controller/events", "", http.StatusOK, &trace)
	if n := len(trace.Events); n < 1 || n > capacity {
		t.Fatalf("%d events in the trace, want 1..%d", n, capacity)
	}
	var diagnostics struct {
		Peers []json.RawMessage `json:"peers"`
	}
	e.json(http.MethodGet, "/controller/diagnostics", "", http.StatusOK, &diagnostics)
	if len(diagnostics.Peers) != 1 {
		t.Fatalf("%d peers in the diagnostics, want 1", len(diagnostics.Peers))
	}

	resp, err := http.Get(e.httpURL + "/metrics") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var vars map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&vars); err != nil {
		t.Fatal(err)
	}
	for _, name := range contract.MetricNames() {
		if _, ok := vars[controllerMetricsPrefix+name]; !ok {
			t.Errorf("GET /metrics has no %s", controllerMetricsPrefix+name)
		}
	}
	for _, name := range []string{
		controller.MetricSessionsOpen, controller.MetricMRPRetransmits, controller.MetricPairFailures,
		controller.MetricCASEUnresponsive, controller.MetricReachabilityProbes, controller.MetricICDCheckInsMissed,
	} {
		if _, ok := vars[controllerMetricsPrefix+name]; !ok {
			t.Errorf("GET /metrics has no %s", controllerMetricsPrefix+name)
		}
	}
	var keys []string
	for k, v := range vars {
		if strings.HasPrefix(k, controllerMetricsPrefix) {
			keys = append(keys, k+"="+string(v))
		}
	}
	sort.Strings(keys)
	t.Logf("GET /metrics: %s", strings.Join(keys, " "))
}

// TestControllerOnboardingInventory: with --controller-keep-onboarding-codes
// and an admin by source address, a device paired by its code is in GET
// /controller/inventory with that code, and the code is in no log line at
// debug; in token mode (--web-admin) the route answers 501; without the
// flag capabilities.onboarding_codes is false.
func TestControllerOnboardingInventory(t *testing.T) {
	e := newPagesEnv(t, Config{ControllerKeepOnboardingCodes: true, WebAdminSource: "127.0.0.1"})
	e.lvl.Set(slog.LevelDebug)
	var st struct {
		Capabilities struct {
			OnboardingCodes bool `json:"onboarding_codes"`
		} `json:"capabilities"`
	}
	e.json(http.MethodGet, "/controller/status", "", http.StatusOK, &st)
	if !st.Capabilities.OnboardingCodes {
		t.Fatal("capabilities.onboarding_codes is false with the flag")
	}
	payload, err := e.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	n, err := e.ws.CommissionWithCode(e.ctx, payload.QR, true)
	if err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	_, out := e.call(http.MethodGet, "/controller/inventory", "")
	if !strings.Contains(string(out), payload.QR) || !strings.Contains(string(out), fmt.Sprintf(`"node_id_hex":"%016X"`, n.NodeID)) {
		t.Fatalf("inventory %s", out)
	}
	logs := e.out.String()
	if !strings.Contains(logs, "level=DEBUG") {
		t.Fatal("nothing was logged at debug: the check saw nothing")
	}
	for _, code := range []string{payload.QR, payload.Manual, strconv.FormatUint(uint64(payload.Passcode), 10)} {
		if strings.Contains(logs, code) {
			t.Errorf("the log holds the code %q", code)
		}
	}

	tok := newPagesEnv(t, Config{ControllerKeepOnboardingCodes: true, WebAdmin: true})
	tok.json(http.MethodGet, "/controller/inventory", "", http.StatusNotImplemented, nil)

	off := newPagesEnv(t, Config{WebAdminSource: "127.0.0.1"})
	off.json(http.MethodGet, "/controller/status", "", http.StatusOK, &st)
	if st.Capabilities.OnboardingCodes {
		t.Fatal("capabilities.onboarding_codes without the flag")
	}
}
