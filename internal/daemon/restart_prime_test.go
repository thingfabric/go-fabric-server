// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// TestRestartPrimesTheDeclaredDevices: a commissioned device node
// restarts with a controller's subscription to its Aggregator's PartsList
// persisted, and the subscription the restarted node re-establishes is
// primed with every device the bridge client declared before the restart.
// The node is pending until the client's first declaration is applied and
// starts then (nodeLifecycle.launch, primed), as go-fabric's cookbook
// orders an asynchronous device source (docs/guides/embed-in-a-daemon.md:170-180
// at v0.38.2); go-fabric's own test of both orders is fabrictest's
// TestRestartPrimesPartsListFromTheTreeBuiltBeforeStart, whose helpers
// subscribePartsList, drain and nextPartsList, and waitPersistedSubscription
// of its silent restart test, the ones below follow.
//
// The device is a fabrictest site device, which builds and starts its node
// itself on its own Stop and Start (a node.New of the daemon's own cannot
// join a site): its Prepare hands the restart's node to the lifecycle
// unstarted and holds the site's start until the lifecycle's startNode
// releases it, so the node starts when the lifecycle starts it.
//
// Without a declaration the node starts once primeBound ran out, and the
// priming report then misses the devices: the documented cost of a client
// that does not come back in time.
func TestRestartPrimesTheDeclaredDevices(t *testing.T) {
	t.Run("the client declares", func(t *testing.T) { restartPrimes(t, true) })
	t.Run("no declaration within the bound", func(t *testing.T) { restartPrimes(t, false) })
}

