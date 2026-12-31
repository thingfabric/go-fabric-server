// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package controllerapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"thingfabric.dev/go-fabric/cluster/custom/unittesting"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/cluster/specserver"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-fabric-server/cluster/custom/heimansound"
	"thingfabric.dev/go-fabric-server/protocol/schema"
)

// customDevice is a device that serves two clusters outside the Matter model
// beside its own: UnitTesting and Heiman's sound cluster. It returns the
// UnitTesting server and the startSiren requests the device received.
func customDevice(ctx context.Context, t *testing.T) (*device.OnOffPlugInUnit, *specserver.Server, <-chan heimansound.StartSirenRequest) {
	t.Helper()
	unit, err := specserver.New(unittesting.Definition, specserver.Selection{Attributes: []datatype.AttributeID{
		unittesting.AttrFloatSingle, unittesting.AttrOctetString, unittesting.AttrStructAttr, unittesting.AttrListLongOctetString,
	}}, specserver.Config{Initial: map[datatype.AttributeID]any{
		unittesting.AttrFloatSingle:         float32(0),
		unittesting.AttrOctetString:         []byte{},
		unittesting.AttrStructAttr:          unittesting.SimpleStruct{},
		unittesting.AttrListLongOctetString: [][]byte{},
	}})
	if err != nil {
		t.Fatal(err)
	}
	sirens := make(chan heimansound.StartSirenRequest, 1)
	sound, err := specserver.New(heimansound.Definition, specserver.Selection{
		Attributes: []datatype.AttributeID{heimansound.AttrVolumePercent},
		Commands:   []datatype.CommandID{heimansound.CmdStartSiren},
	}, specserver.Config{
		Unimplemented: true,
		Handlers: map[datatype.CommandID]specserver.CommandHandler{
			heimansound.CmdStartSiren: specserver.HandlerOf(func(_ context.Context, r heimansound.StartSirenRequest) (struct{}, error) {
				sirens <- r
				return struct{}{}, nil
			}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := device.NewOnOffPlugInUnit(ctx, device.Options{Surface: matter16, StableKey: device.StringKey("custom:1"), Name: "custom"},
		onoffdef.Declare{}, device.HostServer(unit), device.HostServer(sound))
	if err != nil {
		t.Fatal(err)
	}
	return d, unit, sirens
}

// TestUnitTestingRoundTrip: write_attribute and read carry the four attributes
// of the UnitTesting cluster by their types.
func TestUnitTestingRoundTrip(t *testing.T) {
	d, unit, _ := customDevice(t.Context(), t)
	e := newEnv(t, envOptions{bridged: d})
	id := e.commission().NodeID
	ep, ok := e.dev.EndpointOf("custom:1")
	if !ok {
		t.Fatal("the device has no endpoint")
	}
	long := bytes.Repeat([]byte("0123456789abcdef"), 32)
	b64 := base64.StdEncoding.EncodeToString
	a, b, c, dd, s, f, g, h := uint8(7), true, uint8(2), []byte{0xDE, 0xAD}, "x", uint8(5), float32(1.5), -0.25
	for _, tc := range []struct {
		name  string
		attr  datatype.AttributeID
		value any
		read  string
		held  any
	}{
		{"floatSingle", unittesting.AttrFloatSingle, 1.5, `1.5`, float32(1.5)},
		// A whole number is a float by the type alone.
		{"floatSingle", unittesting.AttrFloatSingle, 3, `3`, float32(3)},
		{"octetString", unittesting.AttrOctetString, "AQKl", `"AQKl"`, []byte{1, 2, 0xA5}},
		{
			"structAttr", unittesting.AttrStructAttr,
			map[string]any{"a": a, "b": b, "c": c, "d": b64(dd), "e": s, "f": f, "g": g, "h": h},
			`{"0":7,"1":true,"2":2,"3":"3q0=","4":"x","5":5,"6":1.5,"7":-0.25}`,
			unittesting.SimpleStruct{A: &a, B: &b, C: &c, D: &dd, E: &s, F: &f, G: &g, H: &h},
		},
		{"structAttr", unittesting.AttrStructAttr, map[string]any{"a": a}, `{"0":7}`, unittesting.SimpleStruct{A: &a}},
		{
			"listLongOctetString", unittesting.AttrListLongOctetString,
			[]string{b64(long), b64(long), ""},
			fmt.Sprintf(`[%q,%q,""]`, b64(long), b64(long)),
			[][]byte{long, long, nil},
		},
	} {
		path := fmt.Sprintf("%d/%d/%d", ep, unittesting.ClusterID, tc.attr)
		res, err := e.client.WriteAttribute(e.ctx, id, path, tc.value)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(res) != 1 || res[0].Status != 0 {
			t.Fatalf("%s: %+v", tc.name, res)
		}
		if got, ok := unit.MatterRead(e.ctx, tc.attr); !ok || !reflect.DeepEqual(got, tc.held) {
			t.Errorf("%s: the device holds %.200v, want %.200v", tc.name, got, tc.held)
		}
		rep, err := e.client.Read(e.ctx, id, []string{path}, nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		got, err := json.Marshal(rep.Attributes[path])
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.read {
			t.Errorf("%s: read %.200s, want %.200s", tc.name, got, tc.read)
		}
	}
	// The FeatureMap of a cluster the server knows is a number.
	features := fmt.Sprintf("%d/%d/65532", ep, unittesting.ClusterID)
	if rep, err := e.client.Read(e.ctx, id, []string{features}, nil); err != nil || fmt.Sprint(rep.Attributes[features]) != "0" {
		t.Errorf("FeatureMap: %v %v", rep.Attributes, err)
	}
	// A value of another type is refused here, not by the device.
	if _, err := e.client.WriteAttribute(e.ctx, id, fmt.Sprintf("%d/%d/%d", ep, unittesting.ClusterID, unittesting.AttrFloatSingle), "x"); err == nil {
		t.Error("a text was written to floatSingle")
	}
}

// TestVendorCommand: device_command finds a vendor cluster's command by its
// name and encodes its fields by their types.
func TestVendorCommand(t *testing.T) {
	d, _, sirens := customDevice(t.Context(), t)
	e := newEnv(t, envOptions{bridged: d})
	id := e.commission().NodeID
	ep, _ := e.dev.EndpointOf("custom:1")
	cluster := uint32(heimansound.ClusterID)
	if _, err := e.client.DeviceCommand(e.ctx, id, uint16(ep), cluster, "startSiren", map[string]any{"sound": 4, "duration": 70000}); err != nil {
		t.Fatal(err)
	}
	if got, want := <-sirens, (heimansound.StartSirenRequest{Sound: heimansound.SoundDoorbell, Duration: 70000}); got != want {
		t.Errorf("the device received %+v, want %+v", got, want)
	}
	if _, err := e.client.DeviceCommand(e.ctx, id, uint16(ep), cluster, "startSiren", map[string]any{"volume": 1}); err == nil {
		t.Error("a field startSiren does not have was sent")
	}
	if c := schema.ClusterByID(cluster); c == nil || !c.Custom {
		t.Errorf("the tables' cluster: %+v", c)
	}
}
