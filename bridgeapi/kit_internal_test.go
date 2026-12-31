// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package bridgeapi

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	dldef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	epmdef "thingfabric.dev/go-fabric/cluster/spec/electricalpowermeasurement"
	lcdef "thingfabric.dev/go-fabric/cluster/spec/levelcontrol"
	sadef "thingfabric.dev/go-fabric/cluster/spec/servicearea"
	thermostatdef "thingfabric.dev/go-fabric/cluster/spec/thermostat"
	"thingfabric.dev/go-fabric/datatype"
)

// TestEveryKitReads holds the reading of every typed package against the
// snapshot: the Patch sets exactly the cluster's attributes below the
// globals, every Handle field names a request command, and a declaration
// with every hook builds.
func TestEveryKitReads(t *testing.T) {
	if len(kits) < 100 {
		t.Fatalf("%d kits: the generated table is short", len(kits))
	}
	for id, k := range kits {
		if err := k.err(); err != nil {
			t.Errorf("0x%04X: %v", id, err)
			continue
		}
		cl := k.cluster()
		// Every attribute the Patch sets is the snapshot's, below the
		// globals; a cluster whose lists are fabric-scoped (Binding) sets
		// none.
		for _, id := range k.patchAttributes() {
			if a := cl.Attribute(uint32(id)); a == nil || id >= 0xF000 {
				t.Errorf("%s: the Patch sets 0x%04X, not an attribute of the snapshot", cl.Name, id)
			}
		}
		h := &hooks{device: "d", cluster: cl.Name, writes: true}
		for _, c := range cl.Commands {
			if c.Request && k.handles(datatype.CommandID(c.ID)) {
				h.commands = append(h.commands, datatype.CommandID(c.ID))
			}
		}
		p, err := k.decodePatch(nil, "initial")
		if err != nil {
			t.Fatalf("%s: %v", cl.Name, err)
		}
		if _, err := k.declare(p, 0, h); err != nil {
			t.Errorf("%s: %v", cl.Name, err)
		}
	}
}

func TestDecodePatch(t *testing.T) {
	k, err := kits.byName("powersource")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ in, err string }{
		{`{"batPercentRemaining": 180, "Order": 0, "description": "Battery"}`, ""},
		{`{"batpercentremaining": 180}`, ""},
		{`{"BatTimeRemaining": null}`, ""},
		{`{"nope": 1}`, `initial.nope: the PowerSource cluster has no attribute "nope"`},
		{`{"order": null}`, "initial.order: the attribute is not nullable"},
		{`{"order": 300}`, "initial.order: JSON value does not fit its type: value: 300 is not a uint8"},
		// Two spellings of one name are one member.
		{`{"order": 1, "Order": 2}`, `member "Order" is given twice`},
		{`{"null": [1]}`, `has no attribute "null"`},
		{`[1]`, "a patch is an object"},
	} {
		_, err := k.decodePatch(json.RawMessage(c.in), "initial")
		switch {
		case c.err == "" && err != nil:
			t.Errorf("%s: %v", c.in, err)
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%s: %v, want %q", c.in, err, c.err)
		}
	}
	// A struct member the datatype does not have.
	epm, _ := kits.byName("ElectricalPowerMeasurement")
	if _, err := epm.decodePatch(json.RawMessage(`{"accuracy":[{"measurementType":5,"measured":true,"minMeasuredValue":0,"maxMeasuredValue":1,"accuracyRanges":[],"bogus":1}]}`), "initial"); err == nil || !strings.Contains(err.Error(), `Unexpected field name: "bogus"`) {
		t.Errorf("nested unknown member: %v", err)
	}
	// The Patch has the attributes of every Matter version; one that came after
	// the node's is unknown to it, by its Go field name too.
	thermostat, _ := kits.byName("Thermostat")
	if _, ok := reflect.TypeFor[thermostatdef.Patch]().FieldByName("CriticalFreezeProtection"); !ok {
		t.Fatal("the Patch has no attribute of Matter 1.7: take another")
	}
	if _, err := thermostat.decodePatch(json.RawMessage(`{"criticalFreezeProtection":true}`), "initial"); err == nil || !strings.Contains(err.Error(), "no attribute") {
		t.Errorf("an attribute of Matter 1.7: %v", err)
	}
	if _, err := kits.byName("AccessControl"); err == nil || !strings.Contains(err.Error(), "no typed package") {
		t.Errorf("AccessControl: %v", err)
	}
	if _, err := kits.byName("Nope"); err == nil {
		t.Error("an unknown cluster")
	}
}

