// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package daemon

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/clock/clocktest"
	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/cluster/spec/electricalpowermeasurement"
	"thingfabric.dev/go-fabric/cluster/specserver"
	"thingfabric.dev/go-fabric/controller"
	"thingfabric.dev/go-fabric/controller/attestation"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/refresh"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-fabric-server/cluster/custom/eve"
	"thingfabric.dev/go-fabric-server/controllerapi"
)

// evePlug is a paired plug with Eve's cluster: Watt and Voltage, not the
// other two attributes of the consumption.
type evePlug struct {
	ctrl *controller.Controller
	node *client.Node
	ep   datatype.EndpointNumber
	eve  *silentWatt
}

// silentWatt serves Eve's cluster and changes Watt without telling, as the
// plug does.
type silentWatt struct {
	*specserver.Server
	watt atomic.Int32
}

func (s *silentWatt) MatterRead(ctx context.Context, id datatype.AttributeID) (any, bool) {
	if id == eve.AttrWatt {
		return float32(s.watt.Load()), true
	}
	return s.Server.MatterRead(ctx, id)
}

func newEvePlug(t *testing.T, vendor datatype.VendorID, more ...device.Declaration) evePlug {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	// The definition states no revision, and a server needs one: any does here.
	def := *eve.Definition
	def.Revision = 1
	srv, err := specserver.New(&def, specserver.Selection{Attributes: []datatype.AttributeID{eve.AttrWatt, eve.AttrVoltage, eve.AttrTimesOpened}},
		specserver.Config{Unimplemented: true, Initial: map[datatype.AttributeID]any{eve.AttrWatt: float32(1), eve.AttrVoltage: float32(230), eve.AttrTimesOpened: uint32(0)}})
	if err != nil {
		t.Fatal(err)
	}
	served := &silentWatt{Server: srv}
	served.watt.Store(1)
	plug, err := device.NewOnOffPlugInUnit(ctx, device.Options{Surface: matter16, StableKey: device.StringKey("plug"), Name: "Plug"},
		append([]device.Declaration{device.HostServer(served)}, more...)...)
	if err != nil {
		t.Fatal(err)
	}
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: slog.New(slog.DiscardHandler)})
	dev := site.AddDevice(fabrictest.Topology{Bridged: []node.Endpoint{plug}, Configure: func(cfg *node.Config) { cfg.ProductDescription.VendorID = vendor }})
	controllerapi.RegisterClusters()
	ctrl, err := controller.New(ctx, site.ControllerConfig(fabrictest.ControllerOptions{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctrl.Close(context.Background()) })
	payload, err := dev.Node().SetupPayload()
	if err != nil {
		t.Fatal(err)
	}
	n, err := ctrl.Pair(ctx, controller.ByCode(payload.QR), controller.PairOptions{OnAttestationFailure: attestation.Policy{On: attestation.Accept}})
	if err != nil {
		t.Fatal(err)
	}
	ep, ok := plug.EndpointNumber()
	if !ok {
		t.Fatal("the plug has no endpoint")
	}
	p := evePlug{ctrl: ctrl, node: n, ep: ep, eve: served}
	p.eventually(t, "the first report", func() bool { return p.watt() == 1 && n.ConnectionState() == client.Connected })
	return p
}

// watt is the value in the node's image.
func (p evePlug) watt() float32 {
	v, ok := p.node.Endpoint(p.ep).Cluster(eve.ClusterID).Value(eve.AttrWatt)
	if !ok {
		return -1
	}
	f, err := spec.DecodeFloat32(v)
	if err != nil {
		return -1
	}
	return f
}

func (evePlug) eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not within 30 s: %s", what)
		}
	}
}

