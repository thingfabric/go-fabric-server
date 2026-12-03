// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package daemon

// SR-P2-adpt-82, the lift's question 1 (#91,
// docs/reports/lift-0.32.0.md "Questions" 1) — commissioning with
// the code of the pages' fresh window, opened over a node's own window
// (go-fabric-ui Options.ReplaceOwnWindow), on the default node and on a
// registry node. TestTwoNodes closes the fresh window and pairs on the
// configured codes; this test pairs on the fresh window's code.

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

func freshWindowLogger() *slog.Logger {
	if os.Getenv("FABRIC_SERVER_TEST_LOG") != "" {
		return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	return slog.New(slog.DiscardHandler)
}

// TestFreshWindowCodeOnEachNode: the pages open a fresh window over each
// node's own and the controller half pairs with that window's QR code.
// order is the order the nodes are paired in.
func TestFreshWindowCodeOnEachNode(t *testing.T) {
	// Red until go-fabric renews a cached commissionable instance whose
	// discriminator changed (decision 36): the discover-first case times
	// out. Run it with FABRIC_SERVER_TEST_FRESH_WINDOW=1.
	if os.Getenv("FABRIC_SERVER_TEST_FRESH_WINDOW") == "" {
		t.Skip("SR-P2-adpt-82 waits on the go-fabric issue \"discovery: a cached commissionable instance keeps its old discriminator after the node opens a new window\" (decision 36); FABRIC_SERVER_TEST_FRESH_WINDOW=1 runs it")
	}
	for _, order := range [][]string{{"default", "second"}, {"second", "default"}} {
		t.Run(strings.Join(order, "-"), func(t *testing.T) { freshWindow(t, order, false) })
	}
	// One node, after a discover that saw its own window's record: the
	// controller has met the instance under the configured
	// discriminator before the page replaced the window.
	t.Run("discover-first", func(t *testing.T) { freshWindow(t, []string{"default"}, true) })
}

func freshWindow(t *testing.T, order []string, discoverFirst bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	log := freshWindowLogger()
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: log})
	start := func(ctx context.Context, s nodeSpec) (liveNode, error) {
		br := bridgeapi.New(bridgeapi.Options{Version: "test", GoFabricVersion: "v-test", Logger: log, SubscriptionPoll: 50 * time.Millisecond, Node: s.Key})
		dev := site.AddDevice(fabrictest.Topology{Configure: func(cfg *node.Config) {
			cfg.Observers = br.Observers()
			cfg.Commissioning.Discriminator = uint16(s.Discriminator) //nolint:gosec // a 12-bit value
			cfg.BasicInformation.NodeLabel = s.Label
		}})
		if err := br.Start(ctx, dev.Node()); err != nil {
			return liveNode{}, err
		}
		return liveNode{node: dev.Node(), srv: br}, nil
	}
	primary := nodeSpec{Key: "default", Listen: "[::1]:0", Label: "fabric-server bridge", Discriminator: 3840, VendorID: 0xFFF1, ProductID: 0x8001, Store: "bridge.db"}
	routes := newBridgeRoutes()
	life := newNodeLifecycle(ctx, start, routes, log)
	def, err := life.startHalf(primary)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := openRegistry(registryOptions{dir: t.TempDir(), limit: 1, primary: primary, life: life})
	if err != nil {
		t.Fatal(err)
	}
	api, err := controllerapi.New(controllerapi.Options{
		Version: "test", GoFabricVersion: "v-test", Logger: log, StoragePath: t.TempDir(),
		Attestation: attestation.Accept(),
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := site.ControllerConfig(fabrictest.ControllerOptions{Logger: log})
	cfg.HooksFor = api.Hooks
	var changes topology.Changes
	changes.Install(&cfg)
	ctrl, err := controller.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	topo := topology.New(ctrl, topology.Config{Changes: &changes, Clock: cfg.Clock})
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		topo.Close()
		_ = ctrl.Close(cctx)
	})
	if err := api.Start(ctx, ctrl, controllerapi.Services{Topology: topo}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(muxRoutes(api, routes, "", "test"))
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
	ws, err := fsclient.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", fsclient.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	token := csrfToken(t, pages.URL)
	if code := pageWrite(t, http.MethodPost, pages.URL+fabricui.DefaultPrefix+"/nodes", token, `{"label":"Second"}`, nil); code != http.StatusCreated {
		t.Fatalf("POST /nodes: %d", code)
	}
	base := "ws" + strings.TrimPrefix(srv.URL, "http")
	for _, key := range []string{"default", "second"} {
		b, err := fsclient.DialBridge(ctx, base+"/bridge", fsclient.Options{Node: key})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = b.Close() })
		if _, err := b.Declare(ctx, map[string]any{"devices": []any{map[string]any{"key": "light-" + key, "type": "OnOffLight"}}}); err != nil {
			t.Fatalf("declare on %s: %v", key, err)
		}
	}
	if discoverFirst {
		found, err := ws.Discover(ctx)
		for _, f := range found {
			t.Logf("discover before the window: %v %v", f["instance_name"], f["long_discriminator"])
		}
		t.Logf("discover before the window: %d found, %v", len(found), err)
	}
	for _, key := range order {
		window := pages.URL + fabricui.DefaultPrefix + map[string]string{"default": "/node", "second": "/nodes/second"}[key] + "/pairing/window"
		var fresh struct {
			QRCode string `json:"qr_code"`
		}
		if code := pageWrite(t, http.MethodPost, window, token, `{"duration_seconds":300}`, &fresh); code != http.StatusOK || !strings.HasPrefix(fresh.QRCode, "MT:") {
			t.Fatalf("%s: a window over the node's own: %d %+v", key, code, fresh)
		}
		if discoverFirst && os.Getenv("FABRIC_SERVER_TEST_SECOND_DISCOVER") != "" {
			found, err := ws.Discover(ctx)
			for _, f := range found {
				t.Logf("discover after the window: %v %v", f["instance_name"], f["long_discriminator"])
			}
			t.Logf("discover after the window: %d found, %v", len(found), err)
		}
		cctx, ccancel := context.WithTimeout(ctx, 30*time.Second)
		begin := time.Now()
		_, err := ws.CommissionWithCode(cctx, fresh.QRCode, true)
		ccancel()
		if err != nil {
			t.Errorf("%s: commission_with_code on the page's fresh window (%s) after %v: %v", key, fresh.QRCode, time.Since(begin).Round(time.Millisecond), err)
		}
	}
}
