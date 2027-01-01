// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock/clocktest"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
)

// served is the device the node serves under key.
func (e *env) served(key string) *device.Device {
	e.t.Helper()
	for _, ep := range e.dev.Node().Aggregator().Endpoints() {
		if d, ok := ep.(*device.Device); ok && d.Spec().StableKey.String() == key {
			return d
		}
	}
	e.t.Fatalf("%s is not served", key)
	return nil
}

func (e *env) lamp(key string) *onoffdef.Server {
	e.t.Helper()
	srv, err := device.ServerOf[onoffdef.Server](e.served(key))
	if err != nil {
		e.t.Fatal(err)
	}
	return srv
}

// toggle is a controller's Toggle of a lamp.
func (e *env) toggle(key string) error {
	e.t.Helper()
	ctx := contract.WithSubject(e.ctx, contract.Subject{AuthMode: datatype.AuthModeCASE, Fabric: 1, NodeID: 7})
	_, err := e.lamp(key).Underlying().MatterInvoke(ctx, onoffdef.CmdToggle, onoffdef.ToggleRequest{})
	return err
}

func (e *env) isOn(key string) bool { return e.lamp(key).Get(e.ctx).OnOff }

// leaveClient closes the client and waits until the half let it go.
func (e *env) leaveClient() {
	e.t.Helper()
	_ = e.host.Close()
	waitUntil(e.t, 5*time.Second, func() bool { return !e.br.HasClient() }, "the closed client let go")
}

func newClockEnv(t *testing.T) (*env, *clocktest.Fake) {
	t.Helper()
	clk := clocktest.New(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	return newEnv(t, bridgeapi.Options{Clock: clk}), clk
}

const lamps = `{"devices":[{"key":"a","type":"OnOffLight","name":"A","clusters":{"OnOff":{"initial":{"onOff":true}}}},
	{"key":"b","type":"OnOffLight","reachable":false}]}`

// TestClientAway: once no client spoke for the devices for AwayAfter they are
// not reachable and refuse commands; shorter than that nothing changes. A
// client that only connects does not change it, one that speaks does, and the
// devices are then served as they were stated.
func TestClientAway(t *testing.T) {
	for name, back := range map[string]func(e *env) error{
		"listening": func(e *env) error { e.host = e.redialBridge(fsclient.Options{}); return nil },
		"declaring": func(e *env) error {
			e.host = e.redialBridge(fsclient.Options{NoListen: true})
			if e.served("a").Reachable() {
				t.Error("a connection alone made the device reachable")
			}
			_, err := e.host.Declare(e.ctx, doc(lamps))
			return err
		},
		"an unreadable declaration": func(e *env) error {
			e.host = e.redialBridge(fsclient.Options{NoListen: true})
			if _, err := e.host.Declare(e.ctx, doc(`{"devices":{}}`)); err == nil {
				t.Error("accepted")
			}
			return nil
		},
		"setting": func(e *env) error {
			e.host = e.redialBridge(fsclient.Options{NoListen: true})
			return e.host.Set(e.ctx, "a", "OnOff", map[string]any{"onOff": true})
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, clk := newClockEnv(t)
			if _, err := e.host.Declare(e.ctx, doc(lamps)); err != nil {
				t.Fatal(err)
			}
			clk.Advance(10 * bridgeapi.AwayAfter)
			if !e.served("a").Reachable() || e.toggle("a") != nil {
				t.Fatal("not served beside its client")
			}
			e.leaveClient()
			clk.Advance(bridgeapi.AwayAfter - time.Second)
			if !e.served("a").Reachable() || e.toggle("a") != nil {
				t.Fatal("left before its time")
			}
			clk.Advance(time.Second)
			if e.served("a").Reachable() {
				t.Error("no client, and the device is served as reachable")
			}
			was := e.isOn("a")
			if e.toggle("a") == nil || e.isOn("a") != was {
				t.Error("no client, and a command succeeded")
			}
			if err := back(e); err != nil {
				t.Fatal(err)
			}
			if !e.served("a").Reachable() || e.served("b").Reachable() {
				t.Errorf("back: a reachable %v, b %v, want as stated: true, false", e.served("a").Reachable(), e.served("b").Reachable())
			}
			if err := e.toggle("a"); err != nil {
				t.Errorf("back: %v", err)
			}
			clk.Advance(10 * bridgeapi.AwayAfter)
			if !e.served("a").Reachable() {
				t.Error("left beside its client")
			}
		})
	}
}

