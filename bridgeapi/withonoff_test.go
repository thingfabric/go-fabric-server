// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-server/bridgeapi"
	fsclient "thingfabric.dev/go-fabric-server/client"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// dimmable is one bridged DimmableLight, off at level 1, whose commands
// the kit answers from state.
const dimmable = `{"devices": [
 {"key": "dim-1", "type": "DimmableLight", "name": "Dimmer",
  "clusters": {
   "OnOff": {"features": ["Lighting"], "initial": {"onOff": false}},
   "LevelControl": {"features": ["OnOff", "Lighting"], "initial": {"currentLevel": 1, "minLevel": 1, "maxLevel": 254}}
  }}
]}`

// TestWithOnOffCommand drives MoveToLevelWithOnOff through a bridged
// dimmable light (go-fabric v0.32.0, issue 658): the OnOff switch the
// command makes reaches the host as a changed event of OnOff with origin
// command — before v0.32.0 go-fabric delivered it as the host's own Set
// (OriginHostSet), which follow skips, so the host never learned that the
// light went on — beside LevelControl's changed with origin command.
func TestWithOnOffCommand(t *testing.T) {
	e := newEnv(t, bridgeapi.Options{ResultTimeout: 2 * time.Second})
	res, err := e.host.Declare(e.ctx, doc(dimmable))
	if err != nil {
		t.Fatalf("declare: %v", err)
	}
	ep := endpoints(t, res)["dim-1"]
	nodeID := e.controller()

	if _, err := e.ctl.DeviceCommand(e.ctx, nodeID, ep, schema.ClusterByName("LevelControl").ID, "MoveToLevelWithOnOff",
		map[string]any{"level": 200, "transitionTime": 0, "optionsMask": 0, "optionsOverride": 0}); err != nil {
		t.Fatalf("MoveToLevelWithOnOff: %v", err)
	}
	// The two clusters' events come from two followers: in either order.
	var onOff, level *fsclient.BridgeEvent
	timeout := time.After(30 * time.Second)
	for onOff == nil || level == nil || fmt.Sprint(level.State["currentLevel"]) != "200" {
		select {
		case raw := <-e.host.Events():
			if raw.Event != "changed" {
				continue
			}
			var ev fsclient.BridgeEvent
			decode(t, raw.Data, &ev)
			if ev.Device != "dim-1" {
				continue
			}
			if ev.Origin != "command" {
				t.Fatalf("changed with origin %q, want command: %+v", ev.Origin, ev)
			}
			switch ev.Cluster {
			case "OnOff":
				if onOff != nil {
					t.Fatalf("a second OnOff changed: %+v", ev)
				}
				onOff = &ev
			case "LevelControl":
				level = &ev
			default:
				t.Fatalf("changed of %s: %+v", ev.Cluster, ev)
			}
		case <-timeout:
			t.Fatalf("no OnOff and LevelControl changed at level 200: onOff %+v, level %+v", onOff, level)
		}
	}
	if onOff.State["onOff"] != true || !slices.Contains(onOff.Attributes, "onOff") || onOff.Endpoint == nil || *onOff.Endpoint != ep {
		t.Fatalf("OnOff changed %+v", onOff)
	}
	if !slices.Contains(level.Attributes, "currentLevel") {
		t.Fatalf("LevelControl changed %+v", level)
	}
	vals, err := e.ctl.ReadAttribute(e.ctx, nodeID, path(t, ep, "OnOff", "onOff"))
	if err != nil {
		t.Fatal(err)
	}
	if v := vals[path(t, ep, "OnOff", "onOff")]; v != true {
		t.Fatalf("onOff read %v", v)
	}
	// No further OnOff changed arrives for the one switch.
	quiet := time.After(300 * time.Millisecond)
	for {
		select {
		case raw := <-e.host.Events():
			if raw.Event != "changed" {
				continue
			}
			var ev fsclient.BridgeEvent
			decode(t, raw.Data, &ev)
			if ev.Device == "dim-1" && ev.Cluster == "OnOff" {
				t.Fatalf("a second OnOff changed: %+v", ev)
			}
		case <-quiet:
			return
		}
	}
}
