// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors. Portions derived from matterjs-server, Copyright 2025-2026 Open Home Foundation, Apache-2.0.

package controllerapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock/clocktest"
	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/cluster/specserver"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/controller/refresh"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-fabric-server/cluster/custom/eve"
)

// silentPlug serves Eve's cluster and changes Watt without telling, as the
// plug does.
type silentPlug struct {
	*specserver.Server
	watt atomic.Int32
}

func (s *silentPlug) MatterRead(ctx context.Context, id datatype.AttributeID) (any, bool) {
	if id == eve.AttrWatt {
		return float32(s.watt.Load()), true
	}
	return s.Server.MatterRead(ctx, id)
}

// TestSilentValueReachesWS: a value the plug changed without a report is read
// by the refresh service, which does not move the cluster's data version, and
// reaches the clients all the same (docs/operations.md, "Values a device does
// not report").
func TestSilentValueReachesWS(t *testing.T) {
	def := *eve.Definition
	def.Revision = 1
	srv, err := specserver.New(&def, specserver.Selection{Attributes: []datatype.AttributeID{eve.AttrWatt, eve.AttrVoltage}},
		specserver.Config{Unimplemented: true, Initial: map[datatype.AttributeID]any{eve.AttrWatt: float32(1), eve.AttrVoltage: float32(230)}})
	if err != nil {
		t.Fatal(err)
	}
	served := &silentPlug{Server: srv}
	served.watt.Store(1)
	plug, err := device.NewOnOffPlugInUnit(t.Context(), device.Options{Surface: matter16, StableKey: device.StringKey("silent plug"), Name: "Plug"}, device.HostServer(served))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, envOptions{bridged: plug})
	nd := e.commission()
	epn, ok := plug.EndpointNumber()
	if !ok {
		t.Fatal("no endpoint")
	}
	n := e.ctrl.Registry().GetByAddress(e.ctrl.Fabric().AddressOf(datatype.NodeID(nd.NodeID)))
	fake := clocktest.New(time.Unix(0, 0))
	svc := refresh.New(e.ctrl, refresh.Config{Clock: fake, Rules: []refresh.Rule{{
		Name: "watt", Interval: time.Minute, First: 30 * time.Second,
		Select: func(*client.Node) []client.AttributePath {
			return []client.AttributePath{client.AttributeAt(epn, eve.ClusterID, eve.AttrWatt)}
		},
	}}})
	defer func() { _ = svc.Close(context.Background()) }()
	before, hasBefore := n.Endpoint(epn).Cluster(eve.ClusterID).Version()
	image := func() float32 {
		v, _ := n.Endpoint(epn).Cluster(eve.ClusterID).Value(eve.AttrWatt)
		f, _ := spec.DecodeFloat32(v)
		return f
	}
	served.watt.Store(20)
	for i := 0; i < 50 && image() != 20; i++ {
		if next, ok := fake.Next(); ok {
			fake.Advance(next.Sub(fake.Now()))
		}
		time.Sleep(100 * time.Millisecond)
	}
	if image() != 20 {
		t.Fatalf("precondition: the image holds %v, want 20", image())
	}
	if after, hasAfter := n.Endpoint(epn).Cluster(eve.ClusterID).Version(); !hasBefore || !hasAfter || before != after {
		t.Fatalf("precondition: the data version moved from %d (%v) to %d (%v)", before, hasBefore, after, hasAfter)
	}

	key := attrPath(uint16(epn), uint32(eve.ClusterID), uint32(eve.AttrWatt))
	var event json.RawMessage
	deadline := time.After(5 * time.Second)
wait:
	for {
		select {
		case ev := <-e.client.Events():
			if ev.Event == "attribute_updated" && strings.Contains(string(ev.Data), key) {
				event = ev.Data
				break wait
			}
		case <-deadline:
			break wait
		}
	}
	got, err := e.client.GetNode(e.ctx, nd.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if event == nil {
		t.Errorf("no attribute_updated for %s within 5 s", key)
	}
	if s := fmt.Sprint(got.Attributes[key]); s != "20" && s != "20.0" {
		t.Errorf("get_node has %s, want 20", s)
	}
}

func attrPath(ep uint16, cl, at uint32) string {
	b, _ := json.Marshal([]uint32{uint32(ep), cl, at})
	return strings.ReplaceAll(strings.Trim(string(b), "[]"), ",", "/")
}