// TestEveRule: the consumption is read of an Eve plug alone, those attributes
// it has; not of another vendor's node with the cluster, nor of one with the
// standard cluster. The cases are those of matterjs-server's
// checkPolledAttributes (packages/ws-controller/src/controller/CustomClusterPoller.ts:76-128
// at 8e5c5ea4).
func TestEveRule(t *testing.T) {
	t.Parallel()
	power, err := specserver.New(electricalpowermeasurement.Definition(matterProfile()), specserver.Selection{Features: uint32(electricalpowermeasurement.FeatureAlternatingCurrent)}, specserver.Config{Unimplemented: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		vendor datatype.VendorID
		more   []device.Declaration
		want   []datatype.AttributeID
	}{
		{"an Eve plug", eveVendor, nil, []datatype.AttributeID{eve.AttrWatt, eve.AttrVoltage}},
		{"another vendor with the cluster", 0xFFF1, nil, nil},
		{"an Eve plug with the standard cluster", eveVendor, []device.Declaration{device.HostServer(power)}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := newEvePlug(t, c.vendor, c.more...)
			var want []client.AttributePath
			for _, id := range c.want {
				want = append(want, client.AttributeAt(p.ep, eve.ClusterID, id))
			}
			if got := eveRule(time.Minute, time.Minute).Select(p.node); !slices.Equal(got, want) {
				t.Errorf("reads %v, want %v", got, want)
			}
		})
	}
}

// TestRefreshReadsWhatIsNotReported: a value the plug changed without a report
// reaches the node's image with the next round, a minute after the last.
func TestRefreshReadsWhatIsNotReported(t *testing.T) {
	t.Parallel()
	p := newEvePlug(t, eveVendor)
	fake := clocktest.New(time.Unix(0, 0))
	svc := refresh.New(p.ctrl, refresh.Config{Clock: fake, Rules: refreshRules(Config{CustomClusterPollInterval: defaultPollInterval})})
	defer func() { _ = svc.Close(context.Background()) }()
	first, ok := fake.Next()
	if !ok || first.Sub(fake.Now()) >= time.Minute {
		t.Fatalf("the first round is at %v, %v", first, ok)
	}
	p.eve.watt.Store(20)
	fake.Advance(first.Sub(fake.Now()))
	p.eventually(t, "the value of the first round", func() bool { return p.watt() == 20 })
	// While a round runs the clock holds its time limit, not the next round.
	p.eventually(t, "the next round scheduled", func() bool {
		next, ok := fake.Next()
		return ok && next.Sub(fake.Now()) == defaultPollInterval*time.Second
	})
	p.eve.watt.Store(30)
	fake.Advance(defaultPollInterval*time.Second - time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	if got := p.watt(); got != 20 {
		t.Fatalf("%v before the next round, want the 20 of the last", got)
	}
	fake.Advance(time.Millisecond)
	p.eventually(t, "the value of the next round", func() bool { return p.watt() == 30 })
}

// TestRefreshRules: each switch leaves out its own rule.
func TestRefreshRules(t *testing.T) {
	t.Parallel()
	names := func(args ...string) string {
		t.Helper()
		c, err := ParseFlags(args, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkPollInterval(c); err != nil {
			t.Fatal(err)
		}
		rules := refreshRules(c)
		out := make([]string, 0, len(rules))
		for _, r := range rules {
			if first := r.First; r.Name == "eve energy" && (first < 30*time.Second || first >= time.Minute) {
				t.Errorf("the first round after %s, want 30 to 60 s", first)
			}
			out = append(out, r.Name+" "+r.Interval.String())
		}
		return strings.Join(out, ", ")
	}
	for want, args := range map[string][]string{
		"eve energy 1m0s, thread tables 24h0m0s": nil,
		"eve energy 5m0s, thread tables 24h0m0s": {"--custom-cluster-poll-interval", "300"},
		"thread tables 24h0m0s":                  {"--custom-cluster-poll-interval", "0"},
		"eve energy 1m0s":                        {"--disable-thread-table-refresh"},
		"":                                       {"--custom-cluster-poll-interval", "0", "--disable-thread-table-refresh"},
	} {
		if got := names(args...); got != want {
			t.Errorf("%v: %q, want %q", args, got, want)
		}
	}
	for _, s := range []int{-1, 1, 59, 86_401} {
		if err := checkPollInterval(Config{CustomClusterPollInterval: s}); err == nil || !strings.Contains(err.Error(), "--custom-cluster-poll-interval") {
			t.Errorf("%d: %v", s, err)
		}
	}
}