func restartPrimes(t *testing.T, declare bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	log := slog.New(slog.DiscardHandler)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: log})

	// half is the current run's bridge half, whose observers the site's
	// node configuration takes on every start.
	var half atomic.Pointer[bridgeapi.Server]
	newHalf := func(primed func()) *bridgeapi.Server {
		br := bridgeapi.New(bridgeapi.Options{Surface: matter16, Version: "test", GoFabricVersion: "v-test", Logger: log, Primed: primed})
		half.Store(br)
		return br
	}
	// held carries the restart's node, built and not started, from the
	// site's Prepare; release lets the site's start go on.
	var restarting atomic.Bool
	held, release := make(chan *node.Node), make(chan struct{})
	first := newHalf(nil)
	p := site.CommissionedPair(fabrictest.PairOptions{Device: fabrictest.Topology{
		Configure: func(cfg *node.Config) { cfg.Observers = half.Load().Observers() },
		Prepare: func(n *node.Node) {
			if !restarting.Load() {
				return
			}
			held <- n
			<-release
		},
	}})
	if err := first.Start(ctx, p.Device.Node()); err != nil {
		t.Fatal(err)
	}
	const declaration = `{"devices":[{"key":"plug-a","type":"OnOffLight"},{"key":"plug-b","type":"OnOffLight"}]}`
	firstClient := dialHalf(ctx, t, first)
	if _, err := firstClient.Declare(ctx, json.RawMessage(declaration)); err != nil {
		t.Fatal(err)
	}
	topo := p.Device.Node().Topology()
	before := bridgedEndpoints(t, topo, "plug-a", "plug-b")

	reports := subscribePartsList(ctx, t, p, topo.Aggregator)
	waitPersistedSubscription(ctx, t, site, p)
	drain(reports)

	// A silent restart: no datagram of the stopping device reaches the
	// controller, so the controller keeps the subscription and the
	// restarted node re-establishes it.
	dev := p.Device.Addr().String()
	site.Net().Filter(func(d fabrictest.Datagram) bool { return d.From.String() != dev })
	if err := p.Device.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	_ = firstClient.Close()
	first.Shutdown(ctx)
	site.Net().Filter(nil)

	// The restart through the daemon's lifecycle: the site builds the
	// node (held), the lifecycle binds the half and launches it, and its
	// startNode lets the site's start run.
	restarting.Store(true)
	started := make(chan error, 1)
	start := func(ctx context.Context, s nodeSpec, primed func()) (liveNode, error) {
		br := newHalf(primed)
		go func() { started <- p.Device.Start(ctx) }()
		n := <-held
		if err := br.Start(ctx, n); err != nil {
			return liveNode{}, err
		}
		return liveNode{node: n, srv: br}, nil
	}
	var once sync.Once
	prevStart := startNode
	startNode = func(n *node.Node, ctx context.Context) error {
		once.Do(func() { close(release) })
		select {
		case err := <-started:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	t.Cleanup(func() { startNode = prevStart })
	if !declare {
		prevBound := primeBound
		primeBound = 300 * time.Millisecond
		t.Cleanup(func() { primeBound = prevBound })
	}
	routes := newBridgeRoutes()
	life := newNodeLifecycle(ctx, start, routes, log)
	h, err := life.startHalf(nodeSpec{Key: "default"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.stop(context.WithoutCancel(ctx), log) })
	if _, pending := h.sw.Pending(); !pending {
		t.Error("the restarted node, which holds a fabric, is not pending before its client declared")
	}

	if !declare {
		priming := nextPartsList(ctx, t, site, reports, topo.Aggregator)
		for _, ep := range before {
			if slices.Contains(priming, ep) {
				t.Fatalf("the priming PartsList %v of a node started without a declaration names endpoint %d", priming, ep)
			}
		}
		if _, pending := h.sw.Pending(); pending || h.sw.Current() != fabricui.NodeSource(h.live().node) {
			t.Fatal("the node started after the bound, and the pages' switch does not show it running")
		}
		return
	}
	res, err := dialHalf(ctx, t, routes.get("")).Declare(ctx, json.RawMessage(declaration))
	if err != nil {
		t.Fatal(err)
	}
	priming := nextPartsList(ctx, t, site, reports, topo.Aggregator)
	for _, ep := range before {
		if !slices.Contains(priming, ep) {
			t.Fatalf("the re-established priming PartsList %v misses endpoint %d, declared before the restart (%v)", priming, ep, before)
		}
	}
	if _, pending := h.sw.Pending(); pending || h.sw.Current() != fabricui.NodeSource(h.live().node) {
		t.Fatal("the node started, and the pages' switch does not show it running")
	}
	// The declaration's answer carries the numbers the start assigned.
	for i, d := range res.Devices {
		if d.Endpoint == nil || datatype.EndpointNumber(*d.Endpoint) != before[i] {
			t.Fatalf("the first declaration after the restart answers %s with endpoint %v, want %d", d.Key, d.Endpoint, before[i])
		}
	}
}

// dialHalf connects a bridge client to br over a WebSocket of its own.
func dialHalf(ctx context.Context, t *testing.T, br *bridgeapi.Server) *fsclient.Bridge {
	t.Helper()
	srv := httptest.NewServer(br)
	t.Cleanup(srv.Close)
	b, err := fsclient.DialBridge(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), fsclient.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// bridgedEndpoints are the endpoint numbers topo serves the keys at.
func bridgedEndpoints(t *testing.T, topo node.BridgeTopology, keys ...string) []datatype.EndpointNumber {
	t.Helper()
	eps := make([]datatype.EndpointNumber, 0, len(keys))
	for _, k := range keys {
		i := slices.IndexFunc(topo.Devices, func(d node.BridgedDevice) bool { return d.Key != nil && d.Key.String() == k })
		if i < 0 {
			t.Fatalf("%s has no endpoint", k)
		}
		eps = append(eps, topo.Devices[i].Endpoint)
	}
	return eps
}

// subscribePartsList subscribes the pair's controller, sustained, to the
// Aggregator's Descriptor PartsList and returns the channel its reports
// arrive on. The ids come from the generated schema.
func subscribePartsList(ctx context.Context, t *testing.T, p *fabrictest.Pair, agg datatype.EndpointNumber) chan *client.Report {
	t.Helper()
	desc := schema.ClusterByName("Descriptor")
	parts := desc.AttributeByName("PartsList")
	reports := make(chan *client.Report, 64)
	sub, err := fabrictest.Subscribe(ctx, p, client.SubscribeRequest{
		Attributes:       []client.AttributePath{client.AttributeAt(agg, datatype.ClusterID(desc.ID), datatype.AttributeID(parts.ID))},
		MinIntervalFloor: client.Interval(time.Second), MaxIntervalCeiling: client.Interval(time.Minute),
		Updated: func(_ context.Context, r *client.Report) error { reports <- r; return nil },
		Sustain: &client.SustainOptions{},
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	t.Cleanup(sub.Close)
	return reports
}

// waitPersistedSubscription waits until the device stored the
// subscription for its re-establishment.
func waitPersistedSubscription(ctx context.Context, t *testing.T, site *fabrictest.Site, p *fabrictest.Pair) {
	t.Helper()
	if err := site.Eventually(ctx, "the device to persist the subscription", func() bool {
		persisted := false
		_ = p.Device.Act(func(n *node.Node) error {
			rows, err := n.Store().LoadServerSubscriptions(ctx)
			persisted = err == nil && len(rows) > 0
			return nil
		})
		return persisted
	}); err != nil {
		t.Fatal(err)
	}
}

func drain(reports chan *client.Report) {
	for {
		select {
		case <-reports:
		default:
			return
		}
	}
}

// nextPartsList waits for the next report carrying the Aggregator's
// PartsList and returns it: after the restart, the re-established
// subscription's priming report.
func nextPartsList(ctx context.Context, t *testing.T, site *fabrictest.Site, reports chan *client.Report, agg datatype.EndpointNumber) []datatype.EndpointNumber {
	t.Helper()
	desc := schema.ClusterByName("Descriptor")
	attr := datatype.AttributeID(desc.AttributeByName("PartsList").ID)
	var parts []datatype.EndpointNumber
	if err := site.Eventually(ctx, "the re-established subscription's priming report", func() bool {
		for {
			select {
			case r := <-reports:
				v, ok := r.Value(agg, datatype.ClusterID(desc.ID), attr)
				if !ok {
					continue
				}
				parts = parts[:0]
				for _, c := range v.Children {
					parts = append(parts, datatype.EndpointNumber(c.El.Uint))
				}
				return true
			default:
				return false
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	return parts
}