// TestWireNames renders go-fabric's own generated struct, not a stand-in,
// through go-fabric's codec: members by the snapshot's property names, nested
// lists of structs included, and an absent optional member left out (#93).
func TestWireNames(t *testing.T) {
	k := kits[epmdef.ClusterID].(*kit[epmdef.Patch, epmdef.State, epmdef.Declare, *epmdef.Server])
	pct := uint16(50)
	got, err := k.attributeValue(epmdef.State{Accuracy: []epmdef.MeasurementAccuracyStruct{{
		MeasurementType: 5, Measured: true, MinMeasuredValue: -1, MaxMeasuredValue: 9,
		AccuracyRanges: []epmdef.MeasurementAccuracyRangeStruct{{RangeMin: 1, RangeMax: 2, PercentMax: &pct}},
	}}}, epmdef.AttrAccuracy)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	want := `[{"accuracyRanges":[{"percentMax":50,"rangeMax":2,"rangeMin":1}],"maxMeasuredValue":9,"measured":true,"measurementType":5,"minMeasuredValue":-1}]`
	if string(b) != want {
		t.Fatalf("attributeValue %s, want %s", b, want)
	}
}

// TestNullableFieldOut (#93): a nullable command field that is null goes
// to the host as null, not as {"Null":true,"Value":0}.
func TestNullableFieldOut(t *testing.T) {
	k := kits[lcdef.ClusterID].(*kit[lcdef.Patch, lcdef.State, lcdef.Declare, *lcdef.Server])
	req, _ := k.commandFields(lcdef.CmdMoveToLevel)
	r := lcdef.MoveToLevelRequest{Level: 7}
	r.TransitionTime.Null = true
	got, err := wireFields(req, r)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	if want := `{"level":7,"optionsMask":0,"optionsOverride":0,"transitionTime":null}`; string(b) != want {
		t.Fatalf("fields %s, want %s", b, want)
	}
}

// TestNullResponseMemberIn (#93): a null member of the host's response
// decodes as null, not as a zero value.
func TestNullResponseMemberIn(t *testing.T) {
	k := kits[dldef.ClusterID].(*kit[dldef.Patch, dldef.State, dldef.Declare, *dldef.Server])
	_, resp := k.commandFields(dldef.CmdGetUser)
	if resp == nil {
		t.Fatal("GetUser has no response field")
	}
	var got dldef.GetUserResponse
	raw := `{"userIndex":1,"userName":null,"userUniqueId":null,"userStatus":null,"userType":null,"credentialRule":null,"credentials":null,"creatorFabricIndex":null,"lastModifiedFabricIndex":null,"nextUserIndex":2}`
	if err := decodeResponse(resp, json.RawMessage(raw), &got); err != nil {
		t.Fatal(err)
	}
	if !got.UserName.Null || got.NextUserIndex.Null || got.NextUserIndex.Value != 2 {
		t.Fatalf("decoded %+v", got)
	}
	if err := decodeResponse(resp, json.RawMessage(`{"userIndex":1,"bogus":1}`), &got); err == nil {
		t.Fatal("an unknown member: no error")
	}
}

// TestPatchWithNull (#93): a schema-valid patch whose struct member is
// null decodes, the member null; the same value renders back unchanged.
func TestPatchWithNull(t *testing.T) {
	k := kits[sadef.ClusterID].(*kit[sadef.Patch, sadef.State, sadef.Declare, *sadef.Server])
	in := `[{"areaId":1,"areaInfo":{"landmarkInfo":null,"locationInfo":null},"mapId":null}]`
	p, err := k.decodePatch(json.RawMessage(`{"supportedAreas":`+in+`}`), "initial")
	if err != nil {
		t.Fatal(err)
	}
	areas := *p.(sadef.Patch).SupportedAreas
	if len(areas) != 1 || areas[0].AreaId != 1 || !areas[0].MapId.Null || !areas[0].AreaInfo.LocationInfo.Null {
		t.Fatalf("decoded %+v", areas)
	}
	out, err := k.attributeValue(sadef.State{SupportedAreas: areas}, sadef.AttrSupportedAreas)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(out); string(b) != in {
		t.Fatalf("rendered %s, want %s", b, in)
	}
}

// TestWireFieldsRefusesAForeignValue: a request that is no generated
// payload is an error the caller logs, not a silent null.
func TestWireFieldsRefusesAForeignValue(t *testing.T) {
	if v, err := wireFields(nil, struct{ X float32 }{X: float32(math.Inf(1))}); err == nil || v != nil {
		t.Fatalf("a foreign value: %v %v", v, err)
	}
}

func TestHookWithoutHost(t *testing.T) {
	s := New(Options{Surface: matter16})
	h := &hooks{s: s, device: "d", cluster: "OnOff", writes: true}
	if err := h.write(context.Background(), 0, true); err != errNoHost { //nolint:errorlint // the sentinel itself
		t.Fatalf("write without a host: %v", err)
	}
}
