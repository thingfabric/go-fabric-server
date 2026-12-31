// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/topology"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"
	model "thingfabric.dev/go-fabric/schema"
	"thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/controllerapi"
	"thingfabric.dev/go-fabric-server/internal/daemon"
)

// The tests run both halves of the daemon in one process on a fabrictest
// site: the bridge half drives the site device's node — a node the site
// builds (fabrictest.Device.Node), because a node.New of the daemon's own
// cannot join a site (the site wires its in-memory network and clock
// through seams below the facade) — and the controller half drives the
// site's controller, as in controllerapi's tests. The site runs on the
// wall clock: the host answers over a real WebSocket, whose round trip no
// site counter sees, so a fake clock would be stepped past a result's
// deadline while the answer is on its way.

type env struct {
	t    *testing.T
	ctx  context.Context
	site *fabrictest.Site
	dev  *fabrictest.Device
	br   *bridgeapi.Server
	api  *controllerapi.Server
	ctrl *controller.Controller
	base string
	host *fsclient.Bridge
	ctl  *fsclient.Client
	// received counts the bytes the server read from its connections.
	received *atomic.Int64
}

// countingListener counts the bytes read from the connections it
// accepts.
type countingListener struct {
	net.Listener
	n *atomic.Int64
}

func (l countingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return countingConn{Conn: c, n: l.n}, nil
}

type countingConn struct {
	net.Conn
	n *atomic.Int64
}

func (c countingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.n.Add(int64(n))
	return n, err
}

func logger() *slog.Logger {
	if os.Getenv("FABRIC_SERVER_TEST_LOG") != "" {
		return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	return slog.New(slog.DiscardHandler)
}

func newEnv(t *testing.T, opts bridgeapi.Options) *env {
	t.Helper()
	return newEnvWith(t, opts, nil)
}

// newEnvWith is newEnv with configure editing the node's configuration
// after the half's wiring (nil is none).
func newEnvWith(t *testing.T, opts bridgeapi.Options, configure func(*node.Config)) *env {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: logger()})
	opts.Version, opts.GoFabricVersion, opts.Logger = "test", "v-test", logger()
	if opts.SubscriptionPoll == 0 {
		opts.SubscriptionPoll = 50 * time.Millisecond
	}
	if opts.Surface.Version == "" {
		opts.Surface.Version = surface.Matter16
	}
	br := bridgeapi.New(opts)
	// The node composes under the half's surface policies, the daemon's
	// wiring (internal/daemon startBridge).
	dev := site.AddDevice(fabrictest.Topology{Configure: func(cfg *node.Config) {
		cfg.Observers, cfg.Surface = br.Observers(), opts.Surface
		if configure != nil {
			configure(cfg)
		}
	}})
	if err := br.Start(ctx, dev.Node()); err != nil {
		t.Fatal(err)
	}
	api, err := controllerapi.New(controllerapi.Options{
		MatterVersion: surface.Matter16,
		Version:       "test", GoFabricVersion: "v-test", Logger: logger(), StoragePath: t.TempDir(),
		Attestation: attestation.Policy{On: attestation.Accept}, // the site device's test certificate
	})
	if err != nil {
		t.Fatal(err)
	}
	// The controller half on controller.New, wired to the site
	// (fabrictest.Site.ControllerConfig, go-fabric v0.12.1).
	cfg := site.ControllerConfig(fabrictest.ControllerOptions{Logger: logger()})
	cfg.ManualStart = true
	controllerapi.RegisterClusters()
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
	received := new(atomic.Int64)
	srv := httptest.NewUnstartedServer(daemon.Mux(api, br, ""))
	srv.Listener = countingListener{Listener: srv.Listener, n: received}
	srv.Start()
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		br.Shutdown(sctx)
		api.Shutdown(sctx)
		srv.Close()
	})
	e := &env{t: t, ctx: ctx, site: site, dev: dev, br: br, api: api, ctrl: ctrl, base: "ws" + strings.TrimPrefix(srv.URL, "http"), received: received}
	e.host = e.dialBridge(fsclient.Options{})
	return e
}

