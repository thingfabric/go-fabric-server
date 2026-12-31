// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package controllerapi_test

// Life-cycle flows of the controller half across a restart: a node that
// failed to load (fabrictest.FailNodeLoad, go-fabric v0.31.0) is removed
// through /ws (#75).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/surface"

	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/daemon"
	"thingfabric.dev/go-fabric-server/protocol"
)

// lifeRig is one controller half whose persisted state survives a
// restart: the controller DB and the API's storage directory. Everything
// else of a start is new, as in a new process: each start takes a fresh
// site.ControllerConfig (listener, advertiser, clock group, name resolver),
// so no restart reuses the UDP listener the previous controller closed, as
// go-fabric's own restart test does (controller/manualstart_restart_test.go:60-62
// at v0.36.1).
type lifeRig struct {
	t       *testing.T
	ctx     context.Context
	site    *fabrictest.Site
	dev     *fabrictest.Device
	db      *sql.DB
	storage string
}

func newLifeRig(t *testing.T) *lifeRig {
	t.Helper()
	light, err := device.NewOnOffLight(t.Context(), device.Options{Surface: matter16, StableKey: device.StringKey("light:1"), Name: "light"},
		onoffdef.Declare{Initial: onoffdef.Patch{OnOff: new(false)}})
	if err != nil {
		t.Fatal(err)
	}
	return newLifeRigWith(t, fabrictest.Topology{Bridged: []node.Endpoint{light}})
}

// newLifeRigWith is newLifeRig with the site's one device of top.
func newLifeRigWith(t *testing.T, top fabrictest.Topology) *lifeRig {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	siteLog := watchStall(t)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: siteLog})
	dev := site.AddDevice(top)
	db := site.ControllerConfig(fabrictest.ControllerOptions{Logger: siteLog}).DB
	return &lifeRig{t: t, ctx: ctx, site: site, dev: dev, db: db, storage: t.TempDir()}
}

// lifeRun is one start of the half: the server, its controller and a
// listening client; stop ends them in the daemon's order.
type lifeRun struct {
	api    *controllerapi.Server
	ctrl   *controller.Controller
	client *fsclient.Client
	stop   func()
}

func (r *lifeRig) start() *lifeRun {
	r.t.Helper()
	return r.startWith(nil, nil)
}

