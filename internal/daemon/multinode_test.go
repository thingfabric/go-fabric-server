// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

// TestTwoNodes is issues #34's and #42's acceptance on a fabrictest
// site: the default node and a node the pages create in the registry
// (POST /nodes), each with its own bridge half as startBridge binds it
// (bridgeapi.Options.Node, the node's observers), served side by side by
// muxRoutes; the registry node's /bridge/<key> appears with its creation,
// each node is fed through its own route, advertises under its own
// discriminator and is commissioned on its own by the controller half's
// commission_with_code; the pages list both, rename the registry node,
// erase each node in place (#50: its fabric gone, the controller's node
// gone, a new node behind the same route and source) and delete the
// registry node, and its route is gone. The site builds the nodes (a node.New
// of the daemon's own cannot join a site, bridgeapi's harness), through
// the registry's start seam; Run's own nodes are TestRunRegistry's.
func TestTwoNodes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.DiscardHandler)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: log})
	// started records every start, an erase's included.
	type startedNode struct {
		spec nodeSpec
		liveNode
	}
	var halvesMu sync.Mutex
	var halves []startedNode
	start := func(ctx context.Context, s nodeSpec, _ func()) (liveNode, error) {
		br := bridgeapi.New(bridgeapi.Options{Surface: matter16, Version: "test", GoFabricVersion: "v-test", Logger: log, SubscriptionPoll: 50 * time.Millisecond, Node: s.Key})
		dev := site.AddDevice(fabrictest.Topology{Configure: func(cfg *node.Config) {
			cfg.Observers = br.Observers()
			cfg.Commissioning.Discriminator = uint16(s.Discriminator) //nolint:gosec // a 12-bit value
			cfg.BasicInformation.NodeLabel = s.Label
		}})
		if dev.Discriminator() != uint16(s.Discriminator) { //nolint:gosec // a 12-bit value
			return liveNode{}, fmt.Errorf("node %s advertises discriminator %d", s.Key, dev.Discriminator())
		}
		if err := br.Start(ctx, dev.Node()); err != nil {
			return liveNode{}, err
		}
		run := liveNode{node: dev.Node(), srv: br}
		halvesMu.Lock()
		halves = append(halves, startedNode{spec: s, liveNode: run})
		halvesMu.Unlock()
		return run, nil
	}
	started := func() []startedNode {
		halvesMu.Lock()
		defer halvesMu.Unlock()
		return slices.Clone(halves)
	}
	primary := nodeSpec{Key: "default", Listen: "[::1]:0", Label: "fabric-server bridge", Discriminator: 3840, VendorID: 0xFFF1, ProductID: 0x8001, Store: "bridge.db"}
	routes := newBridgeRoutes()
	life := newNodeLifecycle(ctx, start, routes, log)
	def, err := life.startHalf(primary)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	reg, err := openRegistry(registryOptions{dir: dir, limit: 1, primary: primary, life: life})
	if err != nil {
		t.Fatal(err)
	}

	api, err := controllerapi.New(controllerapi.Options{
		MatterVersion: matterVersion,
		Version:       "test", GoFabricVersion: "v-test", Logger: log, StoragePath: t.TempDir(),
		Attestation: attestation.Policy{On: attestation.Accept}, // the site devices' test certificates
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := site.ControllerConfig(fabrictest.ControllerOptions{Logger: log})
	cfg.ManualStart = true // as Run: the observers register before the nodes start
	ctrl, err := controller.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	api.Observe(ctrl.Registry())
	topo := topology.New(ctrl, topology.Config{Clock: cfg.Clock})
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		topo.Close()
		_ = ctrl.Close(cctx)
	})
	if err := api.Start(ctx, ctrl, controllerapi.Services{Topology: topo}); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.Registry().Start(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(muxRoutes(newAPISurface(api, routes), "", "test", nil))
	pagesH, err := webHandler(Config{WebAdmin: true}, life, def, reg, nil, nil, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	pages := httptest.NewServer(pagesH)
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		for _, h := range routes.all() {
			h.Server.Shutdown(sctx)
		}
		api.Shutdown(sctx)
		srv.Close()
		pages.Close()
	})
	base := "ws" + strings.TrimPrefix(srv.URL, "http")
	ws, err := fsclient.Dial(ctx, base+"/ws", fsclient.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	if code := httpStatus(t, srv.URL+"/bridge/second"); code != http.StatusNotFound {
		t.Fatalf("/bridge/second before its creation: %d, want 404", code)
	}

	// The pages create the node: its key a slug of the label, its
	// discriminator allocated; /bridge/second answers from then on.
	token := csrfToken(t, pages.URL)
	var created struct {
		Key     string `json:"key"`
		Label   string `json:"label"`
		Managed bool   `json:"managed"`
	}
	if code := pageWrite(t, http.MethodPost, pages.URL+fabricui.DefaultPrefix+"/nodes", token, `{"label":"Second"}`, &created); code != http.StatusCreated || created.Key != "second" || !created.Managed {
		t.Fatalf("POST /nodes: %d %+v", code, created)
	}
	if code := pageWrite(t, http.MethodPost, pages.URL+fabricui.DefaultPrefix+"/nodes", token, `{"label":"Third"}`, nil); code != http.StatusConflict {
		t.Fatalf("POST /nodes above --node-limit: %d, want 409", code)
	}

	// /bridge is the default node's; /bridge/<key> each node's, so the
	// default's is reachable under both: with /bridge's client connected,
	// /bridge/default is busy (one client at a time per node).
	defClient, err := fsclient.DialBridge(ctx, base+"/bridge", fsclient.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = defClient.Close() })
	if defClient.Info().Node != "default" {
		t.Fatalf("/bridge feeds node %q", defClient.Info().Node)
	}
	if _, err := fsclient.DialBridge(ctx, base+"/bridge", fsclient.Options{Node: "default"}); err == nil || !strings.Contains(err.Error(), "one bridge client at a time") {
		t.Fatalf("/bridge/default beside /bridge's client: %v", err)
	}
	if code := httpStatus(t, srv.URL+"/bridge/nope"); code != http.StatusNotFound {
		t.Fatalf("/bridge/nope: %d, want 404", code)
	}
	keys := []string{"default", "second"}
	clients := map[string]*fsclient.Bridge{"default": defClient}
	b, err := fsclient.DialBridge(ctx, base+"/bridge", fsclient.Options{Node: "second"})
	if err != nil {
		t.Fatalf("/bridge/second: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	if b.Info().Node != "second" {
		t.Fatalf("/bridge/second feeds node %q", b.Info().Node)
	}
	clients["second"] = b

	// Each client declares into its own node and commissions it by its
	// own code; neither commissioning touches the other node.
	ids := map[string]uint64{}
	for i, key := range keys {
		b := clients[key]
		if _, err := b.Declare(ctx, map[string]any{"devices": []any{map[string]any{"key": "light-" + key, "type": "OnOffLight"}}}); err != nil {
			t.Fatalf("declare on %s: %v", key, err)
		}
		// The node's own window, open since its start, is replaced by
		// the page's fresh one (Options.ReplaceOwnWindow, go-fabric-ui
		// 0.17.0; 409 before); the page's window, still running, is not.
		window := pages.URL + fabricui.DefaultPrefix + map[string]string{"default": "/node", "second": "/nodes/second"}[key] + "/pairing/window"
		var fresh struct {
			QRCode string `json:"qr_code"`
		}
		if code := pageWrite(t, http.MethodPost, window, token, `{"duration_seconds":300}`, &fresh); code != http.StatusOK || !strings.HasPrefix(fresh.QRCode, "MT:") {
			t.Fatalf("%s: a window over the node's own: %d %+v", key, code, fresh)
		}
		if code := pageWrite(t, http.MethodPost, window, token, `{"duration_seconds":300}`, nil); code != http.StatusConflict {
			t.Fatalf("%s: a window over the page's own: %d, want 409", key, code)
		}
		// Closing the page's window brings the node's own back on the
		// configured codes (go-fabric reopens it), which /bridge's
		// pairing_codes names; the controller pairs with those.
		if code := pageWrite(t, http.MethodPost, window+"/close", token, "", nil); code != http.StatusNoContent {
			t.Fatalf("%s: closing the page's window: %d, want 204", key, code)
		}
		qr, _, err := b.PairingCodes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		n, err := ws.CommissionWithCode(ctx, qr, true)
		if err != nil {
			t.Fatalf("commission_with_code %s: %v", key, err)
		}
		ids[key] = n.NodeID
		for j, o := range started() {
			fabrics, err := o.node.FabricInfos(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if want := map[bool]int{true: 1, false: 0}[j <= i]; len(fabrics) != want {
				t.Fatalf("after commissioning %s, node %s has %d fabrics, want %d", key, o.spec.Key, len(fabrics), want)
			}
		}
	}
	if ids["default"] == ids["second"] {
		t.Fatalf("both commissionings answered node %d", ids["default"])
	}

	// The pages' selector: both nodes, the default first, each enabled,
	// the registry's managed; a rename shows at once, on the pages and on
	// the running node, and the second's
	// routes serve the second node with its configuration block.
	if code := pageWrite(t, http.MethodPut, pages.URL+fabricui.DefaultPrefix+"/nodes/second/label", token, `{"label":"Kitchen"}`, nil); code != http.StatusNoContent {
		t.Fatalf("PUT /nodes/second/label: %d", code)
	}
	// The running node takes the label as its NodeLabel (Node.SetNodeLabel):
	// a controller reads it without a restart.
	if v, err := ws.ReadAttribute(ctx, ids["second"], "0/40/5"); err != nil || v["0/40/5"] != "Kitchen" {
		t.Fatalf("the second node's NodeLabel after the rename: %v %v", v, err)
	}
	var list struct {
		Nodes []struct {
			Key     string `json:"key"`
			Label   string `json:"label"`
			Kind    string `json:"kind"`
			Enabled bool   `json:"enabled"`
			Managed bool   `json:"managed"`
		} `json:"nodes"`
	}
	getJSON(t, pages.URL+fabricui.DefaultPrefix+"/nodes", &list)
	if len(list.Nodes) != 2 || list.Nodes[0].Key != "default" || list.Nodes[1].Key != "second" || list.Nodes[1].Label != "Kitchen" || list.Nodes[1].Kind != "bridge" ||
		!list.Nodes[0].Enabled || !list.Nodes[1].Enabled || list.Nodes[0].Managed || !list.Nodes[1].Managed {
		t.Fatalf("GET /nodes %+v", list)
	}
	var st struct {
		Enabled        bool   `json:"enabled"`
		ExposureReason string `json:"exposure_reason"`
		NodeRegistry   bool   `json:"node_registry"`
		Config         struct {
			Source        string `json:"source"`
			Label         string `json:"label"`
			Discriminator uint16 `json:"discriminator"`
			Store         string `json:"store"`
		} `json:"config"`
	}
	// config.store is an admin's (go-fabric-ui 0.13.0).
	getJSONWith(t, pages.URL+fabricui.DefaultPrefix+"/nodes/second/status", token, &st)
	if !st.Enabled || st.ExposureReason != exposureReason || st.Config.Source != "registry" || st.Config.Label != "Kitchen" || st.Config.Store != "bridge-second.db" ||
		uint(st.Config.Discriminator) != started()[1].spec.Discriminator {
		t.Fatalf("GET /nodes/second/status %+v", st)
	}
	getJSONWith(t, pages.URL+fabricui.DefaultPrefix+"/node/status", token, &st)
	if !st.NodeRegistry || st.Config.Source != "configuration" || st.Config.Store != "bridge.db" || st.Config.Discriminator != 3840 {
		t.Fatalf("GET /node/status %+v", st)
	}

	// Erase (#50): each node's pages offer it with no warning; a wrong
	// word is refused; the erase removes the node's fabric, the controller
	// loses the node, and the same route serves a new node — its old
	// client got server_shutdown, a new one dials it — under the same key.
	for _, key := range keys {
		status := pages.URL + fabricui.DefaultPrefix + map[string]string{"default": "/node", "second": "/nodes/second"}[key]
		var es struct {
			Erase       bool            `json:"erase"`
			Warnings    json.RawMessage `json:"warnings"`
			FabricCount int             `json:"fabric_count"`
		}
		getJSON(t, status+"/status", &es)
		if !es.Erase || string(es.Warnings) != "[]" || es.FabricCount != 1 {
			t.Fatalf("%s status before the erase: %+v %s", key, es, es.Warnings)
		}
		if code := pageWrite(t, http.MethodPost, status+"/maintenance/erase", token, `{"confirm":"erase"}`, nil); code != http.StatusBadRequest {
			t.Fatalf("%s erase with the wrong word: %d, want 400", key, code)
		}
		before := len(started())
		old := started()[slices.IndexFunc(started(), func(o startedNode) bool { return o.spec.Key == key })]
		if code := pageWrite(t, http.MethodPost, status+"/maintenance/erase", token, `{"confirm":"erase-node"}`, nil); code != http.StatusNoContent {
			t.Fatalf("%s erase: %d, want 204", key, code)
		}
		awaitShutdown(ctx, t, clients[key])
		if len(started()) != before+1 {
			t.Fatalf("%s: the erase started %d nodes", key, len(started())-before)
		}
		fresh := started()[before]
		if fresh.spec.Key != key || fresh.node == old.node || fresh.srv == old.srv {
			t.Fatalf("%s: the erase brought back %s, the same node %v", key, fresh.spec.Key, fresh.node == old.node)
		}
		if fabrics, err := fresh.node.FabricInfos(ctx); err != nil || len(fabrics) != 0 {
			t.Fatalf("%s: the new node has %d fabrics: %v", key, len(fabrics), err)
		}
		getJSON(t, status+"/status", &es)
		if !es.Erase || string(es.Warnings) != "[]" || es.FabricCount != 0 {
			t.Fatalf("%s status after the erase: %+v %s", key, es, es.Warnings)
		}
		// The controller learns of the erase through the Leave event while
		// its subscription is live, and get_nodes drops the node with the
		// registry's Decommissioned hook. The report is best effort (#54):
		// past a bounded wait the test holds what the server guarantees —
		// the controller still holds the node (no Leave arrived, so get_nodes
		// is right to list it), the erased node holds no session and no
		// subscription, and the new one no fabric (above).
		if !awaitNodeGone(ctx, t, ws, ids[key], leaveWindow) {
			if ctrl.Registry().GetByAddress(ctrl.Fabric().AddressOf(datatype.NodeID(ids[key]))) == nil {
				t.Fatalf("%s: the controller dropped node %d, get_nodes still lists it", key, ids[key])
			}
			if n := len(old.node.Sessions().Sessions()); n != 0 {
				t.Fatalf("%s: the erased node holds %d sessions", key, n)
			}
			if n := old.node.Subscriptions().Active(); n != 0 {
				t.Fatalf("%s: the erased node holds %d subscriptions", key, n)
			}
			t.Logf("%s: the controller still holds node %d %s after the erase: the Leave report did not reach it (#54)", key, ids[key], leaveWindow)
		}
		opts := fsclient.Options{}
		if key != "default" {
			opts.Node = key
		}
		nb, err := fsclient.DialBridge(ctx, base+"/bridge", opts)
		if err != nil {
			t.Fatalf("%s: dial after the erase: %v", key, err)
		}
		t.Cleanup(func() { _ = nb.Close() })
		if nb.Info().Node != key {
			t.Fatalf("%s: the new half feeds node %q", key, nb.Info().Node)
		}
		clients[key] = nb
	}

	// Delete: the node leaves every fabric and stops, its client is shut
	// down, /bridge/second is gone and so is its entry.
	if code := pageWrite(t, http.MethodDelete, pages.URL+fabricui.DefaultPrefix+"/nodes/default", token, "", nil); code != http.StatusConflict {
		t.Fatalf("DELETE /nodes/default: %d, want 409", code)
	}
	if code := pageWrite(t, http.MethodDelete, pages.URL+fabricui.DefaultPrefix+"/nodes/second", token, "", nil); code != http.StatusNoContent {
		t.Fatalf("DELETE /nodes/second: %d", code)
	}
	if code := httpStatus(t, srv.URL+"/bridge/second"); code != http.StatusNotFound {
		t.Fatalf("/bridge/second after its deletion: %d, want 404", code)
	}
	awaitShutdown(ctx, t, clients["second"])
	getJSON(t, pages.URL+fabricui.DefaultPrefix+"/nodes", &list)
	if len(list.Nodes) != 1 || len(reg.List()) != 0 {
		t.Fatalf("GET /nodes after the deletion %+v", list)
	}
	// The default node, erased before, runs on: its store answers.
	if fabrics, err := def.live().node.FabricInfos(ctx); err != nil || len(fabrics) != 0 || routes.get("") != def.live().srv {
		t.Fatalf("the default node after the deletion: %d %v", len(fabrics), err)
	}
}

// leaveWindow bounds the wait for the controller to drop an erased node:
// since go-fabric v0.19.2 the fabric-leaving flush sends one report and
// waits at most 500 ms for its answer (thingfabric/go-fabric#473), and a lost report is not
// retried (#54); the drop measured about 20 ms, the rest is margin.
const leaveWindow = 3 * time.Second

// awaitNodeGone waits at most within until the controller's get_nodes no
// longer lists id, and reports whether it does not.
func awaitNodeGone(ctx context.Context, t *testing.T, ws *fsclient.Client, id uint64, within time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		nodes, err := ws.GetNodes(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(nodes, func(n fsclient.Node) bool { return n.NodeID == id }) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			t.Fatalf("get_nodes: %v", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// awaitShutdown waits for b's server_shutdown, past the events before it.
func awaitShutdown(ctx context.Context, t *testing.T, b *fsclient.Bridge) {
	t.Helper()
	for {
		select {
		case ev, ok := <-b.Events():
			if !ok {
				t.Fatal("the client's events ended without server_shutdown")
			}
			if ev.Event == "server_shutdown" {
				return
			}
		case <-ctx.Done():
			t.Fatal("no server_shutdown")
		}
	}
}

// csrfToken is the pages' token-mode admin token (--web-admin).
func csrfToken(t *testing.T, base string) string {
	t.Helper()
	var st struct {
		CSRFToken string `json:"csrf_token"`
	}
	getJSON(t, base+fabricui.DefaultPrefix+"/node/status", &st)
	if st.CSRFToken == "" {
		t.Fatal("no csrf_token in token mode")
	}
	return st.CSRFToken
}

// pageWrite sends a writing request to the pages and decodes a JSON
// answer into v (nil skips it).
func pageWrite(t *testing.T, method, url, token, body string, v any) int {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body)) //nolint:noctx // a test against httptest
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(fabricui.RequestHeader, "1")
	if token != "" {
		req.Header.Set(fabricui.TokenHeader, token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if v != nil {
		if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
			t.Fatalf("%s %s: %v", method, url, err)
		}
	}
	return resp.StatusCode
}

// httpStatus is a GET's status code.
func httpStatus(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url) //nolint:noctx // a test against httptest
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	getJSONWith(t, url, "", v)
}

// getJSONWith is getJSON as the shipped client asks — X-Fabric-UI: 1 —
// with the page's token when one is given (an admin in token mode).
func getJSONWith(t *testing.T, url, token string, v any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, http.NoBody) //nolint:noctx // a test against httptest
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(fabricui.RequestHeader, "1")
	if token != "" {
		req.Header.Set(fabricui.TokenHeader, token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d", url, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
}