func (e *env) dialBridge(o fsclient.Options) *fsclient.Bridge {
	e.t.Helper()
	b, err := fsclient.DialBridge(e.ctx, e.base+"/bridge", o)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = b.Close() })
	return b
}

// redialBridge connects a new bridge client after the previous one
// closed. The half drops the old client when its read loop ends, which
// runs after the client's Close returns, so a dial right after it may
// still be refused with "one bridge client at a time"; the dial is
// retried for that refusal only, until a deadline.
func (e *env) redialBridge(o fsclient.Options) *fsclient.Bridge {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, err := fsclient.DialBridge(e.ctx, e.base+"/bridge", o)
		if err == nil {
			e.t.Cleanup(func() { _ = b.Close() })
			return b
		}
		if !strings.Contains(err.Error(), "one bridge client at a time") || time.Now().After(deadline) {
			e.t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// controller connects the controller half and commissions the bridge
// node through it, then waits until the half's entry of the node is
// primed; it returns the node id.
func (e *env) controller() uint64 {
	e.t.Helper()
	c, err := fsclient.Dial(e.ctx, e.base+"/ws", fsclient.Options{})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = c.Close() })
	e.ctl = c
	qr, _, err := e.host.PairingCodes(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	n, err := c.CommissionWithCode(e.ctx, qr, true)
	if err != nil {
		e.t.Fatalf("commission_with_code: %v", err)
	}
	e.waitPrimed(n.NodeID)
	return n.NodeID
}

// waitPrimed waits until the controller half's entry of the node is
// primed: a change reported before it is folded into node_updated, never
// sent as attribute_updated (controllerapi cache.go nodeState.primed), so
// a host set right after the commissioning was lost and
// TestBridgeEndToEnd timed out. The entry primes on a refresh that sees the
// node Connected, and get_node refreshes it: the wait polls get_node while
// go-fabric reports every node Connected, as controllerapi's harness waits
// (#78) through a test seam this package does not reach.
func (e *env) waitPrimed(nodeID uint64) {
	e.t.Helper()
	connected := func() bool {
		nodes := e.ctrl.Nodes()
		for _, n := range nodes {
			if n.ConnectionState() != client.Connected {
				return false
			}
		}
		return len(nodes) > 0
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if connected() {
			got, err := e.ctl.GetNode(e.ctx, nodeID)
			if err == nil && got.Available && connected() {
				return
			}
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("node %d not primed within 30 s", nodeID)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// event waits for an event of name that match accepts, on c's events.
func event(t *testing.T, c *fsclient.Client, name string, match func(json.RawMessage) bool) json.RawMessage {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case ev := <-c.Events():
			if ev.Event == name && (match == nil || match(ev.Data)) {
				return ev.Data
			}
		case <-timeout:
			t.Fatalf("no %s event", name)
			return nil
		}
	}
}

// bridgeEvent waits for a bridge event of name for device.
func (e *env) bridgeEvent(name, device string) fsclient.BridgeEvent {
	e.t.Helper()
	var out fsclient.BridgeEvent
	event(e.t, e.host.Client, name, func(raw json.RawMessage) bool {
		var ev fsclient.BridgeEvent
		decode(e.t, raw, &ev)
		if ev.Device != device {
			return false
		}
		out = ev
		return true
	})
	return out
}

func decode(t *testing.T, raw json.RawMessage, v any) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

func doc(s string) json.RawMessage { return json.RawMessage(s) }

// matter16 are the policies the devices of the tests are composed under.
var matter16 = surface.Policies{Version: surface.Matter16}

// matter16Profile is matter16's profile.
func matter16Profile(t *testing.T) *model.VersionProfile {
	t.Helper()
	p, err := matter16.Version.Profile()
	if err != nil {
		t.Fatal(err)
	}
	return p
}