// startWith is start with the controller configuration and the services
// edited (nil edits nothing): the OTA push of TestOTAConsentSurvivesRestart.
func (r *lifeRig) startWith(configure func(*controller.Config), serve func(*controller.Controller, *controllerapi.Services)) *lifeRun {
	r.t.Helper()
	api, err := controllerapi.New(controllerapi.Options{MatterVersion: surface.Matter16, Version: "test", GoFabricVersion: "v-test", Logger: logger(), StoragePath: r.storage})
	if err != nil {
		r.t.Fatal(err)
	}
	cfg := r.site.ControllerConfig(fabrictest.ControllerOptions{Logger: logger()})
	cfg.DB = r.db
	cfg.ManualStart = true
	if configure != nil {
		configure(&cfg)
	}
	ctrl, err := controller.New(r.ctx, cfg)
	if err != nil {
		r.t.Fatal(err)
	}
	api.Observe(ctrl.Registry())
	topo := topology.New(ctrl, topology.Config{Clock: cfg.Clock})
	services := controllerapi.Services{Topology: topo}
	if serve != nil {
		serve(ctrl, &services)
	}
	if err := api.Start(r.ctx, ctrl, services); err != nil {
		r.t.Fatal(err)
	}
	if err := ctrl.Registry().Start(r.ctx); err != nil {
		r.t.Fatal(err)
	}
	srv := httptest.NewServer(daemon.Mux(api, nil, ""))
	c, err := fsclient.Dial(r.ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", fsclient.Options{})
	if err != nil {
		r.t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = c.Close()
		sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer scancel()
		api.Shutdown(sctx)
		srv.Close()
		topo.Close()
		_ = ctrl.Close(sctx)
	}
	r.t.Cleanup(stop)
	return &lifeRun{api: api, ctrl: ctrl, client: c, stop: stop}
}

// TestRemoveLoadFailedNode (#75): a node whose
// stored record fails to load is kept by the registry (client.ErrLoadFailed,
// found by its address) and hidden on /ws;
// remove_node of its node id forgets it (Registry.Forget) — a deliberate
// difference from matterjs-server, which answers NodeNotExists — and it
// stays gone after a restart. Before the fix remove_node answered
// NodeNotExists and the node and its rows stayed for good.
func TestRemoveLoadFailedNode(t *testing.T) {
	r := newLifeRig(t)
	first := r.start()
	payload, err := r.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	n, err := first.client.CommissionWithCode(r.ctx, payload.QR, true)
	if err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	addr := first.ctrl.Fabric().AddressOf(datatype.NodeID(n.NodeID))
	local := first.ctrl.Registry().GetByAddress(addr)
	if local == nil {
		t.Fatal("the commissioned node is not in the registry")
	}
	id := local.ID()
	first.stop()

	fabrictest.FailNodeLoad(t, controller.Config{DB: r.db}, id)

	again := r.start()
	failed := again.ctrl.Registry().GetByAddress(addr)
	if failed == nil || !errors.Is(failed.LoadError(), client.ErrLoadFailed) {
		t.Fatalf("the restart did not keep a load-failed node: %v", failed)
	}
	// Hidden on /ws (docs/protocol.md).
	if nodes, err := again.client.GetNodes(r.ctx, false); err != nil || len(nodes) != 0 {
		t.Fatalf("get_nodes %+v %v", nodes, err)
	}
	err = again.client.RemoveNode(r.ctx, n.NodeID)
	var perr *protocol.Error
	if errors.As(err, &perr) && perr.ErrorCode == protocol.NodeNotExists {
		t.Errorf("remove_node of the load-failed node %d answers NodeNotExists: an operator cannot drop it through /ws (#75)", n.NodeID)
	} else if err != nil {
		t.Errorf("remove_node: %v", err)
	}
	if again.ctrl.Registry().GetByAddress(addr) != nil {
		t.Errorf("the load-failed node %s is still in the registry after remove_node", id)
	}
	// No node event: no node_added announced the node, so no node_removed
	// follows its removal.
	quiet := time.After(time.Second)
drain:
	for {
		select {
		case ev := <-again.client.Events():
			if strings.HasPrefix(ev.Event, "node_") {
				t.Errorf("remove_node of the load-failed node sent %s", ev.Event)
			}
		case <-quiet:
			break drain
		}
	}
	if err := again.client.RemoveNode(r.ctx, n.NodeID); !errors.As(err, &perr) || perr.ErrorCode != protocol.NodeNotExists {
		t.Errorf("remove_node again: %v, want NodeNotExists", err)
	}
	again.stop()
	if third := r.start(); third.ctrl.Registry().GetByAddress(addr) != nil {
		t.Errorf("the forgotten node %s is back after a restart", id)
	}
}

// TestUnfilteredReadLeavesTheCache: without the server's own subscription a
// read_attribute with the default fabric_filtered false does not reach the
// controller's image — go-fabric stores nothing from an interaction whose
// fabric filter differs from the cache's
// (controller/client/structure.go:368-370 at v0.32.0, matter.js
// packages/node/src/node/client/ClientStructure.ts:582-591 at effbe2151) — so
// get_node keeps the old value. matterjs-server reads unfiltered by default
// too
// (packages/ws-controller/src/controller/ControllerCommandHandler.ts:1420-1434
// at 8ceddf9a) over the same matter.js rule. It logs.
func TestUnfilteredReadLeavesTheCache(t *testing.T) {
	e := newEnv(t, envOptions{server: controllerapi.Options{DisableAutoSubscription: true}})
	n := e.commission()
	ep := e.lightEndpoint()
	key := fmt.Sprintf("%d/6/0", ep)
	if got, err := e.client.GetNode(e.ctx, n.NodeID); err != nil || got.Attributes[key] != false {
		t.Fatalf("get_node before: %v %v", got.Attributes[key], err)
	}
	if err := e.dev.Act(func(*node.Node) error { return e.light.OnOff().Set(t.Context(), onoffdef.Patch{OnOff: new(true)}) }); err != nil {
		t.Fatal(err)
	}
	v, err := e.client.ReadAttribute(e.ctx, n.NodeID, key)
	if err != nil || v[key] != true {
		t.Fatalf("read_attribute %s: %v %v", key, v, err)
	}
	got, err := e.client.GetNode(e.ctx, n.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Attributes[key] != true {
		cn := e.ctrl.Registry().GetByAddress(e.ctrl.Fabric().AddressOf(datatype.NodeID(n.NodeID)))
		var image string
		for _, x := range cn.Endpoints() {
			if x.Number() == datatype.EndpointNumber(ep) {
				c := x.Cluster(6)
				val, _ := c.Decoded(0)
				ver, has := c.Version()
				image = fmt.Sprintf("image OnOff.onOff=%v, data version %d (known %v)", val, ver, has)
			}
		}
		t.Logf("get_node %s = %v after read_attribute answered true; the controller's %s", key, got.Attributes[key], image)
	}
}

// TestStoredNodeConnectsAfterRestart (go-fabric #729): the half on the
// daemon's start order — ManualStart, the observers, api.Start, then
// Registry().Start (internal/daemon/run.go) — connects a node it stored
// in an earlier run. On go-fabric v0.36.0 Registry().Start started no
// stored node of a ManualStart controller, and 0.13.0 never reconnected
// a commissioned node after a restart.
func TestStoredNodeConnectsAfterRestart(t *testing.T) {
	r := newLifeRig(t)
	first := r.start()
	payload, err := r.dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	n, err := first.client.CommissionWithCode(r.ctx, payload.QR, true)
	if err != nil {
		t.Fatalf("commission_with_code: %v", err)
	}
	addr := first.ctrl.Fabric().AddressOf(datatype.NodeID(n.NodeID))
	first.stop()

	again := r.start()
	if again.ctrl.Registry().GetByAddress(addr) == nil {
		t.Fatal("the stored node is not in the restarted controller's registry")
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		got, err := again.client.GetNode(r.ctx, n.NodeID)
		if err == nil && got.Available {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the stored node %d did not connect within 30s of the restart: available %v, %v", n.NodeID, err == nil && got.Available, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
