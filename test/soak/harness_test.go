// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package soak

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/daemon"
)

// env is both halves of the daemon in this process, on a simulated network:
// the bridge half drives the site's device, the controller half the site's
// controller. Both keep their state in SQLite files.
//
// Nothing here may grow by itself: the logs are discarded, a client lives only
// as long as the cycle that dialled it, and its events are read.
type env struct {
	t    *testing.T
	ctx  context.Context
	node *node.Node // the bridge's
	base string
	dbs  []*sql.DB
}

func newEnv(t *testing.T, opts controllerapi.Options) *env {
	t.Helper()
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)
	e := &env{t: t, ctx: ctx}

	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: log, StoreOnDisk: true})
	policies := surface.Policies{Version: surface.Matter16}
	br := bridgeapi.New(bridgeapi.Options{Version: "soak", GoFabricVersion: "soak", Logger: log, Surface: policies})
	dev := site.AddDevice(fabrictest.Topology{Configure: func(cfg *node.Config) {
		cfg.Observers, cfg.Surface = br.Observers(), policies
		store, ok := cfg.Store.(node.StoreDB)
		if !ok {
			t.Fatalf("the device's store is a %T, not a database", cfg.Store)
		}
		e.dbs = append(e.dbs, store.DB)
	}})
	e.node = dev.Node()
	if err := br.Start(ctx, e.node); err != nil {
		t.Fatal(err)
	}

	opts.MatterVersion, opts.Version, opts.GoFabricVersion = surface.Matter16, "soak", "soak"
	opts.Logger, opts.StoragePath = log, t.TempDir()
	opts.Attestation = attestation.Policy{On: attestation.Accept} // the site device's test certificate
	api, err := controllerapi.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	cfg := site.ControllerConfig(fabrictest.ControllerOptions{Logger: log})
	cfg.ManualStart = true
	e.dbs = append(e.dbs, cfg.DB)
	controllerapi.RegisterClusters()
	ctrl, err := controller.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	api.Observe(ctrl.Registry())
	topo := topology.New(ctrl, topology.Config{Clock: cfg.Clock})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		topo.Close()
		_ = ctrl.Close(ctx)
	})
	if err := api.Start(ctx, ctrl, controllerapi.Services{Topology: topo}); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.Registry().Start(ctx); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(daemon.Mux(api, br, ""))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		br.Shutdown(ctx)
		api.Shutdown(ctx)
		srv.Close()
	})
	e.base = "ws" + strings.TrimPrefix(srv.URL, "http")
	return e
}

// must ends the cycle on an error of a step.
func (e *env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

// eventually polls cond, 30 s at most.
func (e *env) eventually(what string, cond func() bool) {
	e.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			e.t.Fatalf("not within 30 s: %s", what)
		}
	}
}

// controllerClient connects to /ws; its events go to onEvent, nil discards
// them.
func (e *env) controllerClient(onEvent func(fsclient.Event)) *fsclient.Client {
	e.t.Helper()
	c, err := fsclient.Dial(e.ctx, e.base+"/ws", fsclient.Options{})
	e.must(err)
	go read(c, onEvent)
	return c
}

// bridgeClient connects to /bridge, whose half lets the previous client go a
// moment after that one closed.
func (e *env) bridgeClient() *fsclient.Bridge {
	e.t.Helper()
	var b *fsclient.Bridge
	e.eventually("a free /bridge", func() bool {
		var err error
		b, err = fsclient.DialBridge(e.ctx, e.base+"/bridge", fsclient.Options{})
		if err != nil && !strings.Contains(err.Error(), "one bridge client at a time") && !strings.Contains(err.Error(), "503") {
			e.t.Fatal(err)
		}
		return err == nil
	})
	go read(b.Client, nil)
	return b
}

func (e *env) declare(b *fsclient.Bridge, declaration json.RawMessage) {
	e.t.Helper()
	_, err := b.Declare(e.ctx, declaration)
	e.must(err)
}

func read(c *fsclient.Client, onEvent func(fsclient.Event)) {
	for ev := range c.Events() {
		if onEvent != nil {
			onEvent(ev)
		}
	}
}

// commission pairs the bridge node with the controller half and waits until
// the half serves it.
func (e *env) commission(c *fsclient.Client) uint64 {
	e.t.Helper()
	payload, err := e.node.SetupPayload()
	e.must(err)
	n, err := c.CommissionWithCode(e.ctx, payload.QR, true)
	e.must(err)
	e.eventually("the node is available", func() bool {
		got, err := c.GetNode(e.ctx, n.NodeID)
		return err == nil && got.Available
	})
	return n.NodeID
}

// tables are the names of db's tables.
func (e *env) tables(db *sql.DB) []string {
	e.t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table'`)
	e.must(err)
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		e.must(rows.Scan(&name))
		names = append(names, name)
	}
	e.must(rows.Err())
	return names
}