// TestDeclarationStatesCurrentValues: a declaration equal to the last one leaves
// the device in place, and its values win over what a set, a host statement or
// a controller left meanwhile; what it does not state stays. Nothing is
// reported for values that were current.
func TestDeclarationStatesCurrentValues(t *testing.T) {
	e, _ := newClockEnv(t)
	const document = `{"devices":[
		{"key":"a","type":"DimmableLight","name":"A","reachable":true,"clusters":{"OnOff":{"initial":{"onOff":true}},"LevelControl":{"initial":{"currentLevel":100,"minLevel":1,"maxLevel":254}},
			"BridgedDeviceBasicInformation":{"initial":{"vendorId":4996}},"FixedLabel":{"initial":{"labelList":[{"label":"room","value":"hall"}]}}}},
		{"key":"b","type":"OnOffLight"}]}`
	if _, err := e.host.Declare(e.ctx, doc(document)); err != nil {
		t.Fatal(err)
	}
	a, b := e.served("a"), e.served("b")
	changes := make(chan contract.Change, 16)
	defer e.lamp("a").OnChanged(func(_ context.Context, _ onoffdef.State, c contract.Change) { changes <- c })()

	off, on := false, true
	if err := e.toggle("a"); err != nil {
		t.Fatal(err)
	}
	if err := e.host.Set(e.ctx, "a", "LevelControl", map[string]any{"currentLevel": 7}); err != nil {
		t.Fatal(err)
	}
	if err := e.host.Host(e.ctx, fsclient.HostStatement{Device: "a", Reachable: &off}); err != nil {
		t.Fatal(err)
	}
	if err := e.toggle("b"); err != nil {
		t.Fatal(err)
	}
	if e.isOn("a") == on || a.Reachable() {
		t.Fatal("the changes did not take")
	}
	<-changes
	for round := range 2 {
		res, err := e.host.Declare(e.ctx, doc(document))
		if err != nil || res.Devices[0].Action != "unchanged" || res.Devices[1].Action != "unchanged" {
			t.Fatalf("the same declaration: %+v %v", res, err)
		}
		if e.served("a") != a || e.served("b") != b {
			t.Fatal("the devices were replaced")
		}
		if !e.isOn("a") || !a.Reachable() {
			t.Errorf("onOff %v, reachable %v, not what the client declared last", e.isOn("a"), a.Reachable())
		}
		if !e.isOn("b") {
			t.Error("a value the declaration does not state was changed")
		}
		if n := len(changes); n != 1-round {
			t.Errorf("declaration %d: %d changes of OnOff reported, want %d", round+1, n, 1-round)
		}
		for len(changes) > 0 {
			<-changes
		}
	}
	var dump struct {
		Devices []struct {
			Key      string                    `json:"key"`
			Clusters map[string]map[string]any `json:"clusters"`
		} `json:"devices"`
	}
	if err := e.host.Call(e.ctx, "start_listening", nil, &dump); err != nil {
		t.Fatal(err)
	}
	if got := dump.Devices[0].Clusters["LevelControl"]["currentLevel"]; fmt.Sprint(got) != "100" {
		t.Errorf("currentLevel %v, want the declared 100", got)
	}
}

// TestDeclarationWithFixedValues: a value the server takes at construction only
// does not make the same declaration replace its device.
func TestDeclarationWithFixedValues(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{})
	for _, want := range []string{"added", "unchanged", "unchanged"} {
		res, err := e.host.Declare(e.ctx, doc(schedulesDecl))
		if err != nil || len(res.Devices) != 1 || res.Devices[0].Error != "" || res.Devices[0].Action != want {
			t.Fatalf("declare: %+v %v, want %s", res, err, want)
		}
	}
}
